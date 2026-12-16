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
	"testing"

	"github.com/mirusu400/aram-core/application"
	"github.com/mirusu400/aram-frontend/frontend"
	"github.com/mirusu400/aram-networkd/protocol"
)

// MJoynet titles sign in to the shared ranking library (command 1) and then
// send their ranking command (0x30). Seeds are earlier reports from the same
// handset, sent through the same virtual network before the title starts.
func TestReferenceMjoynetRankings(t *testing.T) {
	report := func(words ...uint32) []byte {
		var b []byte
		for _, w := range append(words, 0x7c1f03e0) {
			b = binary.LittleEndian.AppendUint32(b, w)
		}
		return b
	}
	type seed struct {
		host  string
		frame []byte
	}
	tests := []struct {
		service, variable, host string
		port                    uint16
		seeds                   []seed
		keys                    string
		region                  image.Rectangle
		hash                    string
	}{
		// Main menu 2 (랭킹보기), confirm with 1. The saved best score is
		// reported and comes back as the first row.
		{protocol.MjoynetFantaroad, "ARAM_FANTAROAD_STORY_PACKAGE", "rank.mjoynet.com", 15132, nil,
			"400 down ok 30 num1 30 30 30", image.Rect(0, 0, 176, 80), "aa0e18186671aee1137026ba0933f3531c26c9206963ce082d923e4a12b34fbe"}, // Row 1: 1234, 213670.
		// Main menu 2 (랭킹보기), confirm with 1. The menu reports no score,
		// so the seeded record fills the TOP and MY RANK lists.
		{protocol.MjoynetJjayoTycoon2, "ARAM_JJAYO_TYCOON2_PACKAGE", "rank.mjoynet.com", 15130,
			[]seed{{"rank.mjoynet.com", report(0x30, 0, 0, 4321)}},
			"300 num2 30 30 num1 30 30 30", image.Rect(33, 45, 143, 157), "3aeb59a2ccc3990c168e41a246e379cc9e34dfdb4e65a79ff194701aaff113cc"}, // Rank 1, 4321 in both lists.
		// The 작화 edition ships the same library and draws the same panel
		// nine pixels lower.
		{protocol.MjoynetJjayoTycoon2, "ARAM_JJAYO_TYCOON2_JAKHWA_PACKAGE", "rank.mjoynet.com", 15130,
			[]seed{{"rank.mjoynet.com", report(0x30, 0, 0, 4321)}},
			"300 num2 30 30 num1 30 30 30", image.Rect(33, 54, 143, 166), "3aeb59a2ccc3990c168e41a246e379cc9e34dfdb4e65a79ff194701aaff113cc"},
		// Main menu 4 (랭킹 보기) shows the story and infinite ranks.
		{protocol.MjoynetMatgoTycoon, "ARAM_MATGO_TYCOON_PACKAGE", "218.50.4.226", 15108,
			[]seed{{"218.50.4.226", report(0x30, 0, 3, 1000, 0, 0)}, {"218.50.4.226", report(0x30, 1, 0, 98765, 0, 0)}},
			"500 ok 60 ok 60 num4 30 30 num1 30 30 30", image.Rect(10, 11, 110, 96), "d8e716ed596b9d3e2eca526a7b3cf44f2d33ce262118e7e0280094c7087063b3"}, // 1위 in both modes.
		// Main menu 4 (랭킹보기) shows the saved scores; 1 registers them and
		// opens the story board.
		{protocol.MjoynetEvangelion, "ARAM_EVANGELION_PACKAGE", "218.50.4.226", 15122, nil,
			"500 ok 120 down 30 down 30 down 30 ok 60 30 ok 30 30 num1 30 30 30", image.Rect(0, 0, 176, 50), "a09691e1fad80e52251cfac56ef3553676579cc7a6599cad292f991ecf6d5f8c"}, // STORY MODE RANK row 1: 1234, 317240.
	}
	for _, tc := range tests {
		t.Run(tc.variable, func(t *testing.T) {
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
			for _, s := range tc.seeds {
				if _, err := exchange(s.host, tc.port, 0, s.frame, 512); err != nil {
					t.Fatalf("seed: %v", err)
				}
			}
			var commands []byte
			f.SocketExchange = func(host string, port uint16, offset uint64, frame []byte, limit uint64) ([]byte, error) {
				reply, err := exchange(host, port, offset, frame, limit)
				if err != nil {
					t.Errorf("handset exchange: %v", err)
				} else if host == tc.host && port == tc.port && protocol.SocketEndpoint(host, port) == tc.service && len(frame) != 0 {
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
			playHandsetKeys(t, h, tc.keys)
			if want := []byte{1, 0x30}; !bytes.Equal(commands, want) {
				t.Fatalf("commands %x, want %x", commands, want)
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
