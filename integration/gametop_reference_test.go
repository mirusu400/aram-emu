//go:build windows || darwin || linux

package integration

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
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

// gameTopReport frames one board score the way the game-top library sends it.
func gameTopReport(title, board, score uint32) string {
	be := binary.BigEndian
	frame := be.AppendUint32(nil, 0x04050000)
	frame = be.AppendUint32(frame, title)
	frame = append(frame, make([]byte, 24)...)
	frame = be.AppendUint32(frame, 1)
	frame = be.AppendUint32(frame, board)
	return string(be.AppendUint32(frame, score))
}

// game-top titles fetch their boards from the publisher's gateways, and
// 너구리2003 offers the publisher's notice from its menu. A rival's better
// score makes each board place the handset second.
func TestReferenceGameTop(t *testing.T) {
	const (
		rank = "rank.game-top.com"
		pm   = "pm.game-top.com"
	)
	const (
		boardKeys  = "300 ok 60 down 20 down 20 down 20 ok 60 down 30 ok 60 num1 60 120"
		bubbleKeys = "300 ok 60 down 40 down 40 down 40 ok 60 num1 60 num1 60 120"
	)
	tests := []struct {
		name, variable string
		host           string
		port           uint16
		rivals         []string
		own            string
		keys           string
		request        string
		region         image.Rectangle
		hash           string
	}{
		// 랭킹보기, 서버점수, then 1 to connect.
		{"arkanoid", "ARAM_GAMETOP_ARKANOID_PACKAGE", rank, 43145, []string{gameTopReport(0x01000000, 3, 90000)}, "",
			boardKeys, "04050000", image.Rect(28, 44, 140, 152), "c82e22e2fd72f839d00e75cb7e7c96f2d68b1afd746d74b79eb9561e0e229c18"},
		// 랭킹보기, 서버랭킹 보기, then 1 to connect. The view sends no
		// score before the handset has played, so an earlier report ranks it.
		{"bubble-bobble", "ARAM_GAMETOP_BUBBLE_BOBBLE_PACKAGE", rank, 43145, []string{gameTopReport(0x01000000, 1, 90000)},
			gameTopReport(0x01000000, 1, 5000), bubbleKeys, "04050000", image.Rect(24, 28, 150, 124), "a0aa86becbb4a6ac92ca6836c6bdbdaa5105a4b3a6bf89616c6de514d082e811"},
		{"bubble-bobble-jakhwa", "ARAM_GAMETOP_BUBBLE_BOBBLE_JAKHWA_PACKAGE", rank, 43145, []string{gameTopReport(0x01000000, 1, 90000)},
			gameTopReport(0x01000000, 1, 5000), bubbleKeys, "04050000", image.Rect(24, 28, 150, 124), "6f42189c17af59642d47a7ee9e3d445d97d07172c06ab5d12dc774e2a669e89d"},
		// 랭킹, 서버 랭킹, then 1 to accept the charge.
		{"double-dragon", "ARAM_GAMETOP_DOUBLE_DRAGON_PACKAGE", pm, 43145, []string{gameTopReport(0x0101392d, 1, 90000)}, "",
			boardKeys, "04050000", image.Rect(28, 66, 150, 182), "96b8d17894399df43f89c77bd3b12f00cd9c3eb0a97e634cef12ccd69cb21451"},
		// The menu offers the notice; 1 connects.
		{"raccoon-2003-notice", "ARAM_GAMETOP_RACCOON_PACKAGE", "brew.game-top.co.kr", 8000, nil, "",
			"300 num1 60 num1 60 120", "31313030", image.Rect(12, 50, 104, 106), "b8c9b9548cffc7e9138275eca0b3034deb0fc573a0208ea30258a5972e312035"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := os.Getenv(tc.variable)
			if path == "" {
				t.Skip(tc.variable + " is not set")
			}
			isolateHandsets(t)
			if tc.rivals != nil {
				reportRivalDatagram(t, tc.host, tc.port, tc.rivals...)
			}
			if tc.own != "" {
				reportDatagram(t, "01012341234", tc.host, tc.port, tc.own)
			}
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
			var requests []string
			f.SocketExchange = func(host string, port uint16, offset uint64, frame []byte, limit uint64) ([]byte, error) {
				reply, err := exchange(host, port, offset, frame, limit)
				if err != nil {
					t.Errorf("handset exchange: %v", err)
				} else if protocol.SocketEndpoint(host, port) != "" && len(frame) > 3 {
					requests = append(requests, fmt.Sprintf("%x", frame[:4]))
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
			if want := []string{tc.request}; !slices.Equal(requests, want) {
				t.Fatalf("requests %q, want %q", requests, want)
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
