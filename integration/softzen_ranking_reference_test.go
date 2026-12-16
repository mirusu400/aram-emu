//go:build windows || darwin || linux

package integration

import (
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

// softzenReport frames a score the way each Softzen title reports it.
func softzenReport(view string, score int) string {
	switch view {
	case "Y":
		return fmt.Sprintf("112%12d%12d%12d%12d%12d102", score, 0, 0, 0, 0)
	case "N":
		frame := make([]byte, 63)
		copy(frame, fmt.Sprintf("101%d", score))
		return string(frame)
	}
	frame := make([]byte, 81)
	copy(frame, "103")
	copy(frame[15:], "0103A26D")
	copy(frame[25:], fmt.Sprint(score))
	copy(frame[75:], "KTF103")
	return string(frame)
}

// Softzen titles ask the ranking service for the handset's position and the
// number of ranked players. A rival's better record, and for the view-only
// titles the handset's own earlier report, make it second of two.
func TestReferenceSoftzenRankings(t *testing.T) {
	const host = "ranking.softzen.co.kr"
	tests := []struct {
		name, variable, view string
		port                 uint16
		keys                 string
		region               image.Rectangle
		hash                 string
	}{
		// 랭킹보기, then 1.Yes.
		{"devil-hunter", "ARAM_SOFTZEN_DEVIL_HUNTER_PACKAGE", "100Y", 6500, "300 ok 60 down 20 down 20 ok 60 num1 60 120",
			image.Rect(30, 55, 120, 120), "b39dfffc2bf39e203bdafebb5ff6571ddbca45376a86da400afb84de67a47f72"},
		// The fifth menu entry asks before it contacts the server.
		{"world-soccer-2004", "ARAM_SOFTZEN_WORLD_SOCCER_2004_PACKAGE", "100N", 6500,
			"300 ok 60 down 20 down 20 down 20 down 20 ok 60 num1 60 120",
			image.Rect(40, 60, 136, 95), "6aefdcd34e6142efac183aa0a838ee0776faeb16869af9bee5a2fb9aa8e34d34"},
		// 랭킹등록 reports the current rating and shows the overall position.
		{"world-soccer-2006", "ARAM_SOFTZEN_WORLD_SOCCER_2006_PACKAGE", "103\x00", 5600,
			"300 ok 60 down 20 down 20 down 20 down 20 down 20 down 20 ok 60 ok 60 num1 60 120",
			image.Rect(30, 60, 150, 150), "44f23ec8c094661328024a5df0a43f15f66dc4bbcff0986294ab3fb395b18860"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := os.Getenv(tc.variable)
			if path == "" {
				t.Skip(tc.variable + " is not set")
			}
			isolateHandsets(t)
			reportRivalDatagram(t, host, tc.port, softzenReport(tc.view[3:], 90000))
			if tc.port == 6500 {
				// The view does not report a score; an earlier report does.
				reportDatagram(t, "01012341234", host, tc.port, softzenReport(tc.view[3:], 3000))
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
			var views []string
			f.SocketExchange = func(host string, port uint16, offset uint64, frame []byte, limit uint64) ([]byte, error) {
				reply, err := exchange(host, port, offset, frame, limit)
				if err != nil {
					t.Errorf("handset exchange: %v", err)
				} else if protocol.SocketEndpoint(host, port) != "" && len(frame) > 3 {
					views = append(views, string(frame[:4]))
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
			if want := []string{tc.view}; !slices.Equal(views, want) {
				t.Fatalf("requests %q, want %q", views, want)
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
