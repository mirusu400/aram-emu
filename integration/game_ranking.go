package integration

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode"

	"github.com/mirusu400/aram-core/application"
	aramcore "github.com/mirusu400/aram-core/core"
	"github.com/mirusu400/aram-frontend/frontend"
	"github.com/mirusu400/aram-networkd/protocol"
)

func (b *Backend) OpenGameRanking(sequence uint64) (frontend.GameRankingPage, error) {
	b.operationMu.Lock()
	defer b.operationMu.Unlock()
	var page frontend.GameRankingPage
	outbox, ok := b.currentMachine().(aramcore.ExternalRequestMachine)
	if !ok {
		return page, frontend.ErrHostEventUnsupported
	}
	requests := outbox.ExternalRequests()
	if len(requests) == 0 || requests[0].Sequence != sequence || requests[0].Kind != aramcore.ExternalRequestBrowser || !protocol.IsRankingPageURL(requests[0].Target) {
		return page, frontend.ErrHostEventUnsupported
	}
	factory, ok := b.factory.(application.Factory)
	if !ok || factory.RankingExchange == nil {
		return page, errors.New("virtual ranking service is unavailable")
	}
	status, body := factory.RankingExchange(http.MethodGet, requests[0].Target, nil)
	if status != http.StatusOK {
		return page, fmt.Errorf("virtual ranking service returned HTTP %d", status)
	}
	if len(body) > 32<<10 || json.Unmarshal(body, &page) != nil || !validRankingPage(page) {
		return frontend.GameRankingPage{}, errors.New("invalid virtual ranking page")
	}
	outbox.ClearExternalRequests(sequence)
	return page, nil
}

func validRankingPage(page frontend.GameRankingPage) bool {
	shortText := func(s string) bool {
		return len(s) > 0 && len(s) <= 256 && strings.IndexFunc(s, unicode.IsControl) < 0
	}
	if !shortText(page.Title) || len(page.Sections) < 1 || len(page.Sections) > 4 {
		return false
	}
	for _, section := range page.Sections {
		if !shortText(section.Label) || len(section.Lines) < 1 || len(section.Lines) > 8 {
			return false
		}
		for _, line := range section.Lines {
			if !shortText(line) {
				return false
			}
		}
	}
	return true
}
