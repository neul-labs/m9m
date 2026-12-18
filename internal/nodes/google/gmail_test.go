package google

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/model"
)

type recorded struct {
	Method, Path, Query, Auth, ContentType string
	Body                                   []byte
}

type fakeAPI struct {
	mu       sync.Mutex
	requests []recorded
	handler  func(w http.ResponseWriter, r *http.Request, body []byte)
}

func newFake(t *testing.T, h func(w http.ResponseWriter, r *http.Request, body []byte)) (*fakeAPI, *httptest.Server) {
	f := &fakeAPI{handler: h}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.requests = append(f.requests, recorded{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("Authorization"), r.Header.Get("Content-Type"), body})
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		f.handler(w, r, body)
	}))
	t.Cleanup(srv.Close)
	return f, srv
}

func writeJSON(w http.ResponseWriter, v interface{}) {
	_ = json.NewEncoder(w).Encode(v)
}

func gmailParams(srvURL string, extra map[string]interface{}) map[string]interface{} {
	p := map[string]interface{}{
		"gmailOAuth2_oauthTokenData": `{"access_token":"ya29.test","token_type":"Bearer"}`,
		"gmailOAuth2_baseUrl":        srvURL,
	}
	for k, v := range extra {
		p[k] = v
	}
	return p
}

func decodeRaw(t *testing.T, body []byte) (map[string]interface{}, string) {
	t.Helper()
	var req map[string]interface{}
	require.NoError(t, json.Unmarshal(body, &req))
	raw, err := base64.RawURLEncoding.DecodeString(req["raw"].(string))
	require.NoError(t, err)
	return req, string(raw)
}

func TestGmailSend(t *testing.T) {
	f, srv := newFake(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		switch r.URL.Path {
		case "/gmail/v1/users/me/profile":
			writeJSON(w, map[string]interface{}{"emailAddress": "me@example.com"})
		case "/gmail/v1/users/me/messages/send":
			writeJSON(w, map[string]interface{}{"id": "msg-1", "threadId": "thr-1", "labelIds": []string{"SENT"}})
		default:
			http.NotFound(w, r)
		}
	})
	items := []model.DataItem{
		{JSON: map[string]interface{}{"email": "ada@example.com", "name": "Ada"}},
		{JSON: map[string]interface{}{"email": "bob@example.com", "name": "Bob"}},
	}
	out, err := NewGmailNode().Execute(items, gmailParams(srv.URL, map[string]interface{}{
		"sendTo":    "={{ $json.email }}",
		"subject":   "=Hello {{ $json.name }}",
		"emailType": "text",
		"message":   "=Hi {{ $json.name }}, welcome.",
		"options": map[string]interface{}{
			"ccList":     "cc1@example.com, cc2@example.com",
			"senderName": "Robot",
			"replyTo":    "support@example.com",
		},
	}))
	require.NoError(t, err)
	require.Len(t, out, 2)
	assert.Equal(t, "msg-1", out[0].JSON["id"])
	assert.Equal(t, "thr-1", out[0].JSON["threadId"])

	var sends []recorded
	for _, r := range f.requests {
		assert.Equal(t, "Bearer ya29.test", r.Auth)
		if r.Path == "/gmail/v1/users/me/messages/send" {
			sends = append(sends, r)
		}
	}
	require.Len(t, sends, 2)
	assert.Equal(t, "POST", sends[0].Method)
	_, raw := decodeRaw(t, sends[1].Body)
	assert.Contains(t, raw, "To: bob@example.com\r\n")
	assert.Contains(t, raw, "Subject: Hello Bob\r\n")
	assert.Contains(t, raw, "Cc: cc1@example.com, cc2@example.com\r\n")
	assert.Contains(t, raw, "From: Robot <me@example.com>\r\n")
	assert.Contains(t, raw, "Reply-To: support@example.com\r\n")
	assert.Contains(t, raw, "Content-Type: text/plain; charset=utf-8")
	assert.Contains(t, raw, "Hi Bob, welcome.")
}

