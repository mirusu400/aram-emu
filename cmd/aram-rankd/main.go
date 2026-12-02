// Command aram-rankd serves the legacy ranking protocols supported by ARAM.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	shared "github.com/mirusu400/aram-core/runtime"
	"github.com/mirusu400/aram-emu/internal/savefile"
)

const (
	maxRequestBody  = 4096
	maxDatabaseSize = 1 << 20
)

type rankingServer struct {
	mu      sync.Mutex
	path    string
	entries []shared.RankingEntry
}

func openRankingServer(path string) (*rankingServer, error) {
	if path == "" {
		return nil, errors.New("ranking database path is empty")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	s := &rankingServer{path: path}
	f, err := savefile.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxDatabaseSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxDatabaseSize {
		return nil, errors.New("ranking database exceeds size limit")
	}
	if err = json.Unmarshal(data, &s.entries); err != nil {
		return nil, fmt.Errorf("decode ranking database: %w", err)
	}
	if s.entries == nil || !shared.ValidRankingEntries(s.entries) {
		return nil, errors.New("invalid ranking database entries")
	}
	return s, nil
}

func (s *rankingServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if len(r.RequestURI) > 8192 {
		http.Error(w, "URI too long", http.StatusRequestURITooLong)
		return
	}
	dest, ok := strings.CutPrefix(r.URL.EscapedPath(), "/v1/")
	rawURL := "http://" + dest
	if r.URL.RawQuery != "" {
		rawURL += "?" + r.URL.RawQuery
	}
	if !ok || !shared.IsLocalHTTPURL(rawURL) {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "unsupported request method", http.StatusMethodNotAllowed)
		return
	}
	payload, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBody))
	if err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "could not read request", http.StatusBadRequest)
		}
		return
	}
	body, status, err := s.exchange(r.Method, rawURL, payload)
	if err != nil {
		log.Printf("save ranking database: %v", err)
		http.Error(w, "could not save ranking", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/plain")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(int(status))
	_, _ = w.Write(body)
}

func (s *rankingServer) exchange(method, rawURL string, payload []byte) ([]byte, int32, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next, body, status := shared.ResolveRankingRequest(s.entries, method, rawURL, payload)
	if !slices.Equal(next, s.entries) {
		if err := s.persist(next); err != nil {
			return nil, 0, err
		}
		s.entries = next
	}
	return body, status, nil
}

func (s *rankingServer) persist(next []shared.RankingEntry) error {
	f, err := os.CreateTemp(filepath.Dir(s.path), ".aram-rankings-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = json.NewEncoder(f).Encode(next); err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return savefile.Replace(f.Name(), s.path)
}

func main() {
	listen := flag.String("listen", "127.0.0.1:17840", "TCP address for the ranking service")
	db := flag.String("db", "aram-rankings.json", "ranking database file")
	flag.Parse()
	rankings, err := openRankingServer(*db)
	if err != nil {
		log.Fatal(err)
	}
	server := &http.Server{
		Addr: *listen, Handler: rankings,
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
		WriteTimeout: 15 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10,
	}
	listener, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("serving ARAM rankings on %s", listener.Addr())
	log.Fatal(server.Serve(listener))
}
