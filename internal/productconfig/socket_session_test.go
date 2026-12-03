package productconfig

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"

	shared "github.com/mirusu400/aram-core/runtime"
	"github.com/mirusu400/aram-networkd/server"
)

func TestProductSocketPurchaseUsesDaemonAndReplaysOffline(t *testing.T) {
	handler, err := server.New(filepath.Join(t.TempDir(), "ranks.json"), "0991")
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	var reject atomic.Bool
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/socket" {
			calls.Add(1)
			if reject.Load() {
				http.Error(w, "unavailable", 503)
				return
			}
		}
		handler.ServeHTTP(w, r)
	}))
	defer host.Close()
	t.Setenv("ARAM_NETWORK_SERVER", host.URL)
	t.Setenv("ARAM_NETWORK_NUMBER", "")
	t.Setenv("ARAM_RANKING_SERVER", "")
	t.Setenv("ARAM_HTTP_ROUTES", "")
	factory := ApplicationFactory()
	if factory.SocketExchange == nil {
		t.Fatal("product did not install network session")
	}
	const address = "222.237.78.175"
	const port = 10020
	open := func(s *shared.Services) shared.ServiceID {
		t.Helper()
		id, err := s.Network.OpenSocket(1, 2, 1)
		if err != nil {
			t.Fatal(err)
		}
		if err = s.Network.ConnectSocket(1, id, address, port); err != nil {
			t.Fatal(err)
		}
		if err = s.CompleteSocketResponse(1, id, true, 0); err != nil {
			t.Fatal(err)
		}
		return id
	}
	const request = "CKN_U|0|virtualgame|test|item|1.00"
	testExchange := func(s *shared.Services, expectedCalls int32) {
		t.Helper()
		id := open(s)
		if _, err := s.WriteSocketRequest(1, id, []byte(request[:3])); err != nil {
			t.Fatal(err)
		}
		if calls.Load() != expectedCalls {
			t.Fatal("incomplete request contacted daemon")
		}
		reject.Store(true)
		if _, err := s.WriteSocketRequest(1, id, []byte(request[3:])); !errors.Is(err, shared.ErrSocketExchangeUnavailable) {
			t.Fatalf("unavailable service returned %v", err)
		}
		reject.Store(false)
		if _, err := s.WriteSocketRequest(1, id, []byte(request[3:])); err != nil {
			t.Fatal(err)
		}
		got, err := s.Network.SocketRead(1, id, 100)
		if err != nil || !bytes.Equal(got, []byte("\x00\x08SKN_U|0|")) {
			t.Fatalf("virtual purchase result=%q err=%v", got, err)
		}
	}
	recording, err := shared.NewServices(shared.Config{ReplayMode: shared.ReplayRecord})
	if err != nil {
		t.Fatal(err)
	}
	recording.SocketExchange = factory.SocketExchange
	testExchange(recording, 0)
	if calls.Load() != 2 {
		t.Fatalf("daemon requests=%d, expected failure and retry", calls.Load())
	}
	log := recording.Replay.Snapshot()
	log.Mode = shared.ReplayPlayback
	playback, err := shared.NewServices(shared.Config{ReplayMode: shared.ReplayPlayback})
	if err != nil {
		t.Fatal(err)
	}
	if err = playback.Replay.Restore(log); err != nil {
		t.Fatal(err)
	}
	playback.SocketExchange = func(string, uint16, uint64, []byte, uint64) ([]byte, error) {
		t.Fatal("offline playback contacted a live provider")
		return nil, nil
	}
	host.Close()
	testExchange(playback, 2)
	if playback.Replay.Snapshot().Cursor != uint32(len(log.Entries)) {
		t.Fatal("replay did not consume all socket outcomes")
	}
}
