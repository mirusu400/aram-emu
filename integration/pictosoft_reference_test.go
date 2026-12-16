//go:build windows || darwin || linux

package integration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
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

// Alba Tycoon 2 authenticates on first launch, buys cans and registers its
// scores. Two handsets on the embedded network share the ranking boards.
func TestReferenceAlbaTycoonServices(t *testing.T) {
	path := os.Getenv("ARAM_ALBA_TYCOON2_PACKAGE")
	if path == "" {
		t.Skip("set ARAM_ALBA_TYCOON2_PACKAGE to the original LGT Alba Tycoon 2 archive")
	}
	isolateHandsets(t)
	catalog := httptest.NewServer(http.NotFoundHandler())
	defer catalog.Close()
	ctx := context.Background()
	var served []string
	open := func() *NativeHandset {
		t.Helper()
		h := NewNativeHandset()
		t.Cleanup(func() { h.Close(); h.CloseNetwork() })
		h.cheatStore.baseURL = catalog.URL
		if err := h.ConfigureStateRoot(t.TempDir()); err != nil {
			t.Fatal(err)
		}
		factory := h.factory.(application.Factory)
		exchange := factory.SocketExchange
		if exchange == nil {
			t.Fatal("missing virtual handset network")
		}
		factory.SocketExchange = func(host string, port uint16, offset uint64, frame []byte, limit uint64) ([]byte, error) {
			reply, err := exchange(host, port, offset, frame, limit)
			kind := protocol.SocketEndpoint(host, port)
			if err != nil || offset != 0 {
				served = append(served, "failed "+kind)
				return reply, err
			}
			if kind == protocol.NurseBilling {
				bill, _, err := protocol.ParsePictosoftBilling(frame)
				switch {
				case err != nil || bill.Game != "alba2":
				case bill.Command == protocol.PictosoftCharge && bill.Product == "0002D4D0004" && bytes.Equal(reply, protocol.PictosoftChargeReply("alba2")):
					served = append(served, "charge")
				case bill.Command == protocol.PictosoftRanking && bill.Scores == [10]int64{} && bytes.HasPrefix(reply[min(2, len(reply)):], []byte("SRNK1|")):
					served = append(served, "ranking")
				}
				return reply, err
			}
			if op, _, err := protocol.ParseNurse(kind, frame); err == nil && op.Command == "IR" && bytes.Equal(reply, protocol.PictosoftAuthReply()) {
				served = append(served, "auth")
			}
			return reply, err
		}
		h.factory = factory
		info, err := h.Open(ctx, frontend.OpenRequest{Path: path})
		if err != nil {
			t.Fatal(err)
		}
		// Both known LGT archives carry the same game.
		switch info.SHA256 {
		case "fe76e641bb3df380b5a2cbd61b978c83c0cbead3ea3c13b6cf38b07571e74c5a", "2c80548d61ce245131e35667fbdc6d314a161404c4327e74d06c8d48370c6332":
		default:
			t.Fatalf("unexpected Alba Tycoon 2 archive %s", info.SHA256)
		}
		if err := h.Execute(ctx, frontend.CommandStart); err != nil {
			t.Fatal(err)
		}
		return h
	}
	expect := func(h *NativeHandset, label string, crop image.Rectangle, hash string, services ...string) {
		t.Helper()
		f := h.VideoFrame().Image
		if f == nil {
			t.Fatal("guest has no video frame")
		}
		pixels := image.NewRGBA(image.Rect(0, 0, crop.Dx(), crop.Dy()))
		draw.Draw(pixels, pixels.Bounds(), f, crop.Min, draw.Src)
		actual := sha256.Sum256(pixels.Pix)
		if hex.EncodeToString(actual[:]) != hash {
			t.Fatalf("expected %s, screen pixels %x", label, actual)
		}
		if len(served) != len(services) {
			t.Fatalf("%s: served %q, want %q", label, served, services)
		}
		for i := range services {
			if served[i] != services[i] {
				t.Fatalf("%s: served %q, want %q", label, served, services)
			}
		}
		served = served[:0]
	}
	dialog := image.Rect(62, 138, 182, 222)
	board := image.Rect(40, 110, 200, 230)
	// Dismiss the notices and accept the one-time server authentication.
	const boot = "200 ok 300 ok 100 ok 100 ok 100 ok 100 ok 100 ok 100 ok 100 ok 100 ok 100 ok 100"
	// From the authentication result, open the main menu and 랭킹보기, then
	// confirm #:랭킹등록 on the asset board.
	const ranking = "ok 100 ok 60 down 30 down 30 down 30 down 30 ok 80 hash 80 ok 160"

	first := open()
	playHandsetKeys(t, first, boot)
	expect(first, "authentication result", image.Rect(60, 130, 180, 225), "93494b2ced0652ec45092a6deec9cbb68dc5db12ed0a01804e3409743cb90cbf", "auth")
	// 캔상점 → 캔 충전하기 for 340 cans, then answer 예.
	playHandsetKeys(t, first, "ok 100 ok 60 down 30 ok 80 ok 80 ok 80 left 30 ok 120")
	expect(first, "340 cans purchased", dialog, "d640937f460290fa9ff625f8c86fd5ab1d96852a13c83e672dcb9cd63e7ac48d", "charge")
	playHandsetKeys(t, first, "ok 60 back 60 back 60 down 30 down 30 down 30 ok 80 hash 80 ok 160")
	// The asset board shows 1위 1234 and 나는 1위.
	expect(first, "the first handset alone on the board", board, "7b534924b8a744466d28bc88bb5d979b002d30d36b1a217c581c44ae9d076391", "ranking")

	second := open()
	if first.VirtualHandsetNumber() != "01012341234" || second.VirtualHandsetNumber() != "01012341235" {
		t.Fatal("unexpected isolated handset numbers")
	}
	playHandsetKeys(t, second, boot+" "+ranking)
	// Equal scores keep registration order: 1위 1234, 2위 1235, 나는 2위.
	expect(second, "both handsets on the board", board, "cd9232eb3eb5e42f2a1fddb5256156b4f4f13e4f5dbf9c51f660745f0f275abf", "auth", "ranking")
}

