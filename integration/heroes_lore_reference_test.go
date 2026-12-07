//go:build windows || darwin || linux

package integration

import (
	"bytes"
	"context"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/mirusu400/aram-core/application"
	"github.com/mirusu400/aram-frontend/frontend"
	"github.com/mirusu400/aram-networkd/protocol"
	"github.com/mirusu400/aram-networkd/server"
)

// Set ARAM_HEROES_LORE_SAVE to the handset's savedata.bin with Ian unlocked
// and a transferable item in the first inventory slot. Only a private copy is used.
func TestReferenceHeroesLoreWarehouse(t *testing.T) {
	archive, save := os.Getenv("ARAM_HEROES_LORE_PACKAGE"), os.Getenv("ARAM_HEROES_LORE_SAVE")
	if archive == "" || save == "" {
		t.Skip("set ARAM_HEROES_LORE_PACKAGE and ARAM_HEROES_LORE_SAVE")
	}
	t.Run("embedded", func(t *testing.T) { playHeroWarehouse(t, archive, save, false) })
	t.Run("shared-server", func(t *testing.T) { playHeroWarehouse(t, archive, save, true) })
}

func playHeroWarehouse(t *testing.T, archive, save string, remote bool) {
	t.Helper()
	const digest = "07cf7d875d1e7e12deed532fe9e979583b816efa6a04672bec049776c1b5b850"
	isolateHandsets(t)
	if remote {
		t.Setenv("ARAM_NETWORK_NUMBER", "01012341234")
	}
	state := t.TempDir()
	if err := os.Mkdir(filepath.Join(state, digest), 0700); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(save)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, digest, "savedata.bin"), saved, 0600); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(t.TempDir(), "network.json")
	catalog := httptest.NewServer(http.NotFoundHandler())
	defer catalog.Close()

	type exchange struct{ request, reply []byte }
	play := func(keys string) map[byte]exchange {
		t.Helper()
		if remote {
			api, err := server.New(db, "01012341234")
			if err != nil {
				t.Fatal(err)
			}
			service := httptest.NewServer(api)
			defer service.Close()
			t.Setenv("ARAM_NETWORK_SERVER", service.URL)

		}
		handset := NewNativeHandset()
		defer handset.CloseNetwork()
		defer handset.Close()
		handset.cheatStore.baseURL = catalog.URL
		if err := handset.ConfigureStateRoot(state); err != nil {
			t.Fatal(err)
		}
		factory := handset.factory.(application.Factory)
		socket := factory.SocketExchange
		observed := make(map[byte]exchange)
		factory.SocketExchange = func(host string, port uint16, offset uint64, frame []byte, limit uint64) ([]byte, error) {
			reply, err := socket(host, port, offset, frame, limit)
			if protocol.SocketEndpoint(host, port) == protocol.HeroService {
				if err != nil || len(frame) < 5 || len(reply) < 53 {
					t.Fatalf("warehouse datagram %x: %v", frame, err)
				}
				observed[frame[4]] = exchange{bytes.Clone(frame[5:]), bytes.Clone(reply[52:])}
			}
			return reply, err
		}
		handset.factory = factory
		ctx := context.Background()
		info, err := handset.Open(ctx, frontend.OpenRequest{Path: archive})
		if err != nil {
			t.Fatal(err)
		}
		if info.SHA256 != digest {
			t.Fatalf("unexpected Heroes Lore archive %s", info.SHA256)
		}
		if err := handset.Execute(ctx, frontend.CommandStart); err != nil {
			t.Fatal(err)
		}
		// Network, confirm the connection, enter the shop as Ian, then select My Warehouse.
		playHandsetKeys(t, handset, "330 ok 80 down ok 45 ok 35 num1 280 down ok 80 ok 100 down down down ok 90 "+keys)
		return observed
	}

	deposit := play("ok 40 ok 35 ok 40")[0x29]
	if len(deposit.request) != 31 || len(deposit.reply) != 6 || deposit.reply[1] != 1 {
		t.Fatalf("game did not store its item: %+v", deposit)
	}
	id := binary.BigEndian.Uint32(deposit.reply[2:])
	reconnect := play("ok 30 ok 80")
	list := reconnect[0x2b].reply
	if len(list) != 36 {
		t.Fatalf("reopened warehouse contained %d bytes, want one item and its balance", len(list))
	}
	want := bytes.Clone(deposit.request)
	want[9], want[10] = want[10], want[9]
	binary.BigEndian.PutUint32(want[23:], id)
	claim := reconnect[0x2a]
	if !bytes.Equal(list[1:32], want) || len(claim.request) != 4 || binary.BigEndian.Uint32(claim.request) != id || !bytes.Equal(claim.reply, []byte{0x2a, 1}) {
		t.Fatalf("original game did not retrieve its deposited item: list %x, claim %+v", list, claim)
	}
	// The unmodified game persisted the item in Ian's bag. It can deposit it again.
	reopened := play("ok 40 ok 35 ok 40")
	if len(reopened[0x2b].reply) != 5 || !bytes.Equal(reopened[0x29].request, deposit.request) {
		t.Fatalf("withdrawn item did not return to the saved inventory: %+v", reopened[0x29])
	}
}
