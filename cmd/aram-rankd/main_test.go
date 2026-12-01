package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const welusia = "/v1/wrs.welus.com/game/"

func rankRequest(client *http.Client, method, url, body string) (int, string, error) {
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		return 0, "", err
	}
	response, err := client.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	return response.StatusCode, string(data), err
}

func TestSharedRankingsAcrossClientsAndRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rankings.json")
	start := func() *httptest.Server {
		t.Helper()
		s, err := openRankingServer(path)
		if err != nil {
			t.Fatal(err)
		}
		server := httptest.NewServer(s)
		t.Cleanup(server.Close)
		return server
	}
	server := start()
	type player struct {
		number string
		score  int
	}
	players := []player{{"01100000001", 2700}, {"01100000002", 2400}}
	result := make(chan error, len(players))
	for _, player := range players {
		go func() {
			form := fmt.Sprintf("gamename=welusia&order=a&phonenumber=%s&score=%d", player.number, player.score)
			status, body, err := rankRequest(server.Client(), "POST", server.URL+welusia+"updaterank.asp", form)
			if err == nil && (status != 200 || !strings.HasSuffix(body, "\r\n\r\n0")) {
				err = fmt.Errorf("submit returned %d %q", status, body)
			}
			result <- err
		}()
	}
	for range players {
		if err := <-result; err != nil {
			t.Fatal(err)
		}
	}
	server.Close()
	server = start()
	view := func() string {
		t.Helper()
		status, body, err := rankRequest(server.Client(), "POST", server.URL+welusia+"viewrank.asp", "gamename=welusia&order=a&phonenumber=01100000001&count=2")
		if err != nil || status != 200 {
			t.Fatalf("view = %d, %q, %v", status, body, err)
		}
		return body
	}
	before := view()
	if !strings.HasSuffix(before, "0|2|1|01100000002|2400|2|01100000001|2700|0|2|01100000001|2700") {
		t.Fatalf("shared ranking after restart = %q", before)
	}
	dbBefore, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// A directory in the backup slot prevents replacing the previous score.
	if err := os.Mkdir(path+".bak", 0o700); err != nil {
		t.Fatal(err)
	}
	status, _, err := rankRequest(server.Client(), "POST", server.URL+welusia+"updaterank.asp", "gamename=welusia&order=a&phonenumber=01100000001&score=1000")
	if err != nil || status != 503 {
		t.Fatalf("failed database install returned %d, %v", status, err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(after, dbBefore) || before != view() {
		t.Fatalf("failed install changed ranking: %v", err)
	}
	if err := os.Remove(path + ".bak"); err != nil {
		t.Fatal(err)
	}
	status, _, err = rankRequest(server.Client(), "POST", server.URL+welusia+"updaterank.asp", "gamename=welusia&order=a&phonenumber=01100000001&score=1000")
	if err != nil || status != 200 || !strings.Contains(view(), "|1|01100000001|1000|") {
		t.Fatalf("retry failed: %d %v", status, err)
	}
}

func TestServerLimitsAndRouting(t *testing.T) {
	server := httptest.NewServer(&rankingServer{})
	defer server.Close()
	for _, tc := range []struct {
		method, path, body string
		status             int
	}{
		{"POST", welusia + "viewrank.asp", strings.Repeat("x", maxRequestBody+1), 413},
		{"DELETE", welusia + "updaterank.asp", "", 405},
		{"GET", "/v1/other.invalid/game/viewrank.asp", "", 404},
		{"GET", "/v1/wrs.welus.com/game/%76iewrank.asp", "", 404},
		{"GET", "/game/viewrank.asp", "", 404},
		{"GET", welusia + "viewrank.asp?" + strings.Repeat("a", 8192), "", 414},
	} {
		status, _, err := rankRequest(server.Client(), tc.method, server.URL+tc.path, tc.body)
		if err != nil || status != tc.status {
			t.Fatalf("expected %d for %.80s, got %d, %v", tc.status, tc.path, status, err)
		}
	}
}

func TestServerValidatesDatabaseAndRecoversBackup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rankings.json")
	for _, data := range []string{"null", "[] trailing data", `[{"Board":"invalid"}]`, strings.Repeat(" ", maxDatabaseSize+1)} {
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := openRankingServer(path); err == nil {
			t.Fatal("invalid database was accepted")
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".bak", []byte("[]"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := openRankingServer(path); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "[]" {
		t.Fatalf("backup recovery = %q, %v", data, err)
	}
}
