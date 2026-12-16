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

// hanmobileReport frames a record the way the hanmobile library reports it.
func hanmobileReport(first, second int) string {
	data := fmt.Sprintf("%012d%012d%036d", first, second, 0)
	frame := binary.LittleEndian.AppendUint32(nil, uint32(len(data)))
	frame = append(frame, "K100"...)
	frame = binary.LittleEndian.AppendUint32(frame, 5)
	return string(append(frame, data...))
}

// Hanmobile titles report the handset's record and show the board the server
// returns. A rival's better record places the handset second.
func TestReferenceHanmobileRankings(t *testing.T) {
	const host = "ranking.hanmobile.com"
	const port = 9007
	tests := []struct {
		name, variable string
		rival          string
		keys           string
		requests       []string
		region         image.Rectangle
		hash           string
	}{
		// 랭킹보기, then 1.랭킹등록 reports the saved score.
		{"daedo", "ARAM_HANMOBILE_DAEDO_PACKAGE", hanmobileReport(90000, 0),
			"300 ok 60 ok 60 down 20 down 20 ok 60 ok 60", []string{"5 000000001394 000000000000"},
			image.Rect(35, 100, 140, 182), "c85fd9df35eb7aba5ffc6aa79f82818eaf3d65087a7de6bc830e61493c170097"},
		// 명예의전당 registers the hero's level and experience, then shows the board.
		{"jojaryong", "ARAM_HANMOBILE_JOJARYONG_PACKAGE", hanmobileReport(50, 12345),
			"300 ok 60 right 20 right 20 right 20 ok 60 num1 120 num2 60 num2 120",
			[]string{"5 000000000001 000000000000", "6"},
			image.Rect(5, 40, 170, 118), "4714930361904a641930a5a984ed173347a9702216cdc756eefd2c5be4c67096"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := os.Getenv(tc.variable)
			if path == "" {
				t.Skip(tc.variable + " is not set")
			}
			isolateHandsets(t)
			reportRivalDatagram(t, host, port, tc.rival)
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
				} else if protocol.SocketEndpoint(host, port) == protocol.HanmobileRanking && len(frame) >= 12 && string(frame[4:8]) == "K100" {
					request := fmt.Sprint(binary.LittleEndian.Uint32(frame[8:]))
					if len(frame) >= 36 {
						request += fmt.Sprintf(" %s %s", frame[12:24], frame[24:36])
					}
					requests = append(requests, request)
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
			if !slices.Equal(requests, tc.requests) {
				t.Fatalf("requests %q, want %q", requests, tc.requests)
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
