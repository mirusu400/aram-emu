package systemintegration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"image"
	"os"
	"testing"

	"github.com/mirusu400/aram-core/loader/motorola/v60s"
	"github.com/mirusu400/aram-frontend/frontend"
)

func TestMotorolaBinaryRouting(t *testing.T) {
	header := make([]byte, 36)
	if got := identifyMotorolaBinary(bytes.NewReader(header)); got != "" {
		t.Fatal(got)
	}
	copy(header[32:], "QCOM")
	if got := identifyMotorolaBinary(bytes.NewReader(header)); got != c215FirmwareFormat {
		t.Fatal(got)
	}
	clear(header)
	binary.LittleEndian.PutUint32(header, 0xea000047)
	binary.LittleEndian.PutUint32(header[4:], 0xe59ff044)
	binary.LittleEndian.PutUint32(header[28:], 0xe59ff040)
	if got := identifyMotorolaBinary(bytes.NewReader(header)); got != v60sFirmwareFormat {
		t.Fatal(got)
	}
}

func TestPrivateV60sFirmwareDirectory(t *testing.T) {
	directory := os.Getenv("ARAM_MOTOROLA_V60S_REFERENCE_DIR")
	if directory == "" {
		t.Skip("reference directory not configured")
	}
	ctx := context.Background()
	b := NewBackend(Options{MediaRoot: t.TempDir()})
	t.Cleanup(func() {
		if err := b.Close(); err != nil {
			t.Error(err)
		}
	})
	info, err := b.Open(ctx, frontend.OpenRequest{Path: directory, Firmware: true})
	if err != nil || info.ProfileID != v60s.V60S020F05ProfileID {
		t.Fatalf("open V60s: %s, %v", info.ProfileID, err)
	}
	if err := b.Execute(ctx, frontend.CommandStart); err != nil {
		t.Fatal(err)
	}
	for _, stage := range []struct {
		key    string
		frames int
		hash   string
	}{
		{"", 180, "d02f211074a317c05e4d67a74f9f8563104c552a8177e4293ce8d9b162862946"},
		{"menu", 15, "901a5d4b3090e72c82d26b6aa569edf1e6ea2b55e9ff8d330d5295b3bc6d5902"},
		{"soft-left", 15, "d02f211074a317c05e4d67a74f9f8563104c552a8177e4293ce8d9b162862946"},
		{"num1", 15, "2c07516cfa8e548bb6091cb2a8cfeda146455dd95c88b404ca59427e2187ef4e"},
	} {
		if stage.key != "" {
			for _, pressed := range []bool{true, false} {
				if err := b.QueueInput(frontend.InputEvent{Control: stage.key, Pressed: pressed}); err != nil {
					t.Fatal(err)
				}
			}
		}
		for range stage.frames {
			if err := b.RunFrame(ctx); err != nil {
				t.Fatal(err)
			}
		}
		frame, ok := b.VideoFrame().Image.(*image.RGBA)
		if !ok || fmt.Sprintf("%x", sha256.Sum256(frame.Pix)) != stage.hash {
			t.Fatalf("unexpected V60s framebuffer after %q", stage.key)
		}
	}
}
