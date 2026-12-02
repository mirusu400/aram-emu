package systemintegration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"testing"

	"github.com/mirusu400/aram-frontend/frontend"
)

func TestCompalFirmwareDirectory(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"main.M0", "extra.MOT", "notes.txt", "unrelated.bin"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	req := frontend.OpenRequest{Path: dir, Firmware: true}
	set, files, info, _, err := inspectFirmwareDirectory(req)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		f.Close()
	}
	if set.Len() != 2 || info.Format != compalFirmwareFormat {
		t.Fatalf("set contains %d pieces with format %s", set.Len(), info.Format)
	}
	b := NewBackend(Options{})
	if _, err = b.Open(context.Background(), req); err == nil || b.State() != frontend.StateEmpty {
		t.Fatal("unrecognized Motorola data opened")
	}
	if err := os.WriteFile(filepath.Join(dir, "other.wbin"), []byte("other"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, _, err = inspectFirmwareDirectory(req); err == nil {
		t.Fatal("accepted mixed handset firmware")
	}
}

func TestPrivateCompalFirmwareFrames(t *testing.T) {
	for _, tc := range []struct {
		name, dirEnv, profile, hash string
		frames                      int
		digitFrame, deletedFrame    string
	}{
		{"C139 SIM card absent", "ARAM_MOTOROLA_C139_REFERENCE_DIR", "motorola.c139.e86.1.0.01", "5f00126a60acc60690359bf9fa7781eebcae27f34ab9b24a48c0e5e09efc9544", 220, "124c168df97ccf317ddc5d38280b347e9539df53a2c9189573da9bf5fb8d24ac", "80205d55c78097c0689508da0a9acfd753d43a7f7c91ff2c7b162209b4526ab5"},
		{"C155 language-pack error", "ARAM_MOTOROLA_C155_BASE_DIR", "motorola.c155.0.4.84", "ad12d233ee5b1899cdeb0756a1672dd1c1c26384f1bcb1e4f3b6ecbab0f35b42", 60, "", ""},
		{"C155 insert SIM", "ARAM_MOTOROLA_C155_SERVICE_DIR", "motorola.c155.0.4.84", "e5a00e4e0deb98155b32303f7a1fe21f750ff8455488d05b1536b85b130280b1", 340, "8a97eadcf666bc21d8ab21c8e4c9fa5523ef7ede0e58dd857136de94a9d32ddc", "e5a00e4e0deb98155b32303f7a1fe21f750ff8455488d05b1536b85b130280b1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := os.Getenv(tc.dirEnv)
			if dir == "" {
				t.Skip("reference directory not configured")
			}
			ctx := context.Background()
			b := NewBackend(Options{MediaRoot: t.TempDir()})
			defer func() {
				if err := b.Close(); err != nil {
					t.Error(err)
				}
			}()
			info, err := b.Open(ctx, frontend.OpenRequest{Path: dir, Firmware: true})
			if err != nil {
				t.Fatal(err)
			}
			if info.ProfileID != tc.profile {
				t.Fatalf("profile %s, want %s", info.ProfileID, tc.profile)
			}
			if inserted, supported := b.OfflineSIM(); !supported || !inserted {
				t.Fatal("new product session has no test SIM")
			}
			if err := b.Execute(ctx, frontend.CommandStart); err != nil {
				t.Fatal(err)
			}
			if tc.digitFrame != "" {
				if err := b.RestartWithOfflineSIM(ctx, false); err != nil {
					t.Fatal(err)
				}
			}
			for range tc.frames {
				if err := b.RunFrame(ctx); err != nil {
					t.Fatal(err)
				}
			}
			frame := b.VideoFrame()
			rendered, ok := frame.Image.(*image.RGBA)
			if !ok || frame.Sequence == 0 {
				t.Fatalf("frame missing after %d ticks", uint64(tc.frames)*DefaultInstructionsPerFrame)
			}
			if got := fmt.Sprintf("%x", sha256.Sum256(rendered.Pix)); got != tc.hash {
				t.Fatalf("LCD hash %s, want %s", got, tc.hash)
			}
			if tc.digitFrame == "" {
				return
			}
			// Short host clicks must reach the matrix while the guest gates its CPU.
			for _, click := range []struct{ control, hash string }{{"num1", tc.digitFrame}, {"soft-right", tc.deletedFrame}} {
				for _, pressed := range []bool{true, false} {
					if err := b.QueueInput(frontend.InputEvent{Control: click.control, Pressed: pressed}); err != nil {
						t.Fatal(err)
					}
				}
				for range 14 {
					if err := b.RunFrame(ctx); err != nil {
						t.Fatal(err)
					}
				}
				image := b.VideoFrame().Image.(*image.RGBA)
				if got := fmt.Sprintf("%x", sha256.Sum256(image.Pix)); got != click.hash {
					t.Fatalf("LCD after %s: %s, want %s", click.control, got, click.hash)
				}
				if len(b.inputHolds) != 0 {
					t.Fatal("guest key remained held after a click")
				}
			}
		})
	}
}

