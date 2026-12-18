package nodes

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-imap/backend/memory"
	imapserver "github.com/emersion/go-imap/server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/credentials"
	"github.com/neul-labs/m9m/internal/engine"
	"github.com/neul-labs/m9m/internal/model"
)

// serviceCred is a credential the golden exports reference by id.
type serviceCred struct {
	id, name, typ string
	data          map[string]interface{}
}

// runServiceWorkflow runs an n8n export on an engine with every node
// registered and a credential manager holding creds, so credentials reach
// the nodes through the real injection path.
func runServiceWorkflow(t *testing.T, name string, input []model.DataItem, creds ...serviceCred) []model.DataItem {
	t.Helper()
	t.Setenv("M9M_DEV_MODE", "true")
	t.Setenv("N8N_ENCRYPTION_SALT", "00112233445566778899aabbccddeeff")
	t.Setenv("M9M_DATA_DIR", t.TempDir())
	cm, err := credentials.NewCredentialManager()
	require.NoError(t, err)
	for _, c := range creds {
		require.NoError(t, cm.StoreCredentialFromWorkflow(map[string]interface{}{
			"id": c.id, "name": c.name, "type": c.typ, "data": c.data,
		}))
	}
	eng := engine.NewWorkflowEngine()
	eng.SetCredentialManager(cm)
	RegisterAll(eng)
	res, err := eng.ExecuteWorkflow(loadWorkflow(t, goldenPath(name)), input)
	require.NoError(t, err)
	require.NoError(t, res.Error)
	return res.Data
}

// apiCall is one request seen by a fake service API.
type apiCall struct {
	Method, Path, Query, Auth, ContentType string
	Body                                   []byte
}

func (c apiCall) json(t *testing.T) map[string]interface{} {
	t.Helper()
	var m map[string]interface{}
	require.NoError(t, json.Unmarshal(c.Body, &m))
	return m
}

type fakeService struct {
	mu    sync.Mutex
	calls []apiCall
}

func (f *fakeService) all() []apiCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]apiCall(nil), f.calls...)
}

func newFakeService(t *testing.T, h func(r *http.Request, body []byte) interface{}) (*fakeService, string) {
	f := &fakeService{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.calls = append(f.calls, apiCall{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("Authorization"), r.Header.Get("Content-Type"), body})
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(h(r, body))
	}))
	t.Cleanup(srv.Close)
	return f, srv.URL
}

// telegramService fakes the Bot API: each call returns a message in chat
// 42 with an increasing message_id, echoing the text.
func telegramService(t *testing.T) (*fakeService, string) {
	var mu sync.Mutex
	next := 100
	return newFakeService(t, func(r *http.Request, body []byte) interface{} {
		mu.Lock()
		defer mu.Unlock()
		next++
		var req map[string]interface{}
		_ = json.Unmarshal(body, &req)
		return map[string]interface{}{"ok": true, "result": map[string]interface{}{
			"message_id": next,
			"chat":       map[string]interface{}{"id": 42, "type": "private"},
			"date":       1700000000,
			"text":       req["text"],
		}}
	})
}

func telegramCred(baseURL string) serviceCred {
	return serviceCred{"TelegramCred01", "Telegram account", "telegramApi", map[string]interface{}{"accessToken": "123:ABC", "baseUrl": baseURL}}
}

