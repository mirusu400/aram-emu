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
	"strings"
	"testing"

	"github.com/mirusu400/aram-core/application"
	"github.com/mirusu400/aram-frontend/frontend"
	"github.com/mirusu400/aram-networkd/protocol"
)

// TestReferenceGamevilRankings registers each Gamevil title's record with the
// bundled server from the game's ranking menu and checks the board it draws.
func TestReferenceGamevilRankings(t *testing.T) {
	tests := []struct {
		name, variable string
		port           uint16
		keys           string
		// commands lists the command words of the requests the game sends.
		commands string
		region   image.Rectangle
		hash     string
	}{
		// 랭킹보기, 일반모드, then 예 to register: login, record and board.
		{"baseball2006-ktf", "ARAM_GAMEVIL_BASEBALL2006_KTF_PACKAGE", 11013,
			"300 ok 100 down 20 down 20 down 20 down 20 down 20 down 20 ok 60 60 ok 60 100 ok 200",
			"0100 0102 0110", image.Rect(0, 30, 176, 200), "289d23cd5358523b8a18a3b11800e9676d19e4a0648985520ab0d89e2fce5aaf"},
		// The LGT edition asks before connecting; 1 answers 예.
		{"baseball2006-lgt", "ARAM_GAMEVIL_BASEBALL2006_LGT_PACKAGE", 11014,
			"300 ok 260 down 30 down 30 down 30 down 30 down 30 down 30 down 30 ok 60 ok 60 num1 200",
			"0100 0102 0110", image.Rect(0, 30, 176, 190), "1d2fb9df5dd7d01663cc7a493b2ffb2e49aa6fa2692490389aeb93b9f4f04187"},
		// 놈투 registers its best score from 랭킹보기; # shows the leaders.
		{"nom2-lgt", "ARAM_GAMEVIL_NOM2_LGT_PACKAGE", 11004,
			"300 ok 60 down 20 down 20 down 20 ok 60 num1 100 hash 60",
			"0704", image.Rect(0, 30, 240, 200), "8d85e0fb79ed4891820bb1812b1a0a9d1dcb2bd64201cc98a9e81775aacc9b24"},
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
			service := protocol.SocketEndpoint("218.145.70.36", tc.port)
			if service == "" {
				t.Fatal("no Gamevil service")
			}
			var commands []string
			f.SocketExchange = func(host string, port uint16, offset uint64, frame []byte, limit uint64) ([]byte, error) {
				reply, err := exchange(host, port, offset, frame, limit)
				if err != nil {
					t.Errorf("handset exchange: %v", err)
				} else if protocol.SocketEndpoint(host, port) == service && len(frame) >= 4 {
					commands = append(commands, fmt.Sprintf("%04x", binary.LittleEndian.Uint16(frame[2:])))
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
			if got := strings.Join(commands, " "); got != tc.commands {
				t.Fatalf("commands %q, want %q", got, tc.commands)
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
