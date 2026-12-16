//go:build windows || darwin || linux

package integration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"image"
	"image/draw"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"testing"

	"github.com/mirusu400/aram-core/application"
	"github.com/mirusu400/aram-frontend/frontend"
	"github.com/mirusu400/aram-networkd/protocol"
)

// GNC's KTF BREW 수퍼맨리턴즈 sends its RANKING score URL to GNC's gateway as
// a carrier datagram and shows the position the gateway returns.
func TestReferenceGNCSupermanRanking(t *testing.T) {
	path := os.Getenv("ARAM_SUPERMAN_RETURNS_PACKAGE")
	if path == "" {
		t.Skip("set ARAM_SUPERMAN_RETURNS_PACKAGE to the original KTF BREW Superman Returns archive")
	}
	isolateHandsets(t)
	t.Setenv("ARAM_NETWORK_NUMBER", "01012341234")
	catalog := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(catalog.Close)
	h := NewNativeHandset()
	t.Cleanup(func() { h.Close(); h.CloseNetwork() })
	h.cheatStore.baseURL = catalog.URL
	if err := h.ConfigureStateRoot(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	f := h.factory.(application.Factory)
	exchange := f.SocketExchange
	var urls []string
	f.SocketExchange = func(host string, port uint16, offset uint64, frame []byte, limit uint64) ([]byte, error) {
		reply, err := exchange(host, port, offset, frame, limit)
		if err != nil {
			t.Errorf("handset exchange: %v", err)
		} else if protocol.SocketEndpoint(host, port) == protocol.GNCSupermanRanking && len(frame) > 8 {
			url, _, _ := bytes.Cut(frame[8:], []byte{0})
			urls = append(urls, string(url))
		}
		return reply, err
	}
	h.factory = f
	ctx := context.Background()
	info, err := h.Open(ctx, frontend.OpenRequest{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	if info.SHA256 != "585412b27d6faccb4729fbb2048ac9f15295fba1cb8ca1babf20e431f28484ea" {
		t.Fatalf("unexpected Superman Returns archive %s", info.SHA256)
	}
	if err := h.Execute(ctx, frontend.CommandStart); err != nil {
		t.Fatal(err)
	}
	// Open RANKING, the fifth title menu entry, and confirm registration.
	playHandsetKeys(t, h, "300 ok 60 ok 60 ok 60 ok 60 down 20 down 20 down 20 down 20 ok 100 num1 220")
	if want := []string{"http://mobile2.gncint.com/TongHab/KTF_B_SUPER.php?exp=0"}; !slices.Equal(urls, want) {
		t.Fatalf("score URLs %q, want %q", urls, want)
	}
	frame := h.VideoFrame().Image
	region := image.Rect(20, 50, 156, 140)
	if frame == nil || !region.In(frame.Bounds()) {
		t.Fatalf("missing screen region %v", region)
	}
	pixels := image.NewRGBA(image.Rect(0, 0, region.Dx(), region.Dy()))
	draw.Draw(pixels, pixels.Bounds(), frame, region.Min, draw.Src)
	// Level 1, experience 0, position 1.
	if got := fmt.Sprintf("%x", sha256.Sum256(pixels.Pix)); got != "8115160a0573cb5976e487f8de100e32df44db023b7ea8092f55e33500573d09" {
		t.Fatalf("ranking digest %s", got)
	}
}
