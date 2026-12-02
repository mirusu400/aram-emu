package carrier

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRankingExchangeRoutesOnlyModeledRequests(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		switch r.URL.Path {
		case "/v1/wrs.welus.com/game/updaterank.asp":
			if err := r.ParseForm(); err != nil || r.PostForm.Get("score") != "500" || r.PostForm.Get("phonenumber") != "09900000001" {
				t.Errorf("incorrect forwarded form %v", r.PostForm)
			}
			io.WriteString(w, "0")
		case "/v1/www.dadumbi.com/nate_pte/rank.php":
			if r.URL.Query().Get("p_num") != "09900000001" {
				t.Error("virtual number missing from GET")
			}
			http.Redirect(w, r, "/outside", http.StatusFound)
		default:
			t.Errorf("unexpected path %q", r.URL.Path)
		}
	}))
	defer server.Close()
	exchange, err := NewRankingExchange(server.URL, "09900000001")
	if err != nil {
		t.Fatal(err)
	}
	code, body := exchange("POST", "http://wrs.welus.com/game/updaterank.asp", []byte("score=500&phonenumber=123"))
	if code != 200 || string(body) != "0" {
		t.Fatalf("update %d %q", code, body)
	}
	code, _ = exchange("GET", "http://www.dadumbi.com/nate_pte/rank.php?p_num=123", nil)
	if code != http.StatusBadGateway {
		t.Fatalf("redirect %d", code)
	}
	code, _ = exchange("POST", "http://invalid.example/game/updaterank.asp", nil)
	if code != 404 || requests != 2 {
		t.Fatalf("unexpected routing: status %d, requests %d", code, requests)
	}
	for _, invalid := range []string{"ftp://local.example", "https://user@local.example", "https://local.example/?target=elsewhere"} {
		if _, err := NewRankingExchange(invalid, "1"); err == nil {
			t.Errorf("accepted %q", invalid)
		}
	}
	if _, err := NewRankingExchange(server.URL, strings.Repeat("1", 13)); err == nil {
		t.Error("accepted overlong MIN")
	}
}