func TestGmailSendHTMLWithAttachment(t *testing.T) {
	f, srv := newFake(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		writeJSON(w, map[string]interface{}{"id": "m2", "threadId": "t2", "labelIds": []string{"SENT"}})
	})
	items := []model.DataItem{{
		JSON: map[string]interface{}{},
		Binary: map[string]model.BinaryData{"data": {
			Data: base64.StdEncoding.EncodeToString([]byte("a,b\n1,2\n")), MimeType: "text/csv", FileName: "report.csv",
		}},
	}}
	_, err := NewGmailNode().Execute(items, gmailParams(srv.URL, map[string]interface{}{
		"sendTo":  "ada@example.com",
		"subject": "Report é",
		"message": "<b>see attached</b>",
		"options": map[string]interface{}{
			"attachmentsUi": map[string]interface{}{"attachmentsBinary": []interface{}{map[string]interface{}{"property": "data"}}},
		},
	}))
	require.NoError(t, err)
	_, raw := decodeRaw(t, f.requests[0].Body)
	// emailType defaults to html (typeVersion 2.1).
	assert.Contains(t, raw, "Content-Type: text/html; charset=utf-8")
	assert.Contains(t, raw, "multipart/mixed")
	assert.Contains(t, raw, `filename=report.csv`)
	assert.Contains(t, raw, base64.StdEncoding.EncodeToString([]byte("a,b\n1,2\n")))
	assert.Contains(t, raw, "Subject: =?utf-8?q?Report_=C3=A9?=")
}

func metadataMessage(id string) map[string]interface{} {
	return map[string]interface{}{
		"id": id, "threadId": "thr-" + id, "snippet": "Hello there", "labelIds": []string{"INBOX", "UNREAD"},
		"sizeEstimate": 1234, "historyId": "99", "internalDate": "1700000000000",
		"payload": map[string]interface{}{
			"mimeType": "text/plain",
			"headers": []map[string]string{
				{"name": "From", "value": "Ada <ada@example.com>"},
				{"name": "To", "value": "me@example.com"},
				{"name": "Subject", "value": "Hi " + id},
				{"name": "Message-ID", "value": "<orig-" + id + "@example.com>"},
			},
		},
	}
}

func labelsResponse() map[string]interface{} {
	return map[string]interface{}{"labels": []map[string]string{
		{"id": "INBOX", "name": "INBOX", "type": "system"},
		{"id": "UNREAD", "name": "UNREAD", "type": "system"},
		{"id": "Label_1", "name": "Work", "type": "user"},
	}}
}

func TestGmailGetSimple(t *testing.T) {
	f, srv := newFake(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		switch r.URL.Path {
		case "/gmail/v1/users/me/messages/abc":
			writeJSON(w, metadataMessage("abc"))
		case "/gmail/v1/users/me/labels":
			writeJSON(w, labelsResponse())
		default:
			http.NotFound(w, r)
		}
	})
	out, err := NewGmailNode().Execute(nil, gmailParams(srv.URL, map[string]interface{}{
		"operation": "get", "messageId": "abc",
	}))
	require.NoError(t, err)
	require.Len(t, out, 1)
	j := out[0].JSON
	assert.Equal(t, "abc", j["id"])
	assert.Equal(t, "Ada <ada@example.com>", j["From"])
	assert.Equal(t, "Hi abc", j["Subject"])
	assert.Equal(t, "Hello there", j["snippet"])
	assert.NotContains(t, j, "labelIds")
	assert.Equal(t, []interface{}{
		map[string]interface{}{"id": "INBOX", "name": "INBOX"},
		map[string]interface{}{"id": "UNREAD", "name": "UNREAD"},
	}, j["labels"])
	assert.NotContains(t, j["payload"], "headers")
	assert.Contains(t, f.requests[0].Query, "format=metadata")
	assert.Contains(t, f.requests[0].Query, "metadataHeaders=Subject")
}