func TestN8nServiceGmail(t *testing.T) {
	f, url := newFakeService(t, func(r *http.Request, body []byte) interface{} {
		switch {
		case r.URL.Path == "/gmail/v1/users/me/messages/send":
			return map[string]interface{}{"id": "18c0ffee", "threadId": "18c0ffee", "labelIds": []string{"SENT"}}
		case r.URL.Path == "/gmail/v1/users/me/labels":
			return map[string]interface{}{"labels": []map[string]string{{"id": "SENT", "name": "SENT", "type": "system"}, {"id": "INBOX", "name": "INBOX", "type": "system"}}}
		case strings.HasPrefix(r.URL.Path, "/gmail/v1/users/me/messages/"):
			return map[string]interface{}{
				"id": "18c0ffee", "threadId": "18c0ffee", "labelIds": []string{"SENT"}, "snippet": "Hi Ada, Your account is ready.",
				"sizeEstimate": 512, "historyId": "4242", "internalDate": "1700000000000",
				"payload": map[string]interface{}{"partId": "", "mimeType": "text/plain", "headers": []map[string]string{
					{"name": "From", "value": "me@example.com"}, {"name": "To", "value": "ada@example.com"},
					{"name": "Cc", "value": "team@example.com"}, {"name": "Subject", "value": "Welcome aboard, Ada!"},
				}},
			}
		}
		return map[string]interface{}{}
	})
	out := runServiceWorkflow(t, "gmail",
		[]model.DataItem{{JSON: map[string]interface{}{"name": "Ada", "email": "ada@example.com"}}},
		serviceCred{"GmailCred00001", "Gmail account", "gmailOAuth2", map[string]interface{}{
			"oauthTokenData": `{"access_token":"ya29.golden","token_type":"Bearer"}`, "baseUrl": url,
		}})

	require.Len(t, out, 1)
	j := out[0].JSON
	assert.Equal(t, "18c0ffee", j["id"])
	assert.Equal(t, "Welcome aboard, Ada!", j["Subject"])
	assert.Equal(t, "ada@example.com", j["To"])
	assert.Equal(t, []interface{}{map[string]interface{}{"id": "SENT", "name": "SENT"}}, j["labels"])

	calls := f.all()
	require.Len(t, calls, 3)
	send := calls[0]
	assert.Equal(t, "POST", send.Method)
	assert.Equal(t, "/gmail/v1/users/me/messages/send", send.Path)
	assert.Equal(t, "Bearer ya29.golden", send.Auth)
	raw, err := base64.RawURLEncoding.DecodeString(send.json(t)["raw"].(string))
	require.NoError(t, err)
	assert.Contains(t, string(raw), "To: ada@example.com\r\n")
	assert.Contains(t, string(raw), "Cc: team@example.com\r\n")
	assert.Contains(t, string(raw), "Subject: Welcome aboard, Ada!\r\n")
	assert.Contains(t, string(raw), "Hi Ada,")
	assert.Equal(t, "/gmail/v1/users/me/messages/18c0ffee", calls[1].Path)
	assert.Contains(t, calls[1].Query, "format=metadata")
}

func TestN8nServiceGoogleDrive(t *testing.T) {
	f, url := newFakeService(t, func(r *http.Request, body []byte) interface{} {
		if strings.HasSuffix(r.URL.Path, "/permissions") {
			return map[string]interface{}{"kind": "drive#permission", "id": "0123perm", "type": "user", "role": "reader"}
		}
		return map[string]interface{}{"kind": "drive#file", "id": "1UpL0aDeD", "name": "report-2024-05.csv", "mimeType": "text/csv"}
	})
	in := []model.DataItem{{
		JSON: map[string]interface{}{"month": "2024-05"},
		Binary: map[string]model.BinaryData{"data": {
			Data: base64.StdEncoding.EncodeToString([]byte("region,total\neu,10\n")), MimeType: "text/csv", FileName: "export.csv",
		}},
	}}
	out := runServiceWorkflow(t, "googleDrive", in,
		serviceCred{"DriveCred00001", "Google Drive account", "googleDriveOAuth2Api", map[string]interface{}{"accessToken": "drive-golden", "baseUrl": url}})

	require.Len(t, out, 1)
	assert.Equal(t, map[string]interface{}{"kind": "drive#permission", "id": "0123perm", "type": "user", "role": "reader"}, out[0].JSON)

	calls := f.all()
	require.Len(t, calls, 2)
	up := calls[0]
	assert.Equal(t, "/upload/drive/v3/files", up.Path)
	assert.Equal(t, "Bearer drive-golden", up.Auth)
	_, params, err := mime.ParseMediaType(up.ContentType)
	require.NoError(t, err)
	part, err := multipart.NewReader(bytes.NewReader(up.Body), params["boundary"]).NextPart()
	require.NoError(t, err)
	var meta map[string]interface{}
	require.NoError(t, json.NewDecoder(part).Decode(&meta))
	assert.Equal(t, "report-2024-05.csv", meta["name"])
	assert.Equal(t, []interface{}{"1FoLdErReP0rTs"}, meta["parents"])

	share := calls[1]
	assert.Equal(t, "POST", share.Method)
	assert.Equal(t, "/drive/v3/files/1UpL0aDeD/permissions", share.Path)
	assert.Contains(t, share.Query, "emailMessage=Report+report-2024-05.csv+is+ready")
	assert.Equal(t, map[string]interface{}{"role": "reader", "type": "user", "emailAddress": "boss@example.com"}, share.json(t))
}

