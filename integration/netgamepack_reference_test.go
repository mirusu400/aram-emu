//go:build windows || darwin || linux

package integration

import (
	"bytes"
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

// TestReferenceNetgamepackRankings drives each Mobileone title to its network
// screen against the bundled server. A record reported for the handset before
// the game starts gives the board a row to draw.
func TestReferenceNetgamepackRankings(t *testing.T) {
	type screen struct {
		keys     string
		commands string
		region   image.Rectangle
		hash     string
	}
	tests := []struct {
		name, variable, host string
		port                 uint16
		// record is the handset's report before the game starts, as the
		// title's library frames it after a match.
		record  []int
		padding int
		screens []screen
	}{
		{"dodgeball", "ARAM_NETGAMEPACK_DODGEBALL_PACKAGE", "fishing.netgamepack.net", 50000, []int{150}, 0, []screen{
			// 랭킹 보기, then accept the connection prompt. The game reports
			// its saved total before it asks for the board.
			{"200 ok 60 ok 60 down 30 ok 60 num1 60", "UU R4", image.Rect(5, 35, 115, 120), "a9ad5ef1964138cc2ce275212dae2300072db313a112a58c9211b56e38ea793b"},
		}},
		{"baseball", "ARAM_NETGAMEPACK_BASEBALL_PACKAGE", "byg.netgamepack.net", 50000, []int{7, 55, 3, 21}, 0, []screen{
			{"300 ok 60 down 30 down 30 down 30 ok 60 num1 60", "R4", image.Rect(5, 25, 115, 120), "66cdb6280a77a72f0dfb76e87ad73be3858a8e5164010fab0b55e2a43c77f66c"},
		}},
		{"neofight", "ARAM_NETGAMEPACK_NEOFIGHT_PACKAGE", "neof.netgamepack.net", 49999, []int{11, 22}, 0, []screen{
			{"300 ok 60 down 30 down 30 ok 60 num1 60", "R4", image.Rect(25, 55, 155, 165), "6d69a1a89348ee423acb7bea7fec11f21cf205504cbaaa096f92ec6665908009"},
			// The second column page shows the KO count.
			{"right 30", "", image.Rect(25, 55, 155, 165), "698f9720f511c6f576fd892b700318c90899e80a4e45cb46554c46dee951b3b5"},
		}},
		{"noodles", "ARAM_NETGAMEPACK_NOODLES_PACKAGE", "noodles.netgamepack.net", 49998, []int{11, 22}, 0, []screen{
			{"300 ok 150 down 30 down 30 down 30 ok 60 num1 60", "R4", image.Rect(5, 10, 115, 150), "2413ee94b80d818a8cb2acf607b7cf4909dfc26362f059041b0190364700da58"},
			// The second page shows level and money.
			{"right 30", "", image.Rect(5, 10, 115, 150), "e7e0d6fe1a036e19e55fe3120241f0a83e47cff2d06f58130f66e3d19622bfd7"},
		}},
		{"parking", "ARAM_NETGAMEPACK_PARKING_PACKAGE", "parking.netgamepack.net", 50000, []int{123}, 0, []screen{
			// The connection prompt follows the title; the game shows the
			// handset's best score, the number of players and its position.
			{"300 ok 60 num1 60", "UI", image.Rect(5, 30, 115, 95), "ef1ac9c4470996ca4995e4a0ca3abe08738c810df7f23205f8db4cc949ea62c2"},
		}},
		{"matgo", "ARAM_NETGAMEPACK_MATGO_PACKAGE", "fishing.netgamepack.net", 50000, []int{123456789}, 96, []screen{
			{"300 down 30 down 30 ok 60", "R4", image.Rect(0, 30, 120, 125), "030987162210b42ec833519d152b8a2c1f61c06429c21fa342655fd411691e19"},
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
			service := protocol.SocketEndpoint(tc.host, tc.port)
			var commands []string
			f.SocketExchange = func(host string, port uint16, offset uint64, frame []byte, limit uint64) ([]byte, error) {
				reply, err := exchange(host, port, offset, frame, limit)
				if err != nil {
					t.Errorf("handset exchange: %v", err)
				} else if protocol.SocketEndpoint(host, port) == service && len(frame) >= 8 {
					commands = append(commands, string(frame[4:6]))
				}
				return reply, err
			}
			h.factory = f
			ctx := context.Background()
			if _, err := h.Open(ctx, frontend.OpenRequest{Path: path}); err != nil {
				t.Fatal(err)
			}
			record := bytes.Repeat([]byte{'0'}, 60)
			for i, value := range tc.record {
				copy(record[i*12:], fmt.Sprintf("%012d", value))
			}
			report := append([]byte{'M', 'A', 0, 1, 'U', 'U', 0, 0}, record...)
			binary.LittleEndian.PutUint16(report[6:], uint16(len(record)))
			report = append(report, make([]byte, tc.padding)...)
			if reply, err := exchange(tc.host, tc.port, 0, report, 1024); err != nil || len(reply) != 48+8+4 {
				t.Fatalf("report record: %x %v", reply, err)
			}
			if err := h.Execute(ctx, frontend.CommandStart); err != nil {
				t.Fatal(err)
			}
			for _, screen := range tc.screens {
				playHandsetKeys(t, h, screen.keys)
				if got := strings.Join(commands, " "); got != screen.commands {
					t.Fatalf("commands %q, want %q", got, screen.commands)
				}
				commands = nil
				frame := h.VideoFrame().Image
				if frame == nil || !screen.region.In(frame.Bounds()) {
					t.Fatalf("missing screen region %v", screen.region)
				}
				pixels := image.NewRGBA(image.Rect(0, 0, screen.region.Dx(), screen.region.Dy()))
				draw.Draw(pixels, pixels.Bounds(), frame, screen.region.Min, draw.Src)
				if got := fmt.Sprintf("%x", sha256.Sum256(pixels.Pix)); got != screen.hash {
					t.Fatalf("screen %v digest %s, want %s", screen.region, got, screen.hash)
				}
			}
		})
	}
}
