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
		{"C139 SIM card absent", "ARAM_MOTOROLA_C139_REFERENCE_DIR", "motorola.c139.e86.1.0.01", "60e02c217df58a8cc76a7cd09918dea62a2ad27e866f264a88e5c0fb01066934", 220, "ecdd8ae9fec0f264abe3be3c0bf27ac123147f1d7866f276c854c5f8c2e35715", "5b76367e79c7370d4865d4e068e59a56f47752e33d60079b7789216d9eef9e30"},
		{"C155 language-pack error", "ARAM_MOTOROLA_C155_BASE_DIR", "motorola.c155.0.4.84", "ad12d233ee5b1899cdeb0756a1672dd1c1c26384f1bcb1e4f3b6ecbab0f35b42", 60, "", ""},
		{"C155 insert SIM", "ARAM_MOTOROLA_C155_SERVICE_DIR", "motorola.c155.0.4.84", "0575c71348379644d0e07a1ae6d2f71dcf7100651ab6a673ee7f6c6d63e0ecf2", 340, "4754ba6be4a54f6843bc41a7133ba0fe769c2f56983d52dd9ae385c1117d1de4", "0575c71348379644d0e07a1ae6d2f71dcf7100651ab6a673ee7f6c6d63e0ecf2"},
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
		{"C139", "ARAM_MOTOROLA_C139_REFERENCE_DIR", "0300263a4059295790fdd8113b69f698d62f4a9cdf152dc5edf93bc9d5453fb1", "0300263a4059295790fdd8113b69f698d62f4a9cdf152dc5edf93bc9d5453fb1", "aa2c64edda0a73abbf730d9a0a3586bf8e5d97dde206495eed31c57ed778d7b8"},
		{"C155", "ARAM_MOTOROLA_C155_SERVICE_DIR", "174d73b39f80b56257da75b19909ce93e6d9168aa8b1e23035582e71066f24cd", "5274ae0a6673e70e71e2ea5eda0f5f044450f4bff874c97ed8560eb17d6c1b33", "04f0053fe7e12ca6d031f1774a6a98e29fe61f267080fa8de8df1a0461b312ca"},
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
			frame := func(n int, hash string) {
				t.Helper()
				for range n {
					if err := b.RunFrame(ctx); err != nil {
						t.Fatal(err)
					}
				}
				rgba, ok := b.VideoFrame().Image.(*image.RGBA)
				if !ok {
					t.Fatal("LCD missing")
				}
				if got := fmt.Sprintf("%x", sha256.Sum256(rgba.Pix)); got != hash {
					t.Fatalf("LCD after %d frames: %s, want %s", n, got, hash)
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
			frame(600, tc.boot)
			if tc.model == "C155" {
				click("soft-right")
				frame(40, tc.home)
			}
			click("menu")
			frame(40, tc.menu)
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
