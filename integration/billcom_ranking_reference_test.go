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
	"github.com/mirusu400/aram-networkd/client"
	"github.com/mirusu400/aram-networkd/protocol"
)

// billcomRankingFrame is a type-0 request of Billcom's KTF ranking library:
// the game name, three record words and the first rank of the page.
func billcomRankingFrame(game string, values ...uint32) []byte {
	frame := make([]byte, 128)
	copy(frame[2:12], game)
	for i, v := range values {
		binary.BigEndian.PutUint32(frame[13+4*i:], v)
	}
	return frame
}

// nolRankingFrame is Master of Sword 3's ranking request for a hero record.
func nolRankingFrame(words ...uint32) []byte {
	frame := append([]byte("00000000000"), 0xc9, 0, 0)
	for _, v := range append(words, make([]uint32, 21-len(words))...) {
		frame = binary.BigEndian.AppendUint32(frame, v)
	}
	return frame
}

// The ranking titles that carry Billcom's network library reach three KTF
// datagram servers: Ensony's titles 218.50.3.88, Edubox's titles
// 210.220.162.42 and NOL Entertainment's Master of Sword 3 211.55.29.156.
// A second handset registers a record first, so each board shows a row that
// only the server can supply beside the tested handset's own row.
func TestReferenceBillcomRankings(t *testing.T) {
	const rivalNumber = "01055556666"
	type screen struct {
		keys     string
		requests []string // length and first bytes of each request
		region   image.Rectangle
		hash     string
	}
	tests := []struct {
		name, variable, host string
		port                 uint16
		rival                []byte
		screens              []screen
	}{
		{"DragonSlayer2", "ARAM_DRAGON_SLAYER2_PACKAGE", "218.50.3.88", 2500,
			billcomRankingFrame("ktf_ds2", 40, 99999, 0, 1), []screen{
				// Dismiss the title and choose RANKING, then accept the charge.
				{"500 ok 150 down 40 down 40 down 40 ok 40 ok 60", []string{"128:00006b74"},
					image.Rect(30, 50, 150, 162), "ba1a5ebfa841a828fefda94aa04e9476b340ace48bf755e234693d516633926c"},
			}},
		{"PetShopTycoon", "ARAM_PETSHOP_TYCOON_PACKAGE", "218.50.3.88", 2500,
			billcomRankingFrame("petshop", 9000, 0, 0, 1), []screen{
				{"600 ok 100 down 20 down 20 down 20 down 20 ok 60", []string{"128:00007065"},
					image.Rect(30, 40, 150, 182), "5658b5e1b4304e9cf60dfddef8f4abc039a5e43f3566b3f64a3543271bb3e882"},
			}},
		{"Hwarang", "ARAM_HWARANG_PACKAGE", "218.50.3.88", 2500,
			billcomRankingFrame("hwarang", 30, 5, 0, 1), []screen{
				// The packaged saves register level 27.
				{"600 ok 100 down 30 down 30 ok 60", []string{"128:00006877"},
					image.Rect(40, 60, 150, 145), "6e88075c4fe82288b9150f8aa97273d8423dbb0d4b7d09a9b141d99f922c5d29"},
			}},
		{"SnowBros2", "ARAM_SNOW_BROS2_PACKAGE", "210.220.162.42", 8787,
			[]byte("MRL1\x28\x23\x00\x00"), []screen{
				// 랭킹보기, then 1: score board.
				{"600 ok 100 down 30 down 30 down 30 ok 100 num1 100", []string{"4:52524c31"},
					image.Rect(20, 60, 156, 170), "c2141054a39a103202f582a1ed7a4230f443d8c2af4a4f0e4e3d7f9e214f2871"},
			}},
		{"Bingo", "ARAM_BINGO_PACKAGE", "210.220.162.42", 8787,
			[]byte("MRL1\xe1\x10\x00\x00"), []screen{
				{"600 ok 100 down 30 down 30 down 30 ok 100 num1 100", []string{"4:52524c31"},
					image.Rect(0, 30, 120, 150), "f44ca0399e342bd40b2577e7b83b5c8fde577cc0b3d7e991650cf36474926be8"},
			}},
		{"StressPangpang", "ARAM_STRESS_PANGPANG_PACKAGE", "210.220.162.42", 8787,
			[]byte("MRL1\xb8\x0b\x00\x00"), []screen{
				// 랭킹보기, then register the packaged record of 2520.
				{"300 150 150 down 30 down 30 down 30 ok 100 ok 100", []string{"8:4d524c31"},
					image.Rect(30, 90, 146, 200), "dda259d4a2bdc9f314bac4b8320c6b0a7c8946cee276d50c47ebf798c097d1c3"},
			}},
		{"MasterOfSword3", "ARAM_MASTER_OF_SWORD3_PACKAGE", "211.55.29.156", 1222,
			nolRankingFrame(60, 500, 90, 170, 160, 0, 0, 400000, 49, 90, 53, 70, 57, 120), []screen{
				// 네트워크, accept the charge, then 랭킹보기: the hero board.
				{"200 ok 100 pound 150 pound 150 ok 100 down 30 down 30 down 30 down 30 ok 100 num1 100 ok 60",
					[]string{"98:30303030"}, image.Rect(20, 40, 156, 180), "75b3ceb49b199cb2b382537a089ef3275b8c1d0b193c5f1c99fec9b3fb5236df"},
				// The orb board of the same reply.
				{"right 30", nil, image.Rect(20, 40, 156, 180), "82c34eaf8792069586075f3628945046626c5d21c8424a3d1ef6292f9ceb778e"},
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
			if h.local == nil {
				t.Fatal("local virtual network did not open")
			}
			h.cheatStore.baseURL = catalog.URL
			if err := h.ConfigureStateRoot(t.TempDir()); err != nil {
				t.Fatal(err)
			}
			service := protocol.SocketEndpoint(tc.host, tc.port)
			rival, err := client.NewEmbeddedSession(h.local.Handler, rivalNumber)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := rival.Socket(tc.host, tc.port, 0, tc.rival, 512); err != nil {
				t.Fatalf("rival record: %v", err)
			}
			f := h.factory.(application.Factory)
			exchange := f.SocketExchange
			var requests []string
			f.SocketExchange = func(host string, port uint16, offset uint64, frame []byte, limit uint64) ([]byte, error) {
				reply, err := exchange(host, port, offset, frame, limit)
				if err != nil {
					t.Errorf("handset exchange: %v", err)
				} else if protocol.SocketEndpoint(host, port) == service {
					requests = append(requests, fmt.Sprintf("%d:%x", len(frame), frame[:min(len(frame), 4)]))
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