// The LGT Demon Hunter authenticates once before its title screen. The game
// checks for the exact IROK reply.
func TestReferenceLGTDemonHunterAuthentication(t *testing.T) {
	path := os.Getenv("ARAM_LGT_DEMON_HUNTER_PACKAGE")
	if path == "" {
		t.Skip("set ARAM_LGT_DEMON_HUNTER_PACKAGE to the original LGT Demon Hunter archive")
	}
	isolateHandsets(t)
	catalog := httptest.NewServer(http.NotFoundHandler())
	defer catalog.Close()
	ctx := context.Background()
	h := NewNativeHandset()
	defer h.CloseNetwork()
	defer h.Close()
	h.cheatStore.baseURL = catalog.URL
	if err := h.ConfigureStateRoot(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	factory := h.factory.(application.Factory)
	exchange := factory.SocketExchange
	if exchange == nil {
		t.Fatal("missing virtual handset network")
	}
	authenticated := 0
	factory.SocketExchange = func(host string, port uint16, offset uint64, frame []byte, limit uint64) ([]byte, error) {
		reply, err := exchange(host, port, offset, frame, limit)
		op, _, perr := protocol.ParseNurse(protocol.SocketEndpoint(host, port), frame)
		if err == nil && perr == nil && offset == 0 && op.Command == "IR2" && bytes.Equal(reply, protocol.PictosoftAuthReply()) {
			authenticated++
		}
		return reply, err
	}
	h.factory = factory
	info, err := h.Open(ctx, frontend.OpenRequest{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	if info.SHA256 != "9acb5e0387ebd09b1f65ed8f43db45f01e52045a502df00358e5b23a9beb5055" {
		t.Fatalf("unexpected LGT Demon Hunter archive %s", info.SHA256)
	}
	if err := h.Execute(ctx, frontend.CommandStart); err != nil {
		t.Fatal(err)
	}
	// Accept the first-run notice that asks for the server authentication.
	playHandsetKeys(t, h, "200 ok 200 ok 100 ok 120")
	if authenticated != 1 {
		t.Fatalf("game sent %d accepted authentications", authenticated)
	}
	f := h.VideoFrame().Image
	if f == nil {
		t.Fatal("guest has no video frame")
	}
	crop := image.Rect(38, 138, 206, 186)
	pixels := image.NewRGBA(image.Rect(0, 0, crop.Dx(), crop.Dy()))
	draw.Draw(pixels, pixels.Bounds(), f, crop.Min, draw.Src)
	if actual := sha256.Sum256(pixels.Pix); hex.EncodeToString(actual[:]) != "38a65a43f048e60af3eea784eb7a9d4f0c3562951ca048dc6416bddbbc26f97c" {
		t.Fatalf("expected the authentication result, dialog pixels %x", actual)
	}
}
