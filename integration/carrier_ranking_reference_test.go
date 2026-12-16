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
	"net/url"
	"os"
	"slices"
	"testing"

	"github.com/mirusu400/aram-core/application"
	"github.com/mirusu400/aram-frontend/frontend"
	"github.com/mirusu400/aram-networkd/protocol"
)

// carrierRankingScreen drives one ranking menu and names the requests it must
// send before the region shows the virtual handset's standings.
type carrierRankingScreen struct {
	keys     string
	requests []string
	region   image.Rectangle
	hash     string
}

// TestReferenceCarrierRankings plays the ranking menus of games whose original
// servers share the carrier hosts ARAM models: X-MEN's MFORMA datagrams and
// the LGT 무한의룩 HTTP boards.
func TestReferenceCarrierRankings(t *testing.T) {
	tests := []struct {
		name, variable string
		screens        []carrierRankingScreen
	}{
		{"xmen", "ARAM_XMEN_PACKAGE", []carrierRankingScreen{
			// Register the default score from the network menu.
			{"1100 ok 60 down 20 down 20 ok 60 num0 60 ok 60 ok 60 60 60",
				[]string{"S"}, image.Rect(10, 60, 166, 86), "90cbb0e107658761442533efb862d6ee05dfe39465f44946f9df0bb85db26ee5"},
			// 랭킹조회 lists the window around the handset.
			{"back 60 down 20 ok 60 ok 60 60 60",
				[]string{"P-2/2"}, image.Rect(0, 44, 176, 62), "f7e53451d45a8888e15b5b854ed5a5b0039e009da24de855cb56d9e845573a7e"},
			// 상위랭킹 lists the top five.
			{"back 60 down 20 ok 60 ok 60 60 60",
				[]string{"B1/5"}, image.Rect(0, 44, 176, 62), "f7e53451d45a8888e15b5b854ed5a5b0039e009da24de855cb56d9e845573a7e"},
		}},
		{"flea", "ARAM_FLEA_PACKAGE", []carrierRankingScreen{
			// 4.랭킹보기, 1.예 submits the stored best score.
			{"240 ok 30 num4 30 num1 30 30 30 30",
				[]string{"/flea/reg_rank.php"}, image.Rect(20, 55, 156, 170), "7c7bae703940d20e19d694986b52f92f6b0ee84f06d6f5b2d88d929b6456e3a4"},
		}},
		{"flea-plus", "ARAM_FLEA_PLUS_PACKAGE", []carrierRankingScreen{
			// 5.랭킹보기, 1.점수랭킹, 1.예 opens the RANK page.
			{"1200 num0 60 ok 60 num5 40 num1 40 num1 60 60",
				[]string{"/fleaplus/rank_fleaplus.php?kind=s"}, image.Rect(30, 45, 146, 165), "be263ef786043473e71a6e4d2c877bf116ee695b3a9265155778ffc11c1902c1"},
			// The TOP5 page comes from the same reply.
			{"right 30", nil, image.Rect(30, 45, 146, 165), "70a7da0449ce21343e6e8e01d0aefdfc03a05727e5dd5758524f0982ee01afc7"},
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
			var requests []string
			f := h.factory.(application.Factory)
			exchange := f.SocketExchange
			f.SocketExchange = func(host string, port uint16, offset uint64, frame []byte, limit uint64) ([]byte, error) {
				reply, err := exchange(host, port, offset, frame, limit)
				if err != nil {
					t.Errorf("handset exchange: %v", err)
				} else if protocol.SocketEndpoint(host, port) == protocol.MFormaRanking {
					query, _ := url.ParseQuery(string(frame))
					requests = append(requests, query.Get("action"))
				}
				return reply, err
			}
			ranking := f.RankingExchange
			f.RankingExchange = func(method, rawURL string, body []byte) (int32, []byte) {
				status, reply := ranking(method, rawURL, body)
				if u, err := url.Parse(rawURL); err == nil && protocol.IsFleaRankingURL(rawURL) {
					request := u.Path
					if kind := u.Query().Get("kind"); kind != "" {
						request += "?kind=" + kind
					}
					if status != http.StatusOK {
						t.Errorf("%s %s: %d", method, request, status)
					}
					requests = append(requests, request)
				}
				return status, reply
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
				if !slices.Equal(requests, screen.requests) {
					t.Fatalf("requests %q, want %q", requests, screen.requests)
				}
				requests = nil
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
