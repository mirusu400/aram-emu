package systemintegration

import (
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
	for _, name := range []string{"main.M0", "extra.MOT", "notes.txt"} {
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
	}{
		{"C139 SIM card absent", "ARAM_MOTOROLA_C139_REFERENCE_DIR", "motorola.c139.e86.1.0.01", "60e02c217df58a8cc76a7cd09918dea62a2ad27e866f264a88e5c0fb01066934", 220},
		{"C155 language-pack error", "ARAM_MOTOROLA_C155_BASE_DIR", "motorola.c155.0.4.84", "ad12d233ee5b1899cdeb0756a1672dd1c1c26384f1bcb1e4f3b6ecbab0f35b42", 60},
		{"C155 insert SIM", "ARAM_MOTOROLA_C155_SERVICE_DIR", "motorola.c155.0.4.84", "0575c71348379644d0e07a1ae6d2f71dcf7100651ab6a673ee7f6c6d63e0ecf2", 340},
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
			if err := b.Execute(ctx, frontend.CommandStart); err != nil {
				t.Fatal(err)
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
		})
	}
}
