package systemintegration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"image"
	"os"
	"testing"

	"github.com/mirusu400/aram-core/systemmachine"
	"github.com/mirusu400/aram-frontend/frontend"
)

func TestPrivateC215HomeAndDial(t *testing.T) {
	dir := os.Getenv("ARAM_MOTOROLA_C215_REFERENCE_DIR")
	if dir == "" {
		t.Skip("reference directory not configured")
	}
	ctx := context.Background()
	backend := NewBackend(Options{MediaRoot: t.TempDir()})
	t.Cleanup(func() {
		if err := backend.Close(); err != nil {
			t.Error(err)
		}
	})
	info, err := backend.Open(ctx, frontend.OpenRequest{Path: dir, Firmware: true})
	if err != nil || info.ProfileID != "motorola.c215.03.21" {
		t.Fatalf("open C215 directory: profile %q, error %v", info.ProfileID, err)
	}
	if inserted, available := backend.OfflineSIM(); inserted || available {
		t.Fatal("C215 unexpectedly exposes an offline SIM reader")
	}
	machine := backend.currentMachine()
	factory, err := machine.SaveMedia()
	if err != nil {
		t.Fatal(err)
	}
	if err := backend.Execute(ctx, frontend.CommandStart); err != nil {
		t.Fatal(err)
	}
	run := func(frames int) {
		t.Helper()
		for range frames {
			if err := backend.RunFrame(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}
	tap := func(key string) {
		t.Helper()
		for _, pressed := range []bool{true, false} {
			if err := backend.QueueInput(frontend.InputEvent{Control: key, Pressed: pressed}); err != nil {
				t.Fatal(err)
			}
		}
		run(15)
	}
	checkFrame := func(want string) {
		t.Helper()
		frame := backend.VideoFrame()
		im, ok := frame.Image.(*image.RGBA)
		if !ok || frame.Sequence == 0 {
			t.Fatal("missing C215 framebuffer")
		}
		if got := fmt.Sprintf("%x", sha256.Sum256(im.Pix)); got != want {
			t.Fatalf("guest LCD hash %s, want %s", got, want)
		}
	}
	run(220)
	tap("end")
	checkFrame("0b816ce7e83a91025345b064675618f6fe22f6051d019dc2c8d2799c86edb08a")
	for _, key := range []string{"num1", "num2", "num3"} {
		tap(key)
	}
	checkFrame("6f7bb63da568e7fa2e9714f63d75f813861a5b3464f4194f9ee4bd25e23907f9")
	formatted, err := machine.SaveMedia()
	if err != nil || bytes.Equal(factory.Flash, formatted.Flash) {
		t.Fatalf("expected formatted C215 NOR: %v", err)
	}
	if err := machine.PowerCycle(); err != nil {
		t.Fatal(err)
	}
	if machine.Position().PC != 0 || machine.Framebuffer() != nil {
		t.Fatal("C215 reset did not clear CPU and display")
	}
	after, err := machine.SaveMedia()
	if err != nil || !bytes.Equal(formatted.Flash, after.Flash) {
		t.Fatalf("C215 power cycle changed NOR: %v", err)
	}
	for _, media := range []systemmachine.MediaState{factory, formatted} {
		if err := machine.LoadMedia(media); err != nil {
			t.Fatal(err)
		}
		restored, err := machine.SaveMedia()
		if err != nil || !bytes.Equal(media.Flash, restored.Flash) {
			t.Fatalf("C215 restore changed NOR: %v", err)
		}
	}
	run(220)
	tap("end")
	checkFrame("0b816ce7e83a91025345b064675618f6fe22f6051d019dc2c8d2799c86edb08a")
}