const sampleRaw = "From: Ada <ada@example.com>\r\nTo: me@example.com\r\nSubject: Report\r\nMessage-ID: <r1@example.com>\r\nDate: Mon, 02 Jan 2023 15:04:05 +0000\r\nMIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=XYZ\r\n\r\n--XYZ\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nSee attached.\r\n--XYZ\r\nContent-Type: text/csv\r\nContent-Disposition: attachment; filename=data.csv\r\n\r\na,b\r\n--XYZ--\r\n"

func TestGmailGetAllRaw(t *testing.T) {
	f, srv := newFake(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		switch r.URL.Path {
		case "/gmail/v1/users/me/messages":
			writeJSON(w, map[string]interface{}{"messages": []map[string]string{{"id": "m1"}, {"id": "m2"}, {"id": "m3"}}})
		case "/gmail/v1/users/me/messages/m1", "/gmail/v1/users/me/messages/m2":
			writeJSON(w, map[string]interface{}{
				"id": strings.TrimPrefix(r.URL.Path, "/gmail/v1/users/me/messages/"), "threadId": "t", "labelIds": []string{"INBOX"},
				"raw": base64.RawURLEncoding.EncodeToString([]byte(sampleRaw)),
			})
		default:
			http.NotFound(w, r)
		}
	})
	out, err := NewGmailNode().Execute(nil, gmailParams(srv.URL, map[string]interface{}{
		"operation": "getAll", "limit": float64(2), "simple": false,
		"filters": map[string]interface{}{"readStatus": "unread", "sender": "ada@example.com", "labelIds": []interface{}{"INBOX"}},
		"options": map[string]interface{}{"downloadAttachments": true},
	}))
	require.NoError(t, err)
	require.Len(t, out, 2)
	list := f.requests[0]
	assert.Contains(t, list.Query, "maxResults=2")
	assert.Contains(t, list.Query, "labelIds=INBOX")
	assert.Contains(t, list.Query, "q=from%3Aada%40example.com+is%3Aunread")
	j := out[0].JSON
	assert.Equal(t, "m1", j["id"])
	assert.Equal(t, "Report", j["subject"])
	assert.Equal(t, "See attached.", strings.TrimSpace(j["text"].(string)))
	assert.Equal(t, false, j["html"])
	assert.Equal(t, "<r1@example.com>", j["messageId"])
	from := j["from"].(map[string]interface{})
	assert.Equal(t, `"Ada" <ada@example.com>`, from["text"])
	require.Contains(t, out[0].Binary, "attachment_0")
	assert.Equal(t, "data.csv", out[0].Binary["attachment_0"].FileName)
	assert.Contains(t, f.requests[1].Query, "format=raw")
}

func TestGmailReply(t *testing.T) {
	f, srv := newFake(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		switch r.URL.Path {
		case "/gmail/v1/users/me/messages/abc":
			writeJSON(w, metadataMessage("abc"))
		case "/gmail/v1/users/me/profile":
			writeJSON(w, map[string]interface{}{"emailAddress": "me@example.com"})
		case "/gmail/v1/users/me/messages/send":
			writeJSON(w, map[string]interface{}{"id": "r1", "threadId": "thr-abc", "labelIds": []string{"SENT"}})
		default:
			http.NotFound(w, r)
		}
	})
	out, err := NewGmailNode().Execute(nil, gmailParams(srv.URL, map[string]interface{}{
		"operation": "reply", "messageId": "abc", "emailType": "text", "message": "Thanks!",
	}))
	require.NoError(t, err)
	assert.Equal(t, "r1", out[0].JSON["id"])
	send := f.requests[len(f.requests)-1]
	req, raw := decodeRaw(t, send.Body)
	assert.Equal(t, "thr-abc", req["threadId"])
	assert.Contains(t, raw, "To: Ada <ada@example.com>\r\n")
	assert.Contains(t, raw, "In-Reply-To: <orig-abc@example.com>\r\n")
	assert.Contains(t, raw, "References: <orig-abc@example.com>\r\n")
	assert.Contains(t, raw, "Subject: Hi abc\r\n")
}

