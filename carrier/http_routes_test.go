package carrier

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	shared "github.com/mirusu400/aram-core/runtime"
)

func TestHTTPRoutesForwardsConfiguredRequestAndResponse(t *testing.T) {
	var received atomic.Int32
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received.Add(1)
		if r.Host == "legacy.invalid" || r.URL.EscapedPath() != "/score%2Flist" ||
			r.URL.RawQuery != "user=1%2B2&d=1&d=2" || r.Method != http.MethodPut {
			t.Errorf("unexpected request %s %s host=%q", r.Method, r.RequestURI, r.Host)
		}
		payload, err := io.ReadAll(r.Body)
		if err != nil || !bytes.Equal(payload, []byte{0, 0x81, 0xff}) {
			t.Errorf("incoming payload = %x, %v", payload, err)
		}
		if r.Header.Get("Content-Type") != "application/octet-stream" || r.Header.Get("If-None-Match") != "test-tag" {
			t.Errorf("missing request fields: %v", r.Header)
		}
		for _, name := range []string{"Authorization", "Cookie", "Proxy-Authorization", "Content-Language", "X-Guest-Secret"} {
			if r.Header.Get(name) != "" {
				t.Errorf("forwarded guest header %s", name)
			}
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("ETag", "v2")
		w.Header().Set("Connection", "Content-Language")
		w.Header().Set("Content-Language", "internal")
		w.Header().Set("Set-Cookie", "sensitive=1")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte{0xff, 2, 0})
	}))
	defer service.Close()
	routes, err := NewHTTPRoutes(" http://LEGACY.invalid:80/=" + service.URL + "/, https://other.invalid=" + service.URL + " ")
	if err != nil {
		t.Fatal(err)
	}
	const guest = "http://legacy.invalid/score%2Flist?user=1%2B2&d=1&d=2"
	if !routes.Matches(guest) || !routes.Matches("https://OTHER.invalid:443/") {
		t.Fatal("configured exact origin did not match")
	}
	headers := []shared.HTTPProperty{
		{Name: "Host", Value: "untrusted.invalid"}, {Name: "Content-Type", Value: "application/octet-stream"},
		{Name: "If-None-Match", Value: "test-tag"}, {Name: "Authorization", Value: "Basic removed"},
		{Name: "Cookie", Value: "private=1"}, {Name: "Proxy-Authorization", Value: "Basic removed"},
		{Name: "Connection", Value: "Content-Language"}, {Name: "Content-Language", Value: "internal"},
		{Name: "X-Guest-Secret", Value: "not selected"},
	}
	status, fields, data := routes.Exchange(http.MethodPut, guest, headers, []byte{0, 0x81, 0xff})
	if received.Load() != 1 || status != http.StatusCreated || !bytes.Equal(data, []byte{0xff, 2, 0}) {
		t.Fatalf("calls=%d response=%d, %v", received.Load(), status, data)
	}
	result := make(http.Header)
	for _, field := range fields {
		result.Add(field.Name, field.Value)
	}
	if result.Get("Content-Type") != "application/octet-stream" || result.Get("ETag") != "v2" ||
		result.Get("Set-Cookie") != "" || result.Get("Connection") != "" || result.Get("Content-Language") != "" {
		t.Fatalf("response headers = %v", result)
	}
}

func TestHTTPRoutesRejectUnmatchedAndRedirectedDestinations(t *testing.T) {
	var calls, redirected atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { redirected.Add(1) }))
	defer other.Close()
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Redirect(w, r, other.URL+"/redirected", http.StatusTemporaryRedirect)
	}))
	defer service.Close()
	routes, err := NewHTTPRoutes("http://legacy.invalid=" + service.URL)
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{other.URL, "http://legacy.invalid.other/", "https://legacy.invalid/",
		"http://legacy.invalid:81/", "http://user:pw@legacy.invalid/x", "http://legacy.invalid/x#fragment", "//legacy.invalid/x"} {
		status, _, _ := routes.Exchange("GET", raw, nil, nil)
		if routes.Matches(raw) || status != 404 {
			t.Fatalf("unmatched URL accepted: %q", raw)
		}
	}
	status, _, _ := routes.Exchange("GET", "http://legacy.invalid/start", nil, nil)
	if status != 502 || calls.Load() != 1 || redirected.Load() != 0 {
		t.Fatalf("redirect response %d calls=%d redirected=%d", status, calls.Load(), redirected.Load())
	}
}

func TestHTTPRoutesRejectInvalidConfigsAndOversizedResponses(t *testing.T) {
	for _, spec := range []string{"http://a/b=http://b", "http://a=https://b?x=1", "http://a=http://u:p@b",
		"http://*.a=http://b", "http://a:0=http://b", "http://a:99999=http://b", "http://a=ftp://b",
		"http://a=http://b,http://A:80/=http://c", "http://a", "http://a=http://b,"} {
		if _, err := NewHTTPRoutes(spec); err == nil {
			t.Errorf("accepted invalid config %q", spec)
		}
	}
	if routes, err := NewHTTPRoutes("  "); err != nil || routes != nil {
		t.Fatalf("empty routes = %v, %v", routes, err)
	}
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			<-r.Context().Done()
			return
		}
		block := bytes.Repeat([]byte{'x'}, 32768)
		for written := 0; written <= int(shared.DefaultNetworkLimits().MaxBufferBytes); written += len(block) {
			if _, err := w.Write(block); err != nil {
				break
			}
		}
	}))
	defer service.Close()
	routes, err := NewHTTPRoutes("http://legacy.invalid=" + service.URL)
	if err != nil {
		t.Fatal(err)
	}
	status, _, data := routes.Exchange("GET", "http://legacy.invalid/big", nil, nil)
	if status != 502 || len(data) != 0 {
		t.Fatalf("oversized response status=%d len=%d", status, len(data))
	}
	routes.(*httpRoutes).client.Timeout = 100 * time.Millisecond
	status, _, _ = routes.Exchange("GET", "http://legacy.invalid/slow", nil, nil)
	if status != 504 {
		t.Fatalf("timeout status=%d", status)
	}
	status, _, _ = routes.Exchange("POST", "http://legacy.invalid/headers", []shared.HTTPProperty{{Name: "Content-Type", Value: strings.Repeat("x", 5000)}}, nil)
	if status != 400 {
		t.Fatalf("oversized guest header returned %d", status)
	}
}
