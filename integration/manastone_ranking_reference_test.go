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

// manastoneRecord frames a ranking request as the Manastone library does: a
// 20-byte header, the title code and a record whose word at offset 20 is the
// score.
func manastoneRecord(code uint16, score uint32) string {
	frame := binary.LittleEndian.AppendUint32(nil, 0x21921001)
	frame = append(frame, "00000010101\x00"...)
	frame = binary.LittleEndian.AppendUint32(frame, 160)
	payload := make([]byte, 160)
	binary.LittleEndian.PutUint16(payload, code)
	binary.LittleEndian.PutUint32(payload[24:], score)
	return string(append(frame, payload...))
}

// Manastone titles send the handset's best score and draw the top-ten table
// that comes back. A rival's record takes the first row.
func TestReferenceManastoneRankings(t *testing.T) {
	const gateway, port = "211.174.179.26", 7428
	tests := []struct {
		name, variable string
		code           byte
		keys           string
		region         image.Rectangle
		hash           string
	}{
		// The title menu opens 랭킹보기 and accepts the packet notice.
		{"cyber-formula", "ARAM_MANASTONE_CYBER_FORMULA_PACKAGE", 0x33, "300 ok 60 ok 60 ok 60 120",
			image.Rect(0, 25, 176, 120), "3f99353f6dc4814a880964e62478962fc853fbbc69b6463955b6f742b5ca5b92"},
		{"gogo-tank", "ARAM_MANASTONE_GOGO_TANK_PACKAGE", 0x31, "300 ok 60 ok 60 ok 60 ok 60 120",
			image.Rect(0, 45, 120, 152), "62746bb05078e07a3d36ba75783580c896e353587d69c2761432e8c3bcd63720"},
		// Decline the start-up server prompt, then choose 4랭킹보기.
		{"ttang-2004", "ARAM_MANASTONE_TTANG_PACKAGE", 0x37,
			"300 ok 60 ok 60 soft-left 60 down 20 down 20 down 20 ok 60 ok 60 120",
			image.Rect(0, 35, 120, 128), "29339762fb1505eb99a972ecbb39225c00dce7b3c73e678b2eca6977290507bc"},
		// Skip the opening, choose 4랭킹보기 and accept the call charge.
		{"tales-of-babel", "ARAM_MANASTONE_TALES_OF_BABEL_PACKAGE", 0x5a,
			"300 hash 30 hash 30 hash 30 hash 30 hash 30 hash 30 hash 60 down 20 down 20 down 20 ok 60 num1 120",
			image.Rect(27, 55, 145, 145), "c9ca3836059e073d338c5f92aec29772225a76785e6c7eb343927a17c704ded5"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := os.Getenv(tc.variable)
			if path == "" {
				t.Skip(tc.variable + " is not set")
			}
			isolateHandsets(t)
			reportRivalDatagram(t, gateway, port, manastoneRecord(uint16(tc.code), 90000))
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
			var codes []byte
			f.SocketExchange = func(host string, port uint16, offset uint64, frame []byte, limit uint64) ([]byte, error) {
				reply, err := exchange(host, port, offset, frame, limit)
				if err != nil {
					t.Errorf("handset exchange: %v", err)
				} else if protocol.SocketEndpoint(host, port) == protocol.ManastoneRanking && len(frame) > 20 {
					codes = append(codes, frame[20])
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
			if !bytes.Equal(codes, []byte{tc.code}) {
				t.Fatalf("title codes %x, want %x", codes, tc.code)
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