func TestGmailDeleteLabelsDraft(t *testing.T) {
	f, srv := newFake(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		switch {
		case r.Method == "DELETE":
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/gmail/v1/users/me/labels":
			writeJSON(w, labelsResponse())
		case r.URL.Path == "/gmail/v1/users/me/drafts":
			writeJSON(w, map[string]interface{}{"id": "d1", "message": map[string]interface{}{"id": "m9", "threadId": "t9", "labelIds": []string{"DRAFT"}}})
		default:
			http.NotFound(w, r)
		}
	})
	n := NewGmailNode()
	out, err := n.Execute(nil, gmailParams(srv.URL, map[string]interface{}{"operation": "delete", "messageId": "x1"}))
	require.NoError(t, err)
	assert.Equal(t, map[string]interface{}{"success": true}, out[0].JSON)
	assert.Equal(t, "/gmail/v1/users/me/messages/x1", f.requests[0].Path)

	out, err = n.Execute(nil, gmailParams(srv.URL, map[string]interface{}{"resource": "label", "operation": "getAll", "limit": float64(2)}))
	require.NoError(t, err)
	require.Len(t, out, 2)
	assert.Equal(t, "INBOX", out[0].JSON["id"])

	out, err = n.Execute(nil, gmailParams(srv.URL, map[string]interface{}{
		"resource": "draft", "operation": "create", "subject": "Draft", "message": "body text",
		"options": map[string]interface{}{"sendTo": "ada@example.com", "threadId": "t9"},
	}))
	require.NoError(t, err)
	assert.Equal(t, "d1", out[0].JSON["id"])
	var body map[string]interface{}
	require.NoError(t, json.Unmarshal(f.requests[len(f.requests)-1].Body, &body))
	msg := body["message"].(map[string]interface{})
	assert.Equal(t, "t9", msg["threadId"])
	raw, _ := base64.RawURLEncoding.DecodeString(msg["raw"].(string))
	assert.Contains(t, string(raw), "Content-Type: text/plain")
	assert.Contains(t, string(raw), "To: ada@example.com")
}

func TestGmailErrors(t *testing.T) {
	_, err := NewGmailNode().Execute(nil, map[string]interface{}{"operation": "get"})
	assert.ErrorContains(t, err, "access token")

	_, srv := newFake(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"code":401}}`))
	})
	_, err = NewGmailNode().Execute(nil, gmailParams(srv.URL, map[string]interface{}{"operation": "get", "messageId": "a"}))
	assert.ErrorContains(t, err, "401")
}

func TestOAuthToken(t *testing.T) {
	tok, err := OAuthToken(map[string]string{"accessToken": "a"})
	require.NoError(t, err)
	assert.Equal(t, "a", tok)
	tok, err = OAuthToken(map[string]string{"oauthTokenData": "map[access_token:b expires_in:3599]"})
	require.NoError(t, err)
	assert.Equal(t, "b", tok)
	_, err = OAuthToken(map[string]string{"clientId": "x"})
	assert.Error(t, err)
}

func TestRLValue(t *testing.T) {
	assert.Equal(t, "abc", RLValue("abc", nil))
	assert.Equal(t, "xyz", RLValue(map[string]interface{}{"__rl": true, "value": "xyz", "mode": "id"}, driveIDFromURL))
	assert.Equal(t, "1AbC-d_9", RLValue(map[string]interface{}{"__rl": true, "value": "https://drive.google.com/file/d/1AbC-d_9/view?usp=sharing", "mode": "url"}, driveIDFromURL))
	assert.Equal(t, "F0lder", RLValue(map[string]interface{}{"__rl": true, "value": "https://drive.google.com/drive/folders/F0lder", "mode": "url"}, driveIDFromURL))
}
