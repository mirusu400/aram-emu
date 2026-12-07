//go:build windows || linux || darwin

package integration

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/mirusu400/aram-core/application"
	"github.com/mirusu400/aram-frontend/frontend"
)

func TestReferenceCleanRankingInHandsetBrowser(t *testing.T) {
	path := os.Getenv("ARAM_REFERENCE_CLEAN_RANKING")
	if path == "" {
		t.Skip("set ARAM_REFERENCE_CLEAN_RANKING to the original GNEX package")
	}
	isolateHandsets(t)
	h := NewNativeHandset()
	t.Cleanup(func() { h.Close(); h.CloseNetwork() })
	catalog := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(catalog.Close)
	h.cheatStore.baseURL = catalog.URL
	peer := NewNativeHandset()
	t.Cleanup(func() { peer.CloseNetwork() })
	if status, _ := peer.factory.(application.Factory).RankingExchange("GET", "http://www.game4263.com/wap/ranking/score.php?gameid=clean&phone=0110000&score=170&mode=easy", nil); status != 200 {
		t.Fatalf("seed peer score: %d", status)
	}
	ctx := context.Background()
	if _, err := h.Open(ctx, frontend.OpenRequest{Path: path}); err != nil {
		t.Fatal(err)
	}
	if err := h.Execute(ctx, frontend.CommandStart); err != nil {
		t.Fatal(err)
	}
	playHandsetKeys(t, h, "250 ok 45 ok 20 down down down ok 60")
	if err := h.QueueInput(frontend.InputEvent{Control: "hash", Pressed: true}); err != nil || h.runningRequested() {
		t.Fatalf("browser handoff left game running: %v", err)
	}
	if err := h.QueueInput(frontend.InputEvent{Control: "hash"}); err != nil {
		t.Fatal(err)
	}
	requests := h.ExternalRequests()
	if len(requests) != 1 || requests[0].Kind != frontend.ExternalRequestRanking {
		t.Fatalf("guest requests: %+v", requests)
	}
	page, err := h.OpenGameRanking(requests[0].Sequence)
	if err != nil || len(page.Sections) != 3 || !strings.Contains(page.Sections[0].Lines[0], peer.VirtualHandsetNumber()+"  170점") {
		t.Fatalf("handset page: %+v, %v", page, err)
	}
	if len(h.ExternalRequests()) != 0 {
		t.Fatal("original guest request still pending")
	}
	t.Logf("guest %s -> %s: %s", requests[0].Target, page.Title, page.Sections[0].Lines[0])
}
