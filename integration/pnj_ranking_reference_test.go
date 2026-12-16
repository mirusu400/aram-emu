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
	"strings"
	"testing"

	"github.com/mirusu400/aram-core/application"
	"github.com/mirusu400/aram-frontend/frontend"
	"github.com/mirusu400/aram-networkd/protocol"
)

// reportRivalDatagram sends a record from another virtual handset before the
// game starts, so the game's own report lands below it on the shared board.
func reportRivalDatagram(t *testing.T, host string, port uint16, frames ...string) {
	t.Helper()
	reportDatagram(t, "01099990000", host, port, frames...)
}

// reportDatagram sends records from another session of the given subscriber.
func reportDatagram(t *testing.T, number, host string, port uint16, frames ...string) {
	t.Helper()
	t.Setenv("ARAM_NETWORK_NUMBER", number)
	rival := NewNativeHandset()
	defer func() { rival.Close(); rival.CloseNetwork() }()
	exchange := rival.factory.(application.Factory).SocketExchange
	for _, frame := range frames {
		if reply, err := exchange(host, port, 0, []byte(frame), 1024); err != nil || len(reply) <= 48 {
			t.Fatalf("rival report %q: %x %v", frame, reply, err)
		}
	}
}

// PNJ titles send their records to the publisher's gateway and show the
// position that comes back. A rival's better record makes each board place
// the handset second.
func TestReferencePNJRankings(t *testing.T) {
	const gateway = "210.118.195.34"
	// The handset first reaches its field after the opening dialogue.
	const talesField = "300 ok 60" + " ok 20 ok 20 ok 20 ok 20 ok 20 ok 20 ok 20 ok 20 ok 20 ok 20 ok 20 ok 20" +
		" ok 20 ok 20 ok 20 ok 20 ok 20 ok 20 ok 20 ok 20 ok 20 ok 20 ok 20 60 soft-left 30 back 30 menu 30 select 30 ok 30 ok 30 ok 30 120"
	tests := []struct {
		name, variable string
		port           uint16
		rival          string
		keys           string
		request        string
		region         image.Rectangle
		hash           string
	}{
		// 랭킹등록 sends the selected slot's experience.
		{"dragon-knight-ex", "ARAM_PNJ_DRAGON_KNIGHT_EX_PACKAGE", 9002, "00020/5000/0/100#",
			"300 ok 60 down 20 down 20 down 20 ok 60 num1 120", "00020/0/0/100",
			image.Rect(40, 65, 140, 140), "cfdd05e6c27bf5d0c684e7b344cb5fdd84b512656f6f4f5413d7fabf7f668151"},
		{"lord-of-knights", "ARAM_PNJ_LORD_OF_KNIGHTS_PACKAGE", 9002, "00014/000005000/0#",
			"300 ok 60 down 20 down 20 down 20 ok 60 ok 60 num1 120", "00014/000000097/0",
			image.Rect(45, 75, 130, 125), "d400afe8e2c02c898267eb7f7c6820677d3c60e8a7cb0a48e531e15e977ff2c9"},
		// Saving opens the ranking prompt from the field menu.
		{"tales-fantasy", "ARAM_PNJ_TALES_FANTASY_PACKAGE", 9002, "00008/000005000/0#",
			talesField + " back 30 down 10 down 10 down 10 down 10 ok 60 ok 60 back 30 num1 120", "00008/000000000/0",
			image.Rect(28, 44, 148, 96), "9271a728b35b7713047df18c6595100ce9db64b2fd844a8d8067f6d2c0fe4f25"},
		// Two-board titles receive one position per record.
		{"reservist", "ARAM_PNJ_RESERVIST_PACKAGE", 9002, "00009/00500/0/00010/000005000/0#",
			"300 ok 60 down 20 down 20 down 20 ok 60 ok 60 num1 120", "00009/00000/0/00010/000000000/0",
			image.Rect(10, 55, 110, 120), "297359d23cf29b9baf7f0ac56cbefa478385b32dd40b1cf5b43f5d2411e10d06"},
		{"cheonsang", "ARAM_PNJ_CHEONSANG_PACKAGE", 9002, "00004/000005000/0/00005/000005000/0#",
			"300 ok 60 down 20 down 20 down 20 ok 60 ok 60 num1 120", "00004/000000000/0/00005/000000000/0",
			image.Rect(10, 8, 110, 98), "e7e937458bc3e401508265809f020b43dd02b7005380d79c9f471d720b75174a"},
		{"macdoria", "ARAM_PNJ_MACDORIA_PACKAGE", 9002, "00015/000005000/0/00016/000005000/0#",
			"300 ok 60 down 20 down 20 down 20 ok 60 ok 60 num1 120", "00015/000000000/0/00016/000000000/0",
			image.Rect(5, 50, 115, 135), "d2544ad0e66ba4e14698bab176f136fae0e631fd0701c131cad2964b4381f403"},
		{"starcard", "ARAM_PNJ_STARCARD_PACKAGE", 9002, "00006/000005000/0#",
			"300 ok 60 down 20 down 20 down 20 ok 60 left 30 ok 120", "00006/000000000/0",
			image.Rect(5, 50, 115, 120), "52d3c5d3caa2f354d5d5cbb844ebc346128a13caac1d3d71246330add678260d"},
		{"pengsoon", "ARAM_PNJ_PENGSOON_PACKAGE", 9001, "005000#",
			"300 ok 60 ok 60 num1 120", "000000",
			image.Rect(10, 48, 112, 92), "e6b54863d3b225213e444d0b698182f8884741f938f4bf32f1e0692a5273750a"},
		{"pushpush", "ARAM_PNJ_PUSHPUSH_PACKAGE", 9002, "00019/0005000/0/100#",
			"300 ok 60 down 20 down 20 down 20 ok 60 ok 60 num1 120", "00019/0000000/0/100",
			image.Rect(40, 65, 136, 150), "f618a05969400b786f224e54faf3ecedc901178594c0937f61f1ac49efcbb925"},
		{"halli-galli", "ARAM_PNJ_HALLI_GALLI_PACKAGE", 9002, "00011/000005000/0#",
			"300 ok 60 down 20 down 20 down 20 down 20 ok 60 ok 60 num1 120", "00011/000000000/0",
			image.Rect(10, 35, 110, 105), "35651183cc9505294362e0e7ead75e1e734fa22ecc4def5229ad488a92bbf060"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := os.Getenv(tc.variable)
			if path == "" {
				t.Skip(tc.variable + " is not set")
			}
			isolateHandsets(t)
			reportRivalDatagram(t, gateway, tc.port, tc.rival)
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
			service := protocol.SocketEndpoint(gateway, tc.port)
			var requests []string
			f.SocketExchange = func(host string, port uint16, offset uint64, frame []byte, limit uint64) ([]byte, error) {
				reply, err := exchange(host, port, offset, frame, limit)
				if err != nil {
					t.Errorf("handset exchange: %v", err)
				} else if protocol.SocketEndpoint(host, port) == service {
					text, _, _ := bytes.Cut(frame, []byte{'#'})
					requests = append(requests, string(text))
				}
				return reply, err
			}
			h.factory = f
			ctx := context.Background()
			if _, err := h.Open(ctx, frontend.OpenRequest{Path: path}); err != nil {
				t.Fatal(err)
			}
			if err := h.Execute(ctx, frontend.CommandStart); err != nil {
				t.Fatal(err)
			}
			playHandsetKeys(t, h, tc.keys)
			if got := strings.Join(requests, " "); got != tc.request {
				t.Fatalf("requests %q, want %q", got, tc.request)
			}
			frame := h.VideoFrame().Image
			if frame == nil || !tc.region.In(frame.Bounds()) {
				t.Fatalf("missing screen region %v", tc.region)
			}
			pixels := image.NewRGBA(image.Rect(0, 0, tc.region.Dx(), tc.region.Dy()))
			draw.Draw(pixels, pixels.Bounds(), frame, tc.region.Min, draw.Src)
			if got := fmt.Sprintf("%x", sha256.Sum256(pixels.Pix)); got != tc.hash {
				t.Fatalf("screen %v digest %s, want %s", tc.region, got, tc.hash)
			}
		})
	}
}
