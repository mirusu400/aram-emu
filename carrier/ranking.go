package carrier

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	shared "github.com/mirusu400/aram-core/runtime"
)

// NewRankingExchange connects modeled game ranking requests to an ARAM
// ranking server. Only the configured origin is contacted. A virtual number
// lets several instances of a game with the same built-in MIN play together.
func NewRankingExchange(server, number string) (shared.RankingExchange, error) {
	if server == "" {
		return nil, nil
	}
	base, err := serviceBaseURL(server)
	if err != nil {
		return nil, err
	}
	if number != "" && (len(number) > 12 || strings.Trim(number, "0123456789") != "") {
		return nil, errors.New("ARAM_RANKING_NUMBER must contain 1 to 12 digits")
	}
	client := &http.Client{
		Timeout:       3 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return func(method, rawURL string, body []byte) (int32, []byte) {
		if !shared.IsLocalHTTPURL(rawURL) {
			return http.StatusNotFound, nil
		}
		if len(body) > 2048 {
			return http.StatusBadRequest, nil
		}
		guest, _ := url.Parse(rawURL)
		dest := base.JoinPath("v1", strings.ToLower(guest.Hostname()), guest.Path)
		dest.RawQuery = guest.RawQuery
		if number != "" {
			// Only substitute fields actually present in the game request.
			// Work on decoded form values to preserve all other guest bytes.
			switch method {
			case http.MethodPost:
				form, err := url.ParseQuery(string(body))
				if err != nil {
					return http.StatusBadRequest, nil
				}
				if form.Has("phonenumber") {
					form.Set("phonenumber", number)
					body = []byte(form.Encode())
				}
			case http.MethodGet:
				query, err := url.ParseQuery(dest.RawQuery)
				if err != nil {
					return http.StatusBadRequest, nil
				}
				if query.Has("p_num") {
					query.Set("p_num", number)
					dest.RawQuery = query.Encode()
				}
			}
		}
		req, err := http.NewRequest(method, dest.String(), bytes.NewReader(body))
		if err != nil {
			return http.StatusBadRequest, nil
		}
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		setRouteFetchPolicy(req)
		resp, err := client.Do(req)
		if err != nil {
			return http.StatusServiceUnavailable, nil
		}
		defer resp.Body.Close()
		const maxReply = 128 << 10
		reply, err := io.ReadAll(io.LimitReader(resp.Body, maxReply+1))
		if err != nil || len(reply) > maxReply || resp.StatusCode >= 300 && resp.StatusCode < 400 {
			return http.StatusBadGateway, nil
		}
		return int32(resp.StatusCode), reply
	}, nil
}

func serviceBaseURL(server string) (*url.URL, error) {
	base, err := url.Parse(server)
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") ||
		base.Hostname() == "" || base.User != nil || base.RawQuery != "" || base.ForceQuery || base.Fragment != "" {
		return nil, errors.New("virtual network server requires an HTTP or HTTPS base URL")
	}
	return base, nil
}