func TestN8nServiceTelegram(t *testing.T) {
	f, url := telegramService(t)
	out := runServiceWorkflow(t, "telegram",
		[]model.DataItem{
			{JSON: map[string]interface{}{"chatId": "42", "orderId": "A-1", "total": 99.5}},
			{JSON: map[string]interface{}{"chatId": "42", "orderId": "B-2", "total": 12}},
		},
		telegramCred(url))

	require.Len(t, out, 2)
	assert.Equal(t, true, out[0].JSON["ok"])
	assert.Equal(t, "Order confirmed ✅", out[1].JSON["result"].(map[string]interface{})["text"])

	calls := f.all()
	require.Len(t, calls, 4)
	assert.Equal(t, "/bot123:ABC/sendMessage", calls[0].Path)
	// "99.5" matches n8n's URL regex (\S+\.\S+), so link previews stay on,
	// as in n8n.
	assert.Equal(t, map[string]interface{}{
		"chat_id": "42", "text": "New order <b>A-1</b>: 99.5 EUR", "parse_mode": "HTML",
	}, calls[0].json(t))
	assert.Equal(t, "/bot123:ABC/editMessageText", calls[2].Path)
	assert.Equal(t, map[string]interface{}{"chat_id": "42", "message_id": "101", "text": "Order confirmed ✅"}, calls[2].json(t))
	assert.Equal(t, "102", calls[3].json(t)["message_id"])
}

func airtableService(t *testing.T) (*fakeService, string) {
	return newFakeService(t, func(r *http.Request, body []byte) interface{} {
		var req map[string]interface{}
		_ = json.Unmarshal(body, &req)
		if strings.HasSuffix(r.URL.Path, "/listRecords") {
			return map[string]interface{}{"records": []interface{}{map[string]interface{}{
				"id": "recFOUND", "createdTime": "2024-05-01T10:00:00.000Z",
				"fields": map[string]interface{}{"Name": "Ada", "Email": "ada@example.com"},
			}}}
		}
		return map[string]interface{}{"id": "recNEW", "createdTime": "2024-05-01T10:00:00.000Z", "fields": req["fields"]}
	})
}

func airtableCred(url string) serviceCred {
	return serviceCred{"AirtableCred01", "Airtable Personal Access Token account", "airtableTokenApi", map[string]interface{}{"accessToken": "patGOLDEN", "baseUrl": url}}
}

func TestN8nServiceAirtable(t *testing.T) {
	f, url := airtableService(t)
	out := runServiceWorkflow(t, "airtable",
		[]model.DataItem{{JSON: map[string]interface{}{"name": "Ada", "email": "ADA@example.com", "score": 9}}},
		airtableCred(url))

	require.Len(t, out, 1)
	assert.Equal(t, map[string]interface{}{"id": "recFOUND", "createdTime": "2024-05-01T10:00:00.000Z", "Name": "Ada", "Email": "ada@example.com"}, out[0].JSON)

	calls := f.all()
	require.Len(t, calls, 2)
	create := calls[0]
	assert.Equal(t, "POST", create.Method)
	assert.Equal(t, "/v0/appCRM12345/tblContacts01", create.Path)
	assert.Equal(t, "Bearer patGOLDEN", create.Auth)
	assert.Equal(t, map[string]interface{}{"typecast": true, "fields": map[string]interface{}{"Name": "Ada", "Email": "ada@example.com", "Score": float64(9)}}, create.json(t))
	search := calls[1]
	assert.Equal(t, "/v0/appCRM12345/tblContacts01/listRecords", search.Path)
	assert.Equal(t, map[string]interface{}{"filterByFormula": "{Email} = 'ada@example.com'", "maxRecords": float64(5), "fields": []interface{}{"Name", "Email"}}, search.json(t))
}

