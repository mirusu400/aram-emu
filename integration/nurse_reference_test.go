//go:build windows || darwin || linux

package integration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/draw"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/mirusu400/aram-frontend/frontend"
)

func TestReferenceNurseTycoonGifts(t *testing.T) {
	path := os.Getenv("ARAM_NURSE_TYCOON_PACKAGE")
	if path == "" {
		t.Skip("set ARAM_NURSE_TYCOON_PACKAGE to the original LGT Nurse Tycoon 2 archive")
	}
	isolateHandsets(t)
	catalog := httptest.NewServer(http.NotFoundHandler())
	defer catalog.Close()
	ctx := context.Background()
	start := func(h *NativeHandset) {
		t.Helper()
		if _, err := h.Open(ctx, frontend.OpenRequest{Path: path}); err != nil {
			t.Fatal(err)
		}
		if err := h.Execute(ctx, frontend.CommandStart); err != nil {
			t.Fatal(err)
		}
	}
	open := func() *NativeHandset {
		t.Helper()
		h := NewNativeHandset()
		t.Cleanup(func() { h.Close(); h.CloseNetwork() })
		h.cheatStore.baseURL = catalog.URL
		if err := h.ConfigureStateRoot(t.TempDir()); err != nil {
			t.Fatal(err)
		}
		start(h)
		return h
	}
	first, second := open(), open()
	// The confirmation text includes the sender's handset number.
	if first.VirtualHandsetNumber() != "01012341234" || second.VirtualHandsetNumber() != "01012341235" {
		t.Fatal("unexpected isolated handset numbers")
	}
	expectDialog := func(h *NativeHandset, label, hash string) {
		t.Helper()
		f := h.VideoFrame().Image
		if f == nil {
			t.Fatal("guest has no video frame")
		}
		crop := image.Rect(64, 129, 172, 174)
		pixels := image.NewRGBA(image.Rect(0, 0, crop.Dx(), crop.Dy()))
		draw.Draw(pixels, pixels.Bounds(), f, crop.Min, draw.Src)
		actual := sha256.Sum256(pixels.Pix)
		if hex.EncodeToString(actual[:]) != hash {
			t.Fatalf("expected %s confirmation, dialog pixels %x", label, actual)
		}
	}
	const menu = "40 ok 95 ok 70 ok 80 ok 80 left 55 ok 35"
	playHandsetKeys(t, first, menu+" ok 35 ok 40 ok 120")
	expectDialog(first, "50 꽁 purchased", "d3b06a41b458640f94d09616bef28bfbeea78ed4ca27fc0d93ff21176f2be984")
	playHandsetKeys(t, first, "ok 40 back 40 down 20 ok 35 ok 20 num0 num1 num0 num1 num2 num3 num4 num1 num2 num3 num5 down num5 ok 25 ok 90")
	expectDialog(first, "5 꽁 sent", "a397e238934a3e2b1e94826e3cddc68e2356848c9394ea85c502ae082e2564ad")
	playHandsetKeys(t, second, menu+" down 20 down 20 ok 25 ok 80")
	expectDialog(second, "5 꽁 from the first handset", "e44a8b1eea2f33bfc35ecf837c87d5ab116ef533a9bd3537711d8c32c9bddf9d")
	playHandsetKeys(t, second, "ok 25 ok 25 ok 80")
	expectDialog(second, "empty gift inbox", "df33a986e4f031d66f62e05144efc65cc43990b9fe96942ebe76ea6cf0098977")
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	start(first)
	playHandsetKeys(t, first, menu+" down 20 ok 40")
	expectDialog(first, "45 꽁 after reopening the game", "de0dde5964f04f82d34a4279aeaff73bc4badda3558e610a8aa3e1dd84f56cdb")
}
