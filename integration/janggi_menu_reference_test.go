//go:build windows || darwin || linux

package integration

import (
	"crypto/sha256"
	"fmt"
	"image"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestReferenceJanggiRankingAndFees(t *testing.T) {
	path := referenceJanggiPackage(t)
	isolateHandsets(t)
	catalog := httptest.NewServer(http.NotFoundHandler())
	defer catalog.Close()
	player := openReferenceJanggi(t, path, catalog.URL)
	playHandsetKeys(t, player.NativeHandset, "30 ok 30 ok 30 ok 90 ok 90")
	if !player.sawReply(0x40) {
		t.Fatal("the first handset did not log in")
	}

	reader := openReferenceJanggi(t, path, catalog.URL)
	playHandsetKeys(t, reader.NativeHandset, "30 ok 30 ok 30 down down down down down ok 90")
	if !reader.sawCommand(0x20) || !reader.sawReply(0x60) {
		t.Fatal("the ranking menu did not receive its player list")
	}
	// The guest draws the first handset's default name (01012341234) in its
	// populated ranking row. The crop excludes the grade, icons and backdrop.
	checkJanggiText(t, reader.VideoFrame().Image, image.Rect(65, 44, 143, 56),
		"285f2f76325e396636872b042d35b5fa45c62997d5dd1af1724943742e440c8b")
	// The position under that name is 1등 for the only registered player.
	checkJanggiText(t, reader.VideoFrame().Image, image.Rect(67, 76, 89, 90),
		"3e1143b5228c84cb1a9975b4094e75e41aab192a83e354796677574c45750046")

	guide := openReferenceJanggi(t, path, catalog.URL)
	playHandsetKeys(t, guide.NativeHandset, "30 ok 30 ok 30 down down down down down down ok 90")
	// The rate in the original Korean information-usage guide comes from the
	// server. Check the rendered zero followed by the unit in the first line
	// that gives a price.
	checkJanggiText(t, guide.VideoFrame().Image, image.Rect(114, 86, 148, 100),
		"2034947adc0906e069e7e78d031dd0e65983f06a20f32bf12598e3db5cb2ac5e")
}

func checkJanggiText(t *testing.T, frame image.Image, region image.Rectangle, want string) {
	t.Helper()
	if frame == nil || !region.In(frame.Bounds()) {
		t.Fatalf("missing screen region %v", region)
	}
	text := make([]byte, 0, region.Dx()*region.Dy())
	for y := region.Min.Y; y < region.Max.Y; y++ {
		for x := region.Min.X; x < region.Max.X; x++ {
			r, g, b, _ := frame.At(x, y).RGBA()
			var ink byte
			if r|g|b == 0 {
				ink = 1
			}
			text = append(text, ink)
		}
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(text)); got != want {
		t.Fatalf("unexpected game text at %v: got %s, want %s", region, got, want)
	}
}
