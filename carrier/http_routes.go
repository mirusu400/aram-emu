package carrier

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	shared "github.com/mirusu400/aram-core/runtime"
)

type httpRoutes struct {
	destinations map[string]*url.URL
	client       *http.Client
}

// NewHTTPRoutes maps exact guest origins to operator-selected replacement
// origins. An empty specification leaves the guest network offline.
func NewHTTPRoutes(spec string) (shared.HTTPRouteProvider, error) {
	if strings.TrimSpace(spec) == "" {
		return nil, nil
	}
	routes := &httpRoutes{destinations: make(map[string]*url.URL)}
	for _, pair := range strings.Split(spec, ",") {
		guest, server, found := strings.Cut(pair, "=")
		source, _, srcOK := routeOrigin(guest)
		_, target, dstOK := routeOrigin(server)
		if !found || !srcOK || !dstOK {
			return nil, errors.New("ARAM_HTTP_ROUTES requires comma-separated guest-origin=replacement-origin HTTP(S) pairs")
		}
		if _, exists := routes.destinations[source]; exists {
			return nil, fmt.Errorf("duplicate ARAM_HTTP_ROUTES origin %s", source)
		}
		routes.destinations[source] = target
	}
	routes.client = &http.Client{
		Timeout:       3 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			DisableCompression:     true,
			MaxResponseHeaderBytes: 64 << 10,
			MaxIdleConnsPerHost:    2, IdleConnTimeout: 30 * time.Second,
		},
	}
	return routes, nil
}

func routeOrigin(raw string) (string, *url.URL, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.RawQuery != "" || u.ForceQuery || (u.EscapedPath() != "" && u.EscapedPath() != "/") {
		return "", nil, false
	}
	key, ok := originKey(u)
	return key, u, ok
}

func originKey(u *url.URL) (string, bool) {
	if (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil ||
		u.Fragment != "" || strings.Contains(u.Host, "*") || strings.HasSuffix(u.Host, ":") {
		return "", false
	}
	port := u.Port()
	if port == "" {
		port = "80"
		if u.Scheme == "https" {
			port = "443"
		}
	}
	number, err := strconv.ParseUint(port, 10, 16)
	if err != nil || number == 0 {
		return "", false
	}
	return u.Scheme + "://" + net.JoinHostPort(strings.ToLower(u.Hostname()), strconv.FormatUint(number, 10)), true
}

func (r *httpRoutes) target(rawURL string) (*url.URL, bool) {
	guest, err := url.Parse(rawURL)
	if err != nil {
		return nil, false
	}
	key, ok := originKey(guest)
	base := r.destinations[key]
	if !ok || base == nil {
		return nil, false
	}
	return &url.URL{Scheme: base.Scheme, Host: base.Host, Path: guest.Path,
		RawPath: guest.RawPath, RawQuery: guest.RawQuery, ForceQuery: guest.ForceQuery}, true
}

func (r *httpRoutes) Matches(rawURL string) bool {
	_, ok := r.target(rawURL)
	return ok
}

// These end-to-end fields cover content negotiation, forms, and conditional
// requests. Host, authentication, cookies, framing, and proxy fields belong
// to their respective endpoints.
var routeRequestHeaders = []string{
	"Accept", "Accept-Charset", "Accept-Encoding", "Accept-Language", "Cache-Control",
	"Content-Encoding", "Content-Language", "Content-Type", "If-Match", "If-Modified-Since",
	"If-None-Match", "If-Range", "If-Unmodified-Since", "Range", "User-Agent",
}
var routeResponseHeaders = []string{
	"Accept-Ranges", "Cache-Control", "Content-Encoding", "Content-Language", "Content-Length",
	"Content-Range", "Content-Type", "Date", "ETag", "Expires", "Last-Modified", "Retry-After", "Vary",
}

func connectionFields(header http.Header) map[string]bool {
	fields := make(map[string]bool)
	for _, value := range header.Values("Connection") {
		for _, field := range strings.Split(value, ",") {
			fields[http.CanonicalHeaderKey(strings.TrimSpace(field))] = true
		}
	}
	return fields
}

func (r *httpRoutes) Exchange(method, rawURL string, headers []shared.HTTPProperty, body []byte) (int32, []shared.HTTPProperty, []byte) {
	target, ok := r.target(rawURL)
	if !ok {
		return http.StatusNotFound, nil, nil
	}
	if strings.EqualFold(method, "CONNECT") {
		return http.StatusMethodNotAllowed, nil, nil
	}
	limits := shared.DefaultNetworkLimits()
	if uint64(len(body)) > limits.MaxBufferBytes {
		return http.StatusRequestEntityTooLarge, nil, nil
	}
	req, err := http.NewRequest(method, target.String(), bytes.NewReader(body))
	if err != nil || method == "" || uint32(len(headers)) > limits.MaxProperties {
		return http.StatusBadRequest, nil, nil
	}
	input := make(http.Header)
	for _, item := range headers {
		if len(item.Name) > int(limits.MaxNameBytes) || len(item.Value) > int(limits.MaxNameBytes) || strings.ContainsAny(item.Value, "\r\n\x00") {
			return http.StatusBadRequest, nil, nil
		}
		input.Add(item.Name, item.Value)
	}
	block := connectionFields(input)
	for _, name := range routeRequestHeaders {
		if !block[http.CanonicalHeaderKey(name)] {
			for _, value := range input.Values(name) {
				req.Header.Add(name, value)
			}
		}
	}
	setRouteFetchPolicy(req)
	resp, err := r.client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return http.StatusGatewayTimeout, nil, nil
		}
		return http.StatusBadGateway, nil, nil
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || (resp.StatusCode >= 300 && resp.StatusCode < 400 && resp.StatusCode != http.StatusNotModified) {
		return http.StatusBadGateway, nil, nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(limits.MaxBufferBytes)+1))
	if err != nil || uint64(len(data)) > limits.MaxBufferBytes {
		if errors.Is(err, context.DeadlineExceeded) {
			return http.StatusGatewayTimeout, nil, nil
		}
		return http.StatusBadGateway, nil, nil
	}
	block = connectionFields(resp.Header)
	var result []shared.HTTPProperty
	for _, name := range routeResponseHeaders {
		values := resp.Header.Values(name)
		if len(values) != 0 && !block[http.CanonicalHeaderKey(name)] {
			value := strings.Join(values, ", ")
			if len(value) > int(limits.MaxNameBytes) {
				return http.StatusBadGateway, nil, nil
			}
			result = append(result, shared.HTTPProperty{Name: name, Value: value})
		}
	}
	return int32(resp.StatusCode), result, data
}
