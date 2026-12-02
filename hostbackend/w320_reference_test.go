package hostbackend

import (
	"context"
	"crypto/sha256"
	"fmt"
	"image"
	"image/draw"
	"os"
	"testing"
	"time"

	"github.com/mirusu400/aram-frontend/frontend"
)

func TestW320FirstSetupThroughFirmwarePicker(t *testing.T) {
	directory := os.Getenv("ARAM_SAMSUNG_W320_HOME_REFERENCE")
	if directory == "" {
		t.Skip("ARAM_SAMSUNG_W320_HOME_REFERENCE is not configured")
	}
	private := t.TempDir()
	t.Setenv("APPDATA", private)
	t.Setenv("XDG_CONFIG_HOME", private)
	options := DefaultSystemOptions()
	options.MediaRoot = private
	options.InstructionsPerFrame = 1_000_000
	backend := NewBackend(Options{System: options})
	defer backend.Close()
	shell := frontend.NewShell(backend, firmwarePicker{directory: directory}, "")
	shell.DispatchExternalCommand("file.open_firmware")
	for deadline := time.Now().Add(time.Minute); backend.State() == frontend.StateEmpty; {
		if time.Now().After(deadline) {
			t.Fatal("W320 firmware picker did not open the directory")
		}
		if err := shell.Update(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Millisecond)
	}
	ctx := context.Background()
	frames := func(n int) {
		t.Helper()
		if backend.State() != frontend.StateRunning {
			if err := backend.Execute(ctx, frontend.CommandStart); err != nil {
				t.Fatal(err)
			}
		}
		for range n {
			if err := backend.RunFrame(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}
	panel := func(name string, area image.Rectangle, want string) {
		t.Helper()
		frame := backend.VideoFrame().Image
		if frame == nil {
			t.Fatal("W320 did not produce video")
		}
		crop := image.NewRGBA(image.Rect(0, 0, area.Dx(), area.Dy()))
		draw.Draw(crop, crop.Bounds(), frame, area.Min, draw.Src)
		if got := fmt.Sprintf("%x", sha256.Sum256(crop.Pix)); got != want {
			t.Fatalf("%s panel digest = %s, want %s", name, got, want)
		}
	}
	tap := func(control string) {
		t.Helper()
		if err := backend.QueueInput(frontend.InputEvent{Control: control, Pressed: true}); err != nil {
			t.Fatal(err)
		}
		frames(16)
		if err := backend.QueueInput(frontend.InputEvent{Control: control, Pressed: false}); err != nil {
			t.Fatal(err)
		}
		frames(120)
	}
	frames(600)
	if err := backend.Execute(ctx, frontend.CommandReset); err != nil {
		t.Fatal(err)
	}
	frames(2000)
	panel("Korean first-run setup", image.Rect(31, 111, 210, 183), "5c0381f134d86f7abca816930e990d56981c2f0cf4dd4e61df65e292c33a9305")
	tap("right")
	panel("No selected", image.Rect(29, 205, 212, 247), "c7f9b4942258ea0bc0fb606d0705d6a294dc683ab36dddab9e5494031ad5db70")
	tap("ok")
	panel("repeat setup on next power-on", image.Rect(29, 104, 211, 197), "0bf037f1fd3988cdaa5b777f3a0b92f171eb9e9587e143c04de74fc6d45621b0")
	tap("right")
	tap("ok")
	frames(430)

	// The wallpaper animates, but the black NATE/OK lettering stays fixed.
	frame := backend.VideoFrame().Image
	if frame == nil {
		t.Fatal("W320 home did not produce video")
	}
	var letters []byte
	for y := 146; y < 180; y++ {
		for x := 95; x < 145; x++ {
			r, g, b, _ := frame.At(x, y).RGBA()
			var dark byte
			if max(r, g, b) < 62*257 {
				dark = 1
			}
			letters = append(letters, dark)
		}
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(letters)); got != "fc3aebe0df84e7adf6f59f524496ecd60605f8f679384922187dea8057914751" {
		t.Fatalf("W320 NATE home lettering digest = %s", got)
	}
}
