package migration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// configuredOrigin accepts only an operator configured origin. Neither a
// workflow nor an API pagination response may select another host or path.
func configuredOrigin(key string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimRight(os.Getenv(key), "/"))
	if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
		(u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"))) {
		return nil, fmt.Errorf("configure %s as an HTTPS origin or HTTP loopback", key)
	}
	return u, nil
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func discover() ([]Report, error) {
	base, err := configuredOrigin("M9M_N8N_URL")
	if err != nil {
		return nil, err
	}
	key := os.Getenv("M9M_N8N_API_KEY")
	if key == "" {
		return nil, errors.New("configure a read-only M9M_N8N_API_KEY")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	client := http.Client{Timeout: 15 * time.Second, CheckRedirect: noRedirect}
	seen := map[string]bool{}
	var entries []json.RawMessage
	cursor := ""
	left := MaxBytes
	for {
		if seen[cursor] || len(seen) >= 100 {
			return nil, errors.New("incomplete n8n inventory: repeated cursor or too many pages")
		}
		seen[cursor] = true
		query := url.Values{"limit": {"100"}, "excludePinnedData": {"true"}}
		if cursor != "" {
			query.Set("cursor", cursor)
		}
		endpoint := url.URL{Scheme: base.Scheme, Host: base.Host, Path: "/api/v1/workflows", RawQuery: query.Encode()}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
		if err != nil || req.URL.Host != base.Host || req.URL.Scheme != base.Scheme {
			return nil, errors.New("invalid n8n destination")
		}
		req.Header.Set("X-N8N-API-KEY", key)
		resp, err := client.Do(req)
		if err != nil {
			return nil, errors.New("cannot reach n8n")
		}
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, int64(left+1)))
		closeErr := resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("n8n returned HTTP %d; check the origin, key and read permissions", resp.StatusCode)
		}
		left -= len(raw)
		if readErr != nil || closeErr != nil || left < 0 {
			return nil, errors.New("incomplete n8n inventory; use smaller file exports")
		}
		var page struct {
			Data []json.RawMessage `json:"data"`
			Next string            `json:"nextCursor"`
		}
		if json.Unmarshal(raw, &page) != nil || page.Data == nil {
			return nil, errors.New("invalid n8n page")
		}
		entries = append(entries, page.Data...)
		cursor = page.Next
		if cursor == "" {
			break
		}
	}
	if len(entries) == 0 {
		return []Report{}, nil
	}
	raw, err := json.Marshal(entries)
	if err != nil {
		return nil, err
	}
	return Analyze(raw)
}
