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
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"testing"

	"github.com/mirusu400/aram-core/application"
	"github.com/mirusu400/aram-frontend/frontend"
	"github.com/mirusu400/aram-networkd/protocol"
)

// Com2uS KTF BREW titles share one ranking library on 211.233.42.220:16003.
// Each title signs in ('f') or asks for its price ('a'), reports a record
// ('h', 'i') and asks for the leading rows ('l'), or reports a record that
// also asks for rows ('v'). The handset acknowledges every reply with four
// 0x0f bytes. The seed is an earlier, better record of the same handset, so
// the list shows it instead of the menu's empty report.
func TestReferenceCom2usRankings(t *testing.T) {
	const host, port = "211.233.42.220", 16003
	record := func(game string, words ...uint32) []byte {
		body := []byte{'v'}
		body = binary.BigEndian.AppendUint16(body, uint16(len(game)))
		body = append(body, game...)
		body = binary.BigEndian.AppendUint16(body, 0) // The handset's own number.
		body = binary.BigEndian.AppendUint16(body, uint16(len(words)))
		body = binary.BigEndian.AppendUint16(body, 0) // No rows.
		for _, w := range words {
			body = binary.BigEndian.AppendUint32(body, w)
		}
		return append(binary.BigEndian.AppendUint32(nil, uint32(len(body))), body...)
	}
	tests := []struct {
		variable string
		seed     []byte
		keys     string
		ops      string // Request letters; '.' is an acknowledgement.
		region   image.Rectangle
		hash     string
	}{
		// Main menu 랭킹 (OK, OK, left): sign in, report the saved score
		// and character, then list.
		{"ARAM_COM2US_JUMP_ROPE_PACKAGE", record("jumpc", 4321, 1),
			"400 ok 60 ok 60 left 120", "f.i.l.", image.Rect(0, 0, 176, 40), "2ab496b465542a743e182f53ac4722c5f1ffb6b00236eb5b64f66f94c7905494"}, // Row 1: character, 0101234, 4321.
		// 랭킹 등록 in the main menu, confirmed with 1: price query, the
		// saved score, stage and area, then list.
		{"ARAM_COM2US_RAIDEN_PACKAGE", record("raiden_ad", 98765, 3, 2),
			"400 ok 300 down 60 down 60 ok 60 ok 120 num1 120", "a.h.l.", image.Rect(20, 80, 160, 120), "22d47dace1d3c3b95de4630166f6669e5bb263c113fae961184a1d9480731fb9"}, // 등수 점수 진행: 1 98765 3-2.
		// 점수보기, 랭킹등록, confirmed with 1.
		{"ARAM_COM2US_BOWLING2_PACKAGE", record("bowling2", 187, 0),
			"400 ok 60 down 20 down 20 ok 60 down 20 down 20 ok 60 num1 60", "f.v.", image.Rect(30, 30, 150, 70), "597aab62491b710ec70f13a20b1cbdfe45bf86a45acb32e0074780ea4426c04c"}, // 순위 점수: 1 187.
		// Play the first day, leave it (#, 0) and accept the ranking with 1.
		{"ARAM_COM2US_BUNGEOPPANG2_PACKAGE", record("tako2", 5, 32000, 12),
			"400 ok 60 ok 60 ok 60 ok 60 2400 hash 120 num0 120 num1 120", "f.v.", image.Rect(0, 50, 176, 90), "77d25de222d7d7fe24d3ee6fc75a44ffd4c5c5921253c45a7317b6b7245ff7b3"}, // 순위 번호 레벨: 1 010123. 5.
		// 랭킹 보기, confirm with 1, connect with *.
		{"ARAM_COM2US_BUNGEOPPANG2_PLUS_PACKAGE", record("tako2p", 7, 3, 25, 250),
			"400 ok 60 down 20 down 20 down 20 ok 60 num1 120 star 60", "f.v.", image.Rect(30, 40, 150, 70), "1c9252bb90af39ebdfc73260ea6055783752a3c8d636bd8af58f7a311dab83d8"}, // RANK, LV: 1 0101234.. 7.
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
			if _, err := exchange(host, port, 0, tc.seed, 512); err != nil {
				t.Fatalf("seed: %v", err)
			}
			var ops []byte
			f.SocketExchange = func(host string, port uint16, offset uint64, frame []byte, limit uint64) ([]byte, error) {
				reply, err := exchange(host, port, offset, frame, limit)
				if err != nil {
					t.Errorf("handset exchange: %v", err)
				} else if protocol.SocketEndpoint(host, port) == protocol.Com2usRanking {
					if bytes.Equal(frame, []byte{0x0f, 0x0f, 0x0f, 0x0f}) {
						ops = append(ops, '.')
					} else if len(frame) > 4 {
						ops = append(ops, frame[4])
					}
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
			if string(ops) != tc.ops {
				t.Fatalf("operations %q, want %q", ops, tc.ops)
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

// Com2uS KTF BREW titles on the game server at port 17000 log in (0xc8),
// report their record (0xcb) and ask for rows from a rank (0xd4) and around
// the handset (0xd5). 비시바시챔프 then reports the mini-game scores of two
// version boards (0xee); 페노아전기2 registers its character name (0xdb)
// and sends its equipment with the record (0xce). Two other handsets report
// first, so the handset's record ranks among theirs.
func TestReferenceCom2usSessionRankings(t *testing.T) {
	const port = 17000
	message := func(op byte, fields ...[]byte) []byte {
		body := []byte{op}
		for _, f := range fields {
			body = append(body, f...)
		}
		return append(binary.BigEndian.AppendUint16(nil, uint16(len(body)+2)), body...)
	}
	login := func(game uint32, version uint16) []byte {
		return message(0xc8, binary.BigEndian.AppendUint32(nil, game), binary.BigEndian.AppendUint16(nil, version), []byte{0, 0})
	}
	record := func(kind byte, words ...uint32) []byte {
		body := []byte{kind}
		for i := range 5 {
			var w uint32
			if i < len(words) {
				w = words[i]
			}
			body = binary.BigEndian.AppendUint32(body, w)
		}
		return message(0xcb, body)
	}
	// A character's name, and its five items as three three-digit numbers
	// each, the item first; 999 is an empty slot.
	name := func(name string) []byte {
		return message(0xdb, []byte{byte(len(name))}, []byte(name))
	}
	equip := func(gear string) []byte {
		return message(0xce, binary.BigEndian.AppendUint16(nil, uint16(len(gear))), []byte(gear), []byte{byte(len(gear))}, []byte(gear))
	}
	tests := []struct {
		variable string
		host     string
		peers    map[string][][]byte
		keys     string
		ops      []byte
		region   image.Rectangle
		hash     string
	}{
		// 랭킹보기, then # (랭킹등록) and 1: the Total tab shows the leader
		// and the rows around the handset.
		{"ARAM_COM2US_BISHI_PACKAGE", "211.233.42.196", map[string][][]byte{
			"01011112222": {login(10024, 1), record(1, 200000)},
			"01033334444": {login(10024, 1), record(1, 100000)},
		}, "300 ok 60 ok 60 down 20 down 20 down 20 ok 60 hash 60 num1 300",
			[]byte{0xc8, 0xcb, 0xd5, 0xd4, 0xee, 0xee}, image.Rect(25, 75, 150, 175), "9fbbf2301fc62198e3f29b630b3ba093cd563defdfb3382f8cd95d34cbc28918"}, // 1등 200.00; 1등 200.00, 나 2등 164.67, 3등 100.00.
		// 랭킹보기, 펑키 점수, OK (랭킹등록) and 1: 전체순위(상위).
		{"ARAM_COM2US_TETRIS2005_PACKAGE", "211.233.42.196", map[string][][]byte{
			"01011112222": {login(10050, 100), record(1, 5000, 52)},
			"01033334444": {login(10050, 100), record(1, 1000, 20)},
		}, "900 ok 120 down 30 down 30 down 30 down 30 down 30 ok 90 ok 90 ok 90 num1 300",
			[]byte{0xc8, 0xcb, 0xd4, 0xd5}, image.Rect(10, 0, 166, 160), "ecf4820a46f16491e18d31204b24a637126462a80c9d7f571af16dd786776d4a"}, // 1위 5000점, 2위 3221점, 3위 1000점.
		// 랭킹보기 and 1 (등록) for the name 컴투스, then 노말 TOP.
		{"ARAM_COM2US_FEANOR2_PACKAGE", "feanorrank.com2us.com", map[string][][]byte{
			"01011112222": {login(10020, 122), name("Arin"), record(1, 7, 20, 4), equip("001000000002000000003000000999000000999000000")},
			"01033334444": {login(10020, 122), name("Bolt"), record(1, 5, 9, 2), equip("004000000999000000005000000999000000999000000")},
		}, "300 ok 60 down 20 down 20 down 20 down 20 ok 60 num1 60 num1 60 300 ok 60",
			[]byte{0xc8, 0xdb, 0xcb, 0xce, 0xc8, 0xd4, 0xd5, 0xc8, 0xd4, 0xd5}, image.Rect(30, 38, 146, 180), "84a1eb15d97364e8d68740e1559665dcba9dab73f3de405d2963ffcd755b3b26"}, // 1.Arin LV7, 2.Bolt LV5, 3.컴투스 LV2 with their items.
		// 점수보기 and * (랭킹등록): 자기소지금 around the handset. The title
		// asks for its own rank, then for the rows around it, and shows six
		// of them.
		{"ARAM_COM2US_MATGO2_PACKAGE", "ktfranking.com2us.com", map[string][][]byte{
			"01022220000": {login(10004, 100), record(0, 500)},
			"01033330000": {login(10004, 100), record(0, 1500)},
			"01044440000": {login(10004, 100), record(0, 2500)},
			"01055550000": {login(10004, 100), record(0, 3500)},
			"01066660000": {login(10004, 100), record(0, 4500)},
			"01077770000": {login(10004, 100), record(0, 5500)},
		}, "300 ok 60 ok 60 down 20 down 20 ok 60 star 60",
			[]byte{0xc8, 0xcb, 0xd5, 0xd5}, image.Rect(10, 40, 170, 185), "49486978db1df13e376484dc33574f5cbf76f240636cd47bdeb979f26ead4630"}, // 2 ₩450000 … 5 (나) ₩200000 … 7 ₩50000.
		// Subtests #01 and #02: a board shorter than six rows made the title
		// read before its row array and fault. The board of a fresh server
		// holds only the handset; one with two other handsets puts the
		// handset second. Empty slots without a number fill the rows after
		// the last player.
		{"ARAM_COM2US_MATGO2_PACKAGE", "ktfranking.com2us.com", nil, "300 ok 60 ok 60 down 20 down 20 ok 60 star 60",
			[]byte{0xc8, 0xcb, 0xd5, 0xd5}, image.Rect(10, 40, 170, 185), "bd630eb9737927ee4d705c0b0a022b4c3400d1fe593e193d360ddfdd77209d3f"}, // 1 (나) ₩200000, 2 … 6 empty.
		{"ARAM_COM2US_MATGO2_PACKAGE", "ktfranking.com2us.com", map[string][][]byte{
			"01022220000": {login(10004, 100), record(0, 500)},
			"01077770000": {login(10004, 100), record(0, 5500)},
		}, "300 ok 60 ok 60 down 20 down 20 ok 60 star 60",
			[]byte{0xc8, 0xcb, 0xd5, 0xd5}, image.Rect(10, 40, 170, 185), "e6418d06737815e40cb388ad11d6208e589fdd475e0c4bedf0171be7e231dab0"}, // 1 ₩550000, 2 (나) ₩200000, 3 ₩50000, 4 … 6 empty.
	}
	for _, tc := range tests {
		t.Run(tc.variable, func(t *testing.T) {
			path := os.Getenv(tc.variable)
			if path == "" {
				t.Skip(tc.variable + " is not set")
			}
			isolateHandsets(t)
			for _, number := range slices.Sorted(maps.Keys(tc.peers)) {
				t.Setenv("ARAM_NETWORK_NUMBER", number)
				peer := NewNativeHandset()
				t.Cleanup(func() { peer.CloseNetwork() })
				for _, frame := range tc.peers[number] {
					if _, err := peer.factory.(application.Factory).SocketExchange(tc.host, port, 0, frame, 4096); err != nil {
						t.Fatalf("peer %s: %v", number, err)
					}
				}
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
			var ops []byte
			f.SocketExchange = func(host string, port uint16, offset uint64, frame []byte, limit uint64) ([]byte, error) {
				reply, err := exchange(host, port, offset, frame, limit)
				if err != nil {
					t.Errorf("handset exchange: %v", err)
				} else if protocol.SocketEndpoint(host, port) == protocol.Com2usSession && len(frame) > 2 {
					ops = append(ops, frame[2])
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
			if !bytes.Equal(ops, tc.ops) {
				t.Fatalf("operations %x, want %x", ops, tc.ops)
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
