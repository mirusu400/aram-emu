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
	"testing"

	"github.com/mirusu400/aram-core/application"
	"github.com/mirusu400/aram-frontend/frontend"
	"github.com/mirusu400/aram-networkd/protocol"
)

// Gravity's KTF BREW Ragnarok Mobile Magician and Merchant editions exchange
// datagrams with the virtual ranking server on port 9798.
func TestReferenceRagnarokMobileNetwork(t *testing.T) {
	type screen struct {
		keys     string
		commands []byte
		region   image.Rectangle
		hash     string
	}
	tests := []struct {
		name, service, variable string
		screens                 []screen
	}{
		{"magician-ranking", protocol.MagicianRanking, "ARAM_RAGNAROK_MAGICIAN_PACKAGE", []screen{
			// 랭킹보기, accept the packet charge and read the handset's rank.
			{"400 ok 60 ok 60 down 30 down 30 ok 60 star 60", []byte{0x23}, image.Rect(31, 84, 145, 126), "87ae541df4d22d488b647d7720cd2ddf9519b94a5d4e27ca2281e2f0b8eaa912"},
			// 정보이용료안내 reads the per-packet fee from the server.
			{"ok 30 down 30 down 30 down 30 down 30 ok 60", []byte{0x24}, image.Rect(31, 100, 146, 144), "b3704a37d82026149bace0284f6ce55859157a722eeefa021152067abaee7ee6"},
		}},
		{"magician-zeny-transfer", protocol.MagicianRanking, "ARAM_RAGNAROK_MAGICIAN_PACKAGE", []screen{
			// Start a new game, open the Kafra service's 전송 and enter an
			// authorization code twice. No online account accepts it.
			{"400 ok 60 ok 60 ok 60 ok 30 ok 60 right 20 right 20 right 20 ok 40 ok 40 down 30 ok 40 ok 40 ok 40 " +
				"num1 num2 num3 num4 ok 10 num1 num2 num3 num4 ok 40 40 40 40 40 ok 40",
				[]byte{0x20}, image.Rect(36, 90, 138, 124), "4321c66dbea9008bd746d59bd4a67765762f0f856e4a5bd61ccf8936e443b31c"},
		}},
		{"merchant-ranking", protocol.MerchantRanking, "ARAM_RAGNAROK_MERCHANT_PACKAGE", []screen{
			// RANKING, confirm the registration and read the handset's rank.
			{"450 ok 60 down 20 down 20 down 20 down 20 ok 60 star 60", []byte{0x23}, image.Rect(40, 88, 136, 120), "5536e9fdd14e0692563b7871be83e957609f5405ba39544a2415a7fec1207026"},
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := os.Getenv(tc.variable)
			if path == "" {
				t.Skip(tc.variable + " is not set")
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
			var commands []byte
			f.SocketExchange = func(host string, port uint16, offset uint64, frame []byte, limit uint64) ([]byte, error) {
				reply, err := exchange(host, port, offset, frame, limit)
				if err != nil {
					t.Errorf("handset exchange: %v", err)
				} else if protocol.SocketEndpoint(host, port) == tc.service && len(frame) != 0 {
					commands = append(commands, frame[0])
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
			for _, screen := range tc.screens {
				playHandsetKeys(t, h, screen.keys)
				if !bytes.Equal(commands, screen.commands) {
					t.Fatalf("commands %x, want %x", commands, screen.commands)
				}
				commands = nil
				frame := h.VideoFrame().Image
				if frame == nil || !screen.region.In(frame.Bounds()) {
					t.Fatalf("missing screen region %v", screen.region)
				}
				pixels := image.NewRGBA(image.Rect(0, 0, screen.region.Dx(), screen.region.Dy()))
				draw.Draw(pixels, pixels.Bounds(), frame, screen.region.Min, draw.Src)
				if got := fmt.Sprintf("%x", sha256.Sum256(pixels.Pix)); got != screen.hash {
					t.Errorf("screen %v digest %s, want %s", screen.region, got, screen.hash)
				}
			}
		})
	}
}
