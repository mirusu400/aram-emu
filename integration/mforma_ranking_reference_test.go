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
	"strings"
	"testing"

	"github.com/mirusu400/aram-core/application"
	"github.com/mirusu400/aram-frontend/frontend"
	"github.com/mirusu400/aram-networkd/protocol"
)

// mformaArcadeRecord builds the fixed score record of MFORMA's older KTF BREW
// titles: "F", an 11-digit MIN, the class ID, %12d fields and a digit filler.
func mformaArcadeRecord(id string, fields ...int) []byte {
	record := "F00000000000" + id
	for _, field := range fields {
		record += fmt.Sprintf("%12d", field)
	}
	return []byte(record + strings.Repeat("0", 80-len(record)))
}

// TestReferenceMFormaArcadeRankings registers each title's score from its
// ranking menu. Another handset holds a higher score first, so the rank the
// game shows comes from the shared virtual board.
func TestReferenceMFormaArcadeRankings(t *testing.T) {
	tests := []struct {
		name, variable, id string
		fields             int
		keys               string
		score              string // the submitted score field
		region             image.Rectangle
		hash               string
	}{
		// 하이스코어, then # registers the top local score: "당신은 2위 입니다."
		{"topgun2", "ARAM_TOPGUN2_PACKAGE", "0102d961", 4,
			"600 ok 60 down 30 down 30 down 30 down 30 ok 60 hash 60 ok 60 300", "        2500",
			image.Rect(20, 66, 156, 112), "4d74c5655290f1f7b11c3fb8a029c67db794259a21affb21ef7bf79dbcdab714"},
		// RANK, (0)랭킹 등록, 1.예.
		{"fantastic4", "ARAM_FANTASTIC4_PACKAGE", "0102f7f0", 4,
			"600 ok 60 down 20 down 20 down 20 down 20 ok 60 num0 60 num1 60 300", "           0",
			image.Rect(20, 55, 156, 135), "7e3e6c4492382154de66102b264d9754187eed9a7b07a96ee30e8d80c4118d0a"},
		// Ranking, NETWORK, OK.
		{"mobile-racing-2004", "ARAM_MOBILE_RACING_2004_PACKAGE", "0101f22f", 4,
			"600 ok 60 down 20 down 20 down 20 down 20 ok 60 down 20 ok 60 down 20 ok 60 400", "           0",
			image.Rect(30, 68, 146, 130), "b2324513e74b77614b7b21eb2f91446c3b5257e26e322fbf9629aa9256dd3169"},
		// RANKING, NETWORK, 1.예.
		{"ex-skateboard2", "ARAM_EX_SKATEBOARD2_PACKAGE", "0102cac6", 4,
			"300 ok 60 down 20 down 20 ok 60 ok 60 num1 60 300", "           0",
			image.Rect(30, 100, 130, 135), "bbf72c7622fa3bd7c0e2cfec612e3f713fccf219db161ee903309f921586ba83"},
		// RANKING, the ACADE board, 등록하기, OK: "전체순위 2".
		{"combo-block", "ARAM_COMBO_BLOCK_PACKAGE", "0102ee5b", 4,
			"500 ok 60 down 20 down 20 down 20 down 20 ok 60 ok 60 ok 60 ok 60 300", "           0",
			image.Rect(10, 116, 166, 136), "4a33b5b679fa4350d3920ce1c5459ff92189e5c7f425bf64946e8d986776fa30"},
		// 4.랭킹 보기, 1.랭킹 보기, * connects.
		{"coocooball", "ARAM_COOCOOBALL_PACKAGE", "0101ed91", 3,
			"300 ok 60 down 20 down 20 down 20 ok 60 ok 60 star 60 100", "           0",
			image.Rect(30, 82, 146, 140), "38b9f4246659d6ab4ed3fdced4e1df54d21efe11a7a55e0668610fc21f20a393"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := os.Getenv(tc.variable)
			if path == "" {
				t.Skip(tc.variable + " is not set")
			}
			isolateHandsets(t)
			catalog := httptest.NewServer(http.NotFoundHandler())
			t.Cleanup(catalog.Close)
			h := NewNativeHandset()
			t.Cleanup(func() { h.Close(); h.CloseNetwork() })
			h.cheatStore.baseURL = catalog.URL
			if err := h.ConfigureStateRoot(t.TempDir()); err != nil {
				t.Fatal(err)
			}
			peer := NewNativeHandset()
			t.Cleanup(func() { peer.CloseNetwork() })
			seed := mformaArcadeRecord(tc.id, append([]int{9000}, make([]int, tc.fields-1)...)...)
			if reply, err := peer.factory.(application.Factory).SocketExchange("210.222.18.8", 2180, 0, seed, 1<<16); err != nil || string(reply[48:]) != "1" {
				t.Fatalf("seed peer score: %q, %v", reply, err)
			}
			var replies []string
			f := h.factory.(application.Factory)
			exchange := f.SocketExchange
			f.SocketExchange = func(host string, port uint16, offset uint64, frame []byte, limit uint64) ([]byte, error) {
				reply, err := exchange(host, port, offset, frame, limit)
				if protocol.SocketEndpoint(host, port) != protocol.MFormaArcadeRanking || err != nil ||
					len(frame) != 80 || string(frame[12:20]) != tc.id || string(frame[20:32]) != tc.score {
					t.Errorf("handset exchange %s:%d %q: %v", host, port, frame, err)
				} else {
					replies = append(replies, string(reply[48:]))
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
			if len(replies) != 1 || replies[0] != "2" {
				t.Fatalf("ranks %q, want one rank 2", replies)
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

// mformaWIPIRequest builds an LGT WIPI ranking request: the form with its
// parameter XORed with the key and hex-encoded, the key sum in two digits,
// then a NUL and the title's filler up to its buffer size.
func mformaWIPIRequest(form, plain, key string, size int, fill byte) []byte {
	var param strings.Builder
	sum := 0
	for i := range len(plain) {
		k := key[(i+1)%len(key)]
		fmt.Fprintf(&param, "%02X", plain[i]^k)
		sum += int(k)
	}
	fmt.Fprintf(&param, "%02X", sum%256)
	request := []byte(strings.Replace(form, "param=P", "param="+param.String(), 1) + "\x00")
	return append(request, bytes.Repeat([]byte{fill}, size-len(request))...)
}

// TestReferenceMFormaWIPIRankings opens each LGT title's ranking screen. It
// submits the handset's record of a save without a clear, and another
// handset's faster clear ranks above it on the shared virtual board.
func TestReferenceMFormaWIPIRankings(t *testing.T) {
	tests := []struct {
		name, variable, game string
		size                 int
		seed                 []byte
		own                  string // the own-row section with rank 2
		keys                 string
		region               image.Rectangle
		hash                 string
	}{
		// 고객정보 활용동의 예; the SMS consent server is not modeled, so its
		// failure is dismissed. 랭킹보기, 예: "1위 1235 100% 01:02:03" above
		// "2위 1234 0% 미해결", and the own row "2위".
		{"black-room2", "ARAM_BLACK_ROOM2_PACKAGE", "br2", 512,
			mformaWIPIRequest("gameid=br2&action=S|R|B1/3&param=P&alias=pt", "/lgt/wipi/3723|100|1", "1234", 512, '0'),
			":1:5:2\n", "100 ok 300 ok 300 ok 100 left 30 ok 400 ok 100 down 30 down 30 down 30 ok 100 left 30 ok 200",
			image.Rect(30, 125, 210, 275), "625968261007fca1ea30e9e8332d03b0578f36d0c5e6085873263006755b009a"},
		// 고객정보 활용동의 예, then the SMS consent times out. RANKING, 예,
		// and OK registers the escape time: "내순위 No.2 1234 미탈출" and
		// "No.1 1235 01:02:03" above "No.2 1234 미탈출".
		{"white-island", "ARAM_WHITE_ISLAND_PACKAGE", "WI", 1024,
			mformaWIPIRequest("gameid=WI&alias=pt&action=S|P0/0|B1/7&param=P", "7/lgt/wipi/3723/ARAM/S1", "1111", 1024, 0),
			":1:3:2\n", "100 ok 300 ok 300 ok 300 left 30 ok 2800 ok 200 ok 300 ok 300 right 60 right 60 right 60 ok 200 left 30 ok 100 ok 1200",
			image.Rect(20, 75, 230, 200), "902801ecc5dea3019f381dce03f38bc76ef436f0231b6a3dd18feaf661cead05"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := os.Getenv(tc.variable)
			if path == "" {
				t.Skip(tc.variable + " is not set")
			}
			isolateHandsets(t)
			catalog := httptest.NewServer(http.NotFoundHandler())
			t.Cleanup(catalog.Close)
			h := NewNativeHandset()
			t.Cleanup(func() { h.Close(); h.CloseNetwork() })
			h.cheatStore.baseURL = catalog.URL
			if err := h.ConfigureStateRoot(t.TempDir()); err != nil {
				t.Fatal(err)
			}
			peer := NewNativeHandset()
			t.Cleanup(func() { peer.CloseNetwork() })
			if reply, err := peer.factory.(application.Factory).SocketExchange("210.222.18.8", 22025, 0, tc.seed, 1<<16); err != nil ||
				!strings.Contains(string(reply), strings.Replace(tc.own, ":2\n", ":1\n", 1)) {
				t.Fatalf("seed peer record: %q, %v", reply, err)
			}
			var replies []string
			f := h.factory.(application.Factory)
			exchange := f.SocketExchange
			f.SocketExchange = func(host string, port uint16, offset uint64, frame []byte, limit uint64) ([]byte, error) {
				reply, err := exchange(host, port, offset, frame, limit)
				if protocol.SocketEndpoint(host, port) != protocol.MFormaWIPIRanking || err != nil || offset != 0 ||
					len(frame) != tc.size || !bytes.HasPrefix(frame, []byte("gameid="+tc.game+"&")) {
					t.Errorf("handset exchange %s:%d %q: %v", host, port, frame, err)
				} else {
					replies = append(replies, string(reply))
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
			if len(replies) != 1 || !strings.Contains(replies[0], tc.own) {
				t.Fatalf("replies %q, want one with own row %q", replies, tc.own)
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
