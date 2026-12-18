package messaging

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/model"
)

type tgRequest struct {
	Path, ContentType string
	Body              []byte
	Form              map[string]string
	File              []byte
	FileName          string
}

func telegramFake(t *testing.T, result interface{}) (*[]tgRequest, *httptest.Server) {
	var reqs []tgRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := tgRequest{Path: r.URL.Path, ContentType: r.Header.Get("Content-Type"), Form: map[string]string{}}
		if r.Header.Get("Content-Type") == "application/json" {
			rec.Body, _ = io.ReadAll(r.Body)
		} else {
			require.NoError(t, r.ParseMultipartForm(1<<20))
			for k, v := range r.MultipartForm.Value {
				rec.Form[k] = v[0]
			}
			for _, fhs := range r.MultipartForm.File {
				f, _ := fhs[0].Open()
				rec.File, _ = io.ReadAll(f)
				rec.FileName = fhs[0].Filename
			}
		}
		reqs = append(reqs, rec)
		if r.URL.Path == "/botbad/sendMessage" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "result": result})
	}))
	t.Cleanup(srv.Close)
	return &reqs, srv
}

func tgParams(srvURL string, extra map[string]interface{}) map[string]interface{} {
	p := map[string]interface{}{"telegramApi_accessToken": "123:ABC", "telegramApi_baseUrl": srvURL}
	for k, v := range extra {
		p[k] = v
	}
	return p
}

func TestTelegramSendMessage(t *testing.T) {
	reqs, srv := telegramFake(t, map[string]interface{}{"message_id": float64(7), "text": "Hi Ada"})
	items := []model.DataItem{{JSON: map[string]interface{}{"chat": "42", "name": "Ada"}}}
	out, err := NewTelegramNode().Execute(items, tgParams(srv.URL, map[string]interface{}{
		"chatId": "={{ $json.chat }}",
		"text":   "=Hi {{ $json.name }}",
		"additionalFields": map[string]interface{}{
			"parse_mode": "HTML", "disable_notification": true, "appendAttribution": false,
		},
		"replyMarkup": "inlineKeyboard",
		"inlineKeyboard": map[string]interface{}{"rows": []interface{}{
			map[string]interface{}{"row": map[string]interface{}{"buttons": []interface{}{
				map[string]interface{}{"text": "Open", "additionalFields": map[string]interface{}{"url": "https://example.com"}},
			}}},
		}},
	}))
	require.NoError(t, err)
	require.Len(t, out, 1)
	assert.Equal(t, true, out[0].JSON["ok"])
	assert.Equal(t, float64(7), out[0].JSON["result"].(map[string]interface{})["message_id"])

	req := (*reqs)[0]
	assert.Equal(t, "/bot123:ABC/sendMessage", req.Path)
	assert.JSONEq(t, `{
		"chat_id":"42","text":"Hi Ada","parse_mode":"HTML","disable_notification":true,
		"disable_web_page_preview":true,
		"reply_markup":{"inline_keyboard":[[{"text":"Open","url":"https://example.com"}]]}
	}`, string(req.Body))
}

func TestTelegramSendPhotoBinary(t *testing.T) {
	reqs, srv := telegramFake(t, map[string]interface{}{"message_id": float64(8)})
	items := []model.DataItem{{
		JSON: map[string]interface{}{},
		Binary: map[string]model.BinaryData{"img": {
			Data: base64.StdEncoding.EncodeToString([]byte("PNGDATA")), MimeType: "image/png", FileName: "cat.png",
		}},
	}}
	_, err := NewTelegramNode().Execute(items, tgParams(srv.URL, map[string]interface{}{
		"operation": "sendPhoto", "chatId": "42", "binaryData": true, "binaryPropertyName": "img",
		"additionalFields": map[string]interface{}{"caption": "a cat"},
	}))
	require.NoError(t, err)
	req := (*reqs)[0]
	assert.Equal(t, "/bot123:ABC/sendPhoto", req.Path)
	assert.Equal(t, "42", req.Form["chat_id"])
	assert.Equal(t, "a cat", req.Form["caption"])
	assert.Equal(t, "PNGDATA", string(req.File))
	assert.Equal(t, "cat.png", req.FileName)
}

func TestTelegramOtherOperations(t *testing.T) {
	reqs, srv := telegramFake(t, true)
	n := NewTelegramNode()
	cases := []struct {
		params map[string]interface{}
		path   string
		body   string
	}{
		{map[string]interface{}{"operation": "sendPhoto", "chatId": "1", "file": "https://example.com/a.png"}, "/bot123:ABC/sendPhoto", `{"chat_id":"1","photo":"https://example.com/a.png"}`},
		{map[string]interface{}{"operation": "editMessageText", "messageType": "message", "chatId": "1", "messageId": "5", "text": "edited"}, "/bot123:ABC/editMessageText", `{"chat_id":"1","message_id":"5","text":"edited"}`},
		{map[string]interface{}{"operation": "deleteMessage", "chatId": "1", "messageId": "5"}, "/bot123:ABC/deleteMessage", `{"chat_id":"1","message_id":"5"}`},
		{map[string]interface{}{"resource": "chat", "operation": "get", "chatId": "1"}, "/bot123:ABC/getChat", `{"chat_id":"1"}`},
	}
	for i, c := range cases {
		out, err := n.Execute(nil, tgParams(srv.URL, c.params))
		require.NoError(t, err)
		assert.Equal(t, map[string]interface{}{"ok": true, "result": true}, out[0].JSON)
		assert.Equal(t, c.path, (*reqs)[i].Path)
		assert.JSONEq(t, c.body, string((*reqs)[i].Body))
	}
}

func TestTelegramErrors(t *testing.T) {
	_, err := NewTelegramNode().Execute(nil, map[string]interface{}{"chatId": "1", "text": "x"})
	assert.ErrorContains(t, err, "accessToken")

	_, srv := telegramFake(t, nil)
	_, err = NewTelegramNode().Execute(nil, map[string]interface{}{
		"telegramApi_accessToken": "bad", "telegramApi_baseUrl": srv.URL, "chatId": "1", "text": "x",
	})
	assert.ErrorContains(t, err, "chat not found")
}
