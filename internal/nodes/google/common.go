// Package google holds the n8n-compatible Google service nodes: Gmail
// (n8n-nodes-base.gmail) and Google Drive (n8n-nodes-base.googleDrive).
package google

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// OAuthToken returns the bearer token of an n8n OAuth2 credential. n8n keeps
// it at oauthTokenData.access_token; m9m also accepts a flat accessToken
// field. oauthTokenData may be a JSON string or a map rendered by fmt.
// Tokens are not refreshed.
func OAuthToken(cred map[string]string) (string, error) {
	if cred == nil {
		return "", fmt.Errorf("no OAuth2 credential found: it needs an access token (accessToken or oauthTokenData.access_token)")
	}
	if t := cred["accessToken"]; t != "" {
		return t, nil
	}
	if t := cred["access_token"]; t != "" {
		return t, nil
	}
	if raw := cred["oauthTokenData"]; raw != "" {
		var data map[string]interface{}
		if json.Unmarshal([]byte(raw), &data) == nil {
			if t, ok := data["access_token"].(string); ok && t != "" {
				return t, nil
			}
		}
		// fmt.Sprint of a map: map[access_token:xyz ...]
		if m := regexp.MustCompile(`access_token:([^\s\]]+)`).FindStringSubmatch(raw); m != nil {
			return m[1], nil
		}
	}
	if t := cred["oauthTokenData_access_token"]; t != "" {
		return t, nil
	}
	return "", fmt.Errorf("credential has no access token (set accessToken or oauthTokenData.access_token); token refresh is not supported")
}

// RLValue returns the value of an n8n resource locator parameter
// ({"__rl": true, "value": ..., "mode": "list"|"id"|"url"}), or the
// parameter itself when it is a plain value. For mode "url" the id is
// extracted with extract, when given.
func RLValue(v interface{}, extract func(string) string) string {
	if m, ok := v.(map[string]interface{}); ok {
		val := str(m["value"])
		if mode, _ := m["mode"].(string); mode == "url" && extract != nil {
			if id := extract(val); id != "" {
				return id
			}
		}
		return val
	}
	return str(v)
}

var (
	driveIDPattern     = regexp.MustCompile(`/(?:d|folders|drives)/([-\w]+)`)
	driveIDParamRegexp = regexp.MustCompile(`[?&]id=([-\w]+)`)
)

// driveIDFromURL extracts a Drive file, folder or shared drive id from a
// Google Drive / Docs URL.
func driveIDFromURL(u string) string {
	if m := driveIDPattern.FindStringSubmatch(u); m != nil {
		return m[1]
	}
	if m := driveIDParamRegexp.FindStringSubmatch(u); m != nil {
		return m[1]
	}
	return ""
}

func str(v interface{}) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	default:
		return fmt.Sprint(t)
	}
}

func boolParam(v interface{}, def bool) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		if t == "" {
			return def
		}
		b, err := strconv.ParseBool(t)
		if err != nil {
			return def
		}
		return b
	}
	return def
}

func intParam(v interface{}, def int) int {
	switch t := v.(type) {
	case float64:
		return int(t)
	case int:
		return t
	case int64:
		return int(t)
	case string:
		if n, err := strconv.Atoi(t); err == nil {
			return n
		}
	}
	return def
}

func mapParam(v interface{}) map[string]interface{} {
	if m, ok := v.(map[string]interface{}); ok {
		return m
	}
	return map[string]interface{}{}
}

// stringList accepts an array or a comma-separated string.
func stringList(v interface{}) []string {
	var out []string
	switch t := v.(type) {
	case []interface{}:
		for _, e := range t {
			if s := strings.TrimSpace(str(e)); s != "" {
				out = append(out, s)
			}
		}
	case []string:
		for _, s := range t {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
	case string:
		for _, s := range strings.Split(t, ",") {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

// apiClient performs authenticated Google API calls.
type apiClient struct {
	http    *http.Client
	baseURL string
	token   string
	ctx     context.Context
}

// APIError is a non-2xx response from a Google API.
type APIError struct {
	Status int
	Body   string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("google api returned status %d: %s", e.Status, strings.TrimSpace(e.Body))
}

func (c *apiClient) do(method, path string, qs url.Values, body io.Reader, contentType string) (*http.Response, []byte, error) {
	u := c.baseURL + path
	if len(qs) > 0 {
		u += "?" + qs.Encode()
	}
	req, err := http.NewRequestWithContext(c.ctx, method, u, body)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp, data, &APIError{Status: resp.StatusCode, Body: string(data)}
	}
	return resp, data, nil
}

// json sends body (if not nil) as JSON and decodes a JSON object response.
// An empty response body decodes to an empty map.
func (c *apiClient) json(method, path string, qs url.Values, body interface{}) (map[string]interface{}, error) {
	var r io.Reader
	ct := ""
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		r = bytes.NewReader(b)
		ct = "application/json"
	}
	_, data, err := c.do(method, path, qs, r, ct)
	if err != nil {
		return nil, err
	}
	out := map[string]interface{}{}
	if len(bytes.TrimSpace(data)) == 0 {
		return out, nil
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	return out, nil
}

func newHTTPClient() *http.Client {
	return &http.Client{Timeout: 60 * time.Second}
}