func TestN8nServiceEmailReadImap(t *testing.T) {
	be := memory.New()
	u, err := be.Login(nil, "username", "password")
	require.NoError(t, err)
	mbox, err := u.GetMailbox("INBOX")
	require.NoError(t, err)
	msg := "From: Ada <ada@example.com>\r\nTo: me@example.com\r\nSubject: Quarterly numbers\r\nDate: Mon, 02 Jan 2023 15:04:05 +0000\r\nContent-Type: text/plain\r\n\r\nSee the sheet."
	require.NoError(t, mbox.CreateMessage(nil, time.Now(), bytes.NewBufferString(msg)))
	srv := imapserver.New(be)
	srv.AllowInsecureAuth = true
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })

	f, url := telegramService(t)
	imapCred := serviceCred{"ImapCred000001", "IMAP account", "imap", map[string]interface{}{
		"host": "127.0.0.1", "port": strconv.Itoa(l.Addr().(*net.TCPAddr).Port),
		"user": "username", "password": "password", "secure": "false",
	}}
	out := runServiceWorkflow(t, "emailReadImap", nil, imapCred, telegramCred(url))

	require.Len(t, out, 1)
	calls := f.all()
	require.Len(t, calls, 1)
	assert.Equal(t, "New mail from Ada <ada@example.com>: Quarterly numbers", calls[0].json(t)["text"])
	assert.Equal(t, "-1001234567890", calls[0].json(t)["chat_id"])

	// The message was marked read: a second run finds nothing new and the
	// Telegram node does not run.
	out = runServiceWorkflow(t, "emailReadImap", nil, imapCred, telegramCred(url))
	assert.Empty(t, out)
	assert.Len(t, f.all(), 1)
}

func TestN8nServiceFormTrigger(t *testing.T) {
	f, url := airtableService(t)
	in := []model.DataItem{{JSON: map[string]interface{}{
		"headers":    map[string]interface{}{"content-type": "multipart/form-data"},
		"params":     map[string]interface{}{},
		"query":      map[string]interface{}{},
		"body":       map[string]interface{}{"field-0": " Grace ", "field-1": "grace@example.com", "field-2": "250"},
		"method":     "POST",
		"webhookUrl": "http://localhost:5678/form/d4e5f6a7-4444-4555-8666-777788889999",
	}}}
	out := runServiceWorkflow(t, "formTrigger", in, airtableCred(url))

	require.Len(t, out, 1)
	assert.Equal(t, "recNEW", out[0].JSON["id"])
	calls := f.all()
	require.Len(t, calls, 1)
	assert.Equal(t, "/v0/appCRM12345/tblLeads0001", calls[0].Path)
	assert.Equal(t, map[string]interface{}{
		"Name": "Grace", "Email": "grace@example.com", "Size": float64(250), "Source": "production form",
	}, calls[0].json(t)["fields"])
}

func TestN8nServiceChatTrigger(t *testing.T) {
	f, url := telegramService(t)
	in := []model.DataItem{{JSON: map[string]interface{}{
		"headers": map[string]interface{}{"content-type": "application/json"},
		"body":    map[string]interface{}{"sessionId": "sess-1", "action": "sendMessage", "chatInput": "What's the weather?"},
		"method":  "POST",
	}}}
	out := runServiceWorkflow(t, "chatTrigger", in, telegramCred(url))

	require.Len(t, out, 1)
	calls := f.all()
	require.Len(t, calls, 1)
	assert.Equal(t, "[sess-1] What's the weather?", calls[0].json(t)["text"])
}