func TestPrivateCompalOfflineSIMHomes(t *testing.T) {
	for _, tc := range []struct{ model, dirEnv, boot, home, menu string }{
		{"C139", "ARAM_MOTOROLA_C139_REFERENCE_DIR", "82a0e3f12edd10bd590dd710122f987d5c8752e94a2c4d8840f2bc3949424239", "2077f804757e17a6a5eec0eca42420aeb7a06cf15bc6bdc1b9f376232d8586cc", "aa2c64edda0a73abbf730d9a0a3586bf8e5d97dde206495eed31c57ed778d7b8"},
		{"C155", "ARAM_MOTOROLA_C155_SERVICE_DIR", "207a7766ee5c1b360b3ffcc5532be8288b4f696088dda617875d19e2871b7983", "65532c72f0218469a2706a90dd1e668eb42d94cd59e59c1497f0055a32c86991", "04f0053fe7e12ca6d031f1774a6a98e29fe61f267080fa8de8df1a0461b312ca"},
	} {
		t.Run(tc.model, func(t *testing.T) {
			dir := os.Getenv(tc.dirEnv)
			if dir == "" {
				t.Skip("reference firmware directory not configured")
			}
			ctx := context.Background()
			b := NewBackend(Options{MediaRoot: t.TempDir()})
			defer b.Close()
			if _, err := b.Open(ctx, frontend.OpenRequest{Path: dir, Firmware: true}); err != nil {
				t.Fatal(err)
			}
			if err := b.Execute(ctx, frontend.CommandStart); err != nil {
				t.Fatal(err)
			}
			frame := func(n int, hash string, animationFrames int) {
				t.Helper()
				for range n {
					if err := b.RunFrame(ctx); err != nil {
						t.Fatal(err)
					}
				}
				for i := 0; ; i++ {
					rgba, ok := b.VideoFrame().Image.(*image.RGBA)
					if !ok {
						t.Fatal("LCD missing")
					}
					got := fmt.Sprintf("%x", sha256.Sum256(rgba.Pix))
					if got == hash {
						return
					}
					if i == animationFrames {
						t.Fatalf("LCD after %d frames: %s, want %s", n+i, got, hash)
					}
					if err := b.RunFrame(ctx); err != nil {
						t.Fatal(err)
					}
				}
			}
			click := func(control string) {
				t.Helper()
				for _, down := range []bool{true, false} {
					if err := b.QueueInput(frontend.InputEvent{Control: control, Pressed: down}); err != nil {
						t.Fatal(err)
					}
				}
			}
			frame(600, tc.boot, 0)
			click("soft-right")
			frame(100, tc.home, 0)
			click("menu")
			frame(10, tc.menu, 100)
			before, err := b.currentMachine().SaveMedia()
			if err != nil {
				t.Fatal(err)
			}
			if err := b.RestartWithOfflineSIM(ctx, false); err != nil {
				t.Fatal(err)
			}
			after, err := b.currentMachine().SaveMedia()
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before.Flash, after.Flash) || b.VideoFrame().Image != nil || b.State() != frontend.StateRunning {
				t.Fatal("SIM change lost NOR, retained stale LCD or failed to restart")
			}
			if inserted, supported := b.OfflineSIM(); !supported || inserted {
				t.Fatal("SIM still inserted")
			}
		})
	}
}
