//go:build windows || darwin || linux

package integration

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/mirusu400/aram-core/application"
	"github.com/mirusu400/aram-frontend/frontend"
	"github.com/mirusu400/aram-networkd/protocol"
)

// The original KTF archive includes the save needed to enter the in-game shop.
// All purchases use a temporary handset and the normal embedded service.
func TestReferenceDemonHunterKOINShop(t *testing.T) {
	path := os.Getenv("ARAM_DEMON_HUNTER_PACKAGE")
	if path == "" {
		t.Skip("ARAM_DEMON_HUNTER_PACKAGE is not set")
	}
	isolateHandsets(t)
	ctx := context.Background()
	catalog := httptest.NewServer(http.NotFoundHandler())
	defer catalog.Close()

	checkDemonHunterShop(t, ctx, path, catalog.URL, 9999)
	checkDemonHunterShop(t, ctx, path, catalog.URL, 9997)
}

func checkDemonHunterShop(t *testing.T, ctx context.Context, path, catalogURL string, balance int) {
	t.Helper()
	h := NewNativeHandset()
	defer h.CloseNetwork()
	defer h.Close()
	h.cheatStore.baseURL = catalogURL
	if err := h.ConfigureStateRoot(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	factory := h.factory.(application.Factory)
	exchange := factory.SocketExchange
	if exchange == nil {
		t.Fatal("missing virtual handset network")
	}
	checked, paid := false, false
	factory.SocketExchange = func(host string, port uint16, offset uint64, frame []byte, limit uint64) ([]byte, error) {
		reply, err := exchange(host, port, offset, frame, limit)
		op, _, _ := protocol.ParseKOIN(frame)
		if err == nil && op.Price == 2 && bytes.Equal(reply, op.Response(balance)) {
			if op.Purchase {
				paid = true
			} else {
				checked = true
			}
		}
		return reply, err
	}
	h.factory = factory
	info, err := h.Open(ctx, frontend.OpenRequest{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	if info.SHA256 != "155972cac6641e918c62b9c18cc859a74bc5cbab48bb42cbb4068e31a95485ad" {
		t.Fatalf("unexpected Demon Hunter archive %s", info.SHA256)
	}
	if err := h.Execute(ctx, frontend.CommandStart); err != nil {
		t.Fatal(err)
	}
	play := func(keys string) { playHandsetKeys(t, h, keys) }
	// Load the supplied save, enter SYSTEM and select the paid shop.
	play("400 ok 300 ok 40 ok 110 ok 140")
	play("back 30 star 30 ok 24")
	// Select the super pickaxe and the KOIN payment method.
	play("down 10 down 10 ok 60 ok 50 ok 50 right 16 ok 740")
	if !checked {
		t.Fatalf("game did not read its %d KOIN balance", balance)
	}
	if balance == 9999 {
		// The game's purchase prompt defaults to Cancel.
		play("left 20 ok 240")
		if !paid {
			t.Fatal("game did not receive the purchase acknowledgement")
		}
	}
}

func playHandsetKeys(t *testing.T, handset *NativeHandset, sequence string, peers ...*NativeHandset) {
	t.Helper()
	all := append([]*NativeHandset{handset}, peers...)
	advance := func(frames int) {
		t.Helper()
		for range frames {
			for _, h := range all {
				if err := h.RunFrame(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	for _, token := range strings.Fields(sequence) {
		if frames, err := strconv.Atoi(token); err == nil {
			advance(frames)
			continue
		}
		if err := handset.QueueInput(frontend.InputEvent{Control: token, Pressed: true}); err != nil {
			t.Fatal(err)
		}
		advance(3)
		if err := handset.QueueInput(frontend.InputEvent{Control: token}); err != nil {
			t.Fatal(err)
		}
		advance(9)
	}
}
