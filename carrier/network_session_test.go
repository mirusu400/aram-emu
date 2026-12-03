package carrier

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	authd "github.com/mirusu400/aram-authd"
)

func TestNetworkSessionRetriesFailedHandsetAndPinsSuccess(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/proxy/v1/handset" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		switch calls.Add(1) {
		case 1:
			fmt.Fprint(w, "1234567890123")
		case 2:
			fmt.Fprint(w, "00017")
		default:
			t.Error("cached handset fetched again")
		}
	}))
	defer server.Close()
	s, err := NewNetworkSession(server.URL+"/proxy", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, handled := s.Handle(authd.Call{Ordinal: 999}, nil); handled || calls.Load() != 0 {
		t.Fatal("unrelated call opened session")
	}
	if status, _ := s.Ranking("GET", "http://unmapped.example/rank", nil); status != 404 || calls.Load() != 0 {
		t.Fatal("unmapped game opened session")
	}
	call := authd.Call{Ordinal: 238}
	if code, handled := s.Handle(call, nil); !handled || code != ^uint32(0) || s.Complete(call) != nil {
		t.Fatal("invalid profile completed a carrier request")
	}
	if code, _ := s.Ranking("GET", "http://www.dadumbi.com/nate_pte/rank.php", nil); code != 503 || calls.Load() != 1 {
		t.Fatal("failed session ignored retry interval")
	}
	s.retryAfter = time.Now().Add(-time.Second)
	if code, handled := s.Handle(call, nil); code != 0 || !handled || s.Complete(call) == nil {
		t.Fatal("carrier session did not recover")
	}
	if _, _, ok := s.open(); !ok || calls.Load() != 2 {
		t.Fatal("session was not cached")
	}
}
