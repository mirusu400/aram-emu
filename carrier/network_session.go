package carrier

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"

	authd "github.com/mirusu400/aram-authd"
	shared "github.com/mirusu400/aram-core/runtime"
)

// NetworkSession opens a virtual handset on first use. Its identity is fixed
// for this factory, so carrier polls and rewinds don't repeatedly contact the host.
type NetworkSession struct {
	server     string
	handsetURL string
	client     *http.Client

	mu         sync.Mutex
	grant      authd.Grant
	exchange   shared.RankingExchange
	retryAfter time.Time
}

func NewNetworkSession(server, number string) (*NetworkSession, error) {
	base, err := serviceBaseURL(server)
	if err != nil {
		return nil, err
	}
	endpoint := base.JoinPath("v1", "handset")
	if number != "" {
		if _, err := authd.NewGrant(number); err != nil {
			return nil, err
		}
		endpoint.RawQuery = url.Values{"number": {number}}.Encode()
	}
	return &NetworkSession{
		server: server, handsetURL: endpoint.String(),
		client: &http.Client{
			Timeout:       3 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

func (s *NetworkSession) open() (authd.Grant, shared.RankingExchange, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.exchange != nil {
		return s.grant, s.exchange, true
	}
	if time.Now().Before(s.retryAfter) {
		return authd.Grant{}, nil, false
	}
	grant, err := s.fetchHandset()
	if err == nil {
		s.exchange, err = NewRankingExchange(s.server, grant.SubscriberNumber())
	}
	if err != nil {
		s.retryAfter = time.Now().Add(time.Second)
		return authd.Grant{}, nil, false
	}
	s.grant = grant
	return grant, s.exchange, true
}

func (s *NetworkSession) fetchHandset() (authd.Grant, error) {
	req, err := http.NewRequest(http.MethodGet, s.handsetURL, nil)
	if err != nil {
		return authd.Grant{}, err
	}
	setRouteFetchPolicy(req)
	resp, err := s.client.Do(req)
	if err != nil {
		return authd.Grant{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return authd.Grant{}, fmt.Errorf("virtual handset returned HTTP %d", resp.StatusCode)
	}
	number, err := io.ReadAll(io.LimitReader(resp.Body, 13))
	if err != nil {
		return authd.Grant{}, err
	}
	return authd.NewGrant(string(number))
}

func (s *NetworkSession) Handle(call authd.Call, memory authd.Memory) (uint32, bool) {
	if !call.IsCarrierRequest() {
		return 0, false
	}
	grant, _, ok := s.open()
	if !ok {
		return ^uint32(0), true
	}
	return grant.Handle(call, memory)
}

func (s *NetworkSession) Complete(call authd.Call) *authd.Completion {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.exchange == nil {
		return nil
	}
	return s.grant.Complete(call)
}

func (s *NetworkSession) Ranking(method, rawURL string, body []byte) (int32, []byte) {
	if !shared.IsLocalHTTPURL(rawURL) {
		return http.StatusNotFound, nil
	}
	_, exchange, ok := s.open()
	if !ok {
		return http.StatusServiceUnavailable, nil
	}
	return exchange(method, rawURL, body)
}
