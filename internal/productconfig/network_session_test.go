package productconfig

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/mirusu400/aram-authd/networkd"
	"github.com/mirusu400/aram-core/netauth"
)

type handsetMemory struct {
	netauth.Memory
	address uint32
	data    []byte
}

func (m *handsetMemory) WriteBytes(address uint32, data []byte) error {
	m.address, m.data = address, append([]byte(nil), data...)
	return nil
}

func TestProductHandsetAndRankingsShareSession(t *testing.T) {
	handler, err := networkd.New(filepath.Join(t.TempDir(), "ranks.json"), "0991")
	if err != nil {
		t.Fatal(err)
	}
	var sessions atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/handset" {
			sessions.Add(1)
		}
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	t.Setenv("ARAM_NETWORK_SERVER", server.URL)
	t.Setenv("ARAM_RANKING_SERVER", "")
	t.Setenv("ARAM_HTTP_ROUTES", "")
	for i, player := range []struct{ override, number string }{{"", "0991"}, {"0992", "0992"}} {
		number := player.number
		t.Setenv("ARAM_NETWORK_NUMBER", player.override)
		factory := ApplicationFactory()
		if sessions.Load() != int32(i) {
			t.Fatal("opening a factory contacted the server")
		}
		memory := new(handsetMemory)
		call := netauth.Call{Ordinal: 106, Args: [3]uint32{0x1000, 0, 16}}
		code, handled := factory.RaptorNet.Handle(call, memory)
		if !handled || code != 0 || memory.address != 0x1000 || string(memory.data) != number+"\x00" {
			t.Fatalf("handset %q, status=%d handled=%v", memory.data, code, handled)
		}
		const form = "gamename=welusia&order=a&phonenumber=000"
		codeHTTP, _ := factory.RankingExchange("POST", "http://wrs.welus.com/game/updaterank.asp", []byte(form+"&score=120"))
		if codeHTTP != 200 {
			t.Fatalf("update returned %d", codeHTTP)
		}
		codeHTTP, board := factory.RankingExchange("POST", "http://wrs.welus.com/game/viewrank.asp", []byte(form+"&count=5"))
		if codeHTTP != 200 || !strings.Contains(string(board), "|"+number+"|120") || !strings.Contains(string(board), "|0991|120") || sessions.Load() != int32(i+1) {
			t.Fatalf("board=%q status=%d handset lookups=%d", board, codeHTTP, sessions.Load())
		}
	}
}
