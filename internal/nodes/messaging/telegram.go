package messaging

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

const (
	telegramBaseURLEnv     = "M9M_TELEGRAM_BASE_URL"
	telegramDefaultBaseURL = "https://api.telegram.org"
	telegramNodeName       = "Telegram"
)

// telegramMedia maps the media send operations to the Bot API method's
// file field.
var telegramMedia = map[string]string{
	"sendAnimation": "animation",
	"sendAudio":     "audio",
	"sendDocument":  "document",
	"sendPhoto":     "photo",
	"sendSticker":   "sticker",
	"sendVideo":     "video",
}

var telegramURLPattern = regexp.MustCompile(`(https?|ftp|file)://\S+|www\.\S+|\S+\.\S+`)

// TelegramNode implements n8n-nodes-base.telegram (typeVersion 1, 1.1, 1.2).
// Each operation calls one Bot API method and outputs the full API response
// ({ok, result}), as n8n does.
type TelegramNode struct {
	*base.BaseNode
	httpClient *http.Client
}

// NewTelegramNode creates a Telegram node.
func NewTelegramNode() *TelegramNode {
	return &TelegramNode{
		BaseNode: base.NewBaseNode(base.NodeDescription{
			Name:        telegramNodeName,
			Description: "Send and manage Telegram messages and chats through the Bot API",
			Category:    "communication",
		}),
		httpClient: &http.Client{Timeout: 60 * time.Second},
	}
}

// Execute runs the node once per input item.
func (n *TelegramNode) Execute(items []model.DataItem, params map[string]interface{}) ([]model.DataItem, error) {
	return n.ExecuteWithContext(context.Background(), items, params)
}

// ExecuteWithContext runs the node once per input item.
func (n *TelegramNode) ExecuteWithContext(ctx context.Context, items []model.DataItem, params map[string]interface{}) ([]model.DataItem, error) {
	cred := base.Credential(params, "telegramApi")
	token := ""
	if cred != nil {
		token = cred["accessToken"]
	}
	if token == "" {
		return nil, fmt.Errorf("telegram: telegramApi credential with accessToken is required")
	}
	apiBase := base.ServiceBaseURL(cred, telegramBaseURLEnv, telegramDefaultBaseURL) + "/bot" + token + "/"
	if len(items) == 0 {
		items = []model.DataItem{{JSON: map[string]interface{}{}}}
	}
	var out []model.DataItem
	for i := range items {
		p, err := base.ResolveItemParams(params, telegramNodeName, items, i)
		if err != nil {
			return nil, fmt.Errorf("telegram: item %d: %w", i, err)
		}
		method, body, file, err := telegramRequest(p, items[i])
		if err != nil {
			return nil, fmt.Errorf("telegram: item %d: %w", i, err)
		}
		res, err := n.call(ctx, apiBase+method, body, file)
		if err != nil {
			return nil, fmt.Errorf("telegram: item %d: %w", i, err)
		}
		out = append(out, model.DataItem{JSON: res, PairedItem: map[string]interface{}{"item": i}})
	}
	return out, nil
}

// telegramFile is a binary file to upload with multipart/form-data.
type telegramFile struct {
	field, fileName, mimeType string
	data                      []byte
}

func tgStr(v interface{}) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}

func tgBool(v interface{}) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		b, _ := strconv.ParseBool(t)
		return b
	}
	return false
}

func tgMap(v interface{}) map[string]interface{} {
	if m, ok := v.(map[string]interface{}); ok {
		return m
	}
	return map[string]interface{}{}
}

func tgList(v interface{}) []interface{} {
	switch t := v.(type) {
	case []interface{}:
		return t
	case map[string]interface{}:
		return []interface{}{t}
	}
	return nil
}

// telegramRequest maps resource/operation and parameters to a Bot API
// method and body.
func telegramRequest(p map[string]interface{}, item model.DataItem) (string, map[string]interface{}, *telegramFile, error) {
	resource := tgStr(p["resource"])
	if resource == "" {
		resource = "message"
	}
	op := tgStr(p["operation"])
	body := map[string]interface{}{}
	chatID := tgStr(p["chatId"])

	switch resource {
	case "chat":
		if op == "" {
			op = "get"
		}
		body["chat_id"] = chatID
		switch op {
		case "get":
			return "getChat", body, nil, nil
		case "administrators":
			return "getChatAdministrators", body, nil, nil
		case "member":
			body["user_id"] = tgStr(p["userId"])
			return "getChatMember", body, nil, nil
		case "leave":
			return "leaveChat", body, nil, nil
		case "setDescription":
			body["description"] = tgStr(p["description"])
			return "setChatDescription", body, nil, nil
		case "setTitle":
			body["title"] = tgStr(p["title"])
			return "setChatTitle", body, nil, nil
		}
	case "callback":
		if op == "" {
			op = "answerQuery"
		}
		if op == "answerQuery" {
			body["callback_query_id"] = tgStr(p["queryId"])
			for k, v := range tgMap(p["additionalFields"]) {
				body[k] = v
			}
			return "answerCallbackQuery", body, nil, nil
		}
	case "message":
		if op == "" {
			op = "sendMessage"
		}
		switch op {
		case "sendMessage":
			body["chat_id"] = chatID
			body["text"] = tgStr(p["text"])
			addTelegramFields(op, body, p)
			return "sendMessage", body, nil, nil
		case "editMessageText":
			if tgStr(p["messageType"]) == "inlineMessage" {
				body["inline_message_id"] = tgStr(p["inlineMessageId"])
			} else {
				body["chat_id"] = chatID
				body["message_id"] = tgStr(p["messageId"])
			}
			body["text"] = tgStr(p["text"])
			addTelegramFields(op, body, p)
			return "editMessageText", body, nil, nil
		case "deleteMessage":
			body["chat_id"] = chatID
			body["message_id"] = tgStr(p["messageId"])
			return "deleteMessage", body, nil, nil
		case "pinChatMessage":
			body["chat_id"] = chatID
			body["message_id"] = tgStr(p["messageId"])
			if v, ok := tgMap(p["additionalFields"])["disable_notification"]; ok {
				body["disable_notification"] = v
			}
			return "pinChatMessage", body, nil, nil
		case "unpinChatMessage":
			body["chat_id"] = chatID
			body["message_id"] = tgStr(p["messageId"])
			return "unpinChatMessage", body, nil, nil
		case "sendChatAction":
			body["chat_id"] = chatID
			body["action"] = tgStr(p["action"])
			return "sendChatAction", body, nil, nil
		case "sendLocation":
			body["chat_id"] = chatID
			body["latitude"] = p["latitude"]
			body["longitude"] = p["longitude"]
			addTelegramFields(op, body, p)
			return "sendLocation", body, nil, nil
		default:
			field, ok := telegramMedia[op]
			if !ok {
				break
			}
			body["chat_id"] = chatID
			addTelegramFields(op, body, p)
			if !tgBool(p["binaryData"]) {
				body[field] = tgStr(p["file"])
				return op, body, nil, nil
			}
			prop := tgStr(p["binaryPropertyName"])
			if prop == "" {
				prop = "data"
			}
			bin, ok := item.Binary[prop]
			if !ok {
				return "", nil, nil, fmt.Errorf("binary property %q does not exist on the input item", prop)
			}
			data, err := base64.StdEncoding.DecodeString(bin.Data)
			if err != nil {
				return "", nil, nil, fmt.Errorf("binary property %q: %w", prop, err)
			}
			name := bin.FileName
			if fn := tgStr(tgMap(p["additionalFields"])["fileName"]); fn != "" {
				name = fn
			}
			delete(body, "fileName")
			if name == "" {
				name = "file"
			}
			return op, body, &telegramFile{field: field, fileName: name, mimeType: bin.MimeType, data: data}, nil
		}
	}
	return "", nil, nil, fmt.Errorf("unsupported operation %q for resource %q", op, resource)
}

// addTelegramFields is n8n's addAdditionalFields: merge additionalFields
// into the body and build reply_markup. For sendMessage, link previews are
// disabled when the text holds no URL, as in n8n. m9m does not append n8n's
// attribution text (additionalFields.appendAttribution is ignored).
func addTelegramFields(op string, body, p map[string]interface{}) {
	fields := tgMap(p["additionalFields"])
	if op == "sendMessage" {
		if !telegramURLPattern.MatchString(tgStr(body["text"])) {
			body["disable_web_page_preview"] = true
		}
	}
	for k, v := range fields {
		if k == "appendAttribution" {
			continue
		}
		body[k] = v
	}
	if markup := telegramReplyMarkup(p); markup != nil {
		body["reply_markup"] = markup
	}
}

func telegramReplyMarkup(p map[string]interface{}) interface{} {
	switch tgStr(p["replyMarkup"]) {
	case "forceReply":
		return tgMap(p["forceReply"])
	case "replyKeyboardRemove":
		return tgMap(p["replyKeyboardRemove"])
	case "inlineKeyboard":
		return map[string]interface{}{"inline_keyboard": telegramKeyboard(tgMap(p["inlineKeyboard"]))}
	case "replyKeyboard":
		markup := map[string]interface{}{"keyboard": telegramKeyboard(tgMap(p["replyKeyboard"]))}
		for k, v := range tgMap(p["replyKeyboardOptions"]) {
			markup[k] = v
		}
		return markup
	}
	return nil
}

// telegramKeyboard turns n8n's {rows: [{row: {buttons: [{text,
// additionalFields}]}}]} into Telegram's array of button rows.
func telegramKeyboard(setting map[string]interface{}) []interface{} {
	keyboard := []interface{}{}
	for _, r := range tgList(setting["rows"]) {
		row := []interface{}{}
		for _, b := range tgList(tgMap(tgMap(r)["row"])["buttons"]) {
			button := map[string]interface{}{}
			for k, v := range tgMap(b) {
				if k == "additionalFields" {
					for ak, av := range tgMap(v) {
						button[ak] = av
					}
				} else {
					button[k] = v
				}
			}
			row = append(row, button)
		}
		keyboard = append(keyboard, row)
	}
	return keyboard
}

func (n *TelegramNode) call(ctx context.Context, endpoint string, body map[string]interface{}, file *telegramFile) (map[string]interface{}, error) {
	var (
		reader      io.Reader
		contentType string
	)
	if file == nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader, contentType = bytes.NewReader(data), "application/json"
	} else {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		for k, v := range body {
			var s string
			switch v.(type) {
			case map[string]interface{}, []interface{}:
				b, _ := json.Marshal(v)
				s = string(b)
			default:
				s = tgStr(v)
			}
			_ = mw.WriteField(k, s)
		}
		fw, err := mw.CreateFormFile(file.field, file.fileName)
		if err != nil {
			return nil, err
		}
		_, _ = fw.Write(file.data)
		_ = mw.Close()
		reader, contentType = &buf, mw.FormDataContentType()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", contentType)
	resp, err := n.httpClient.Do(req)
	if err != nil {
		return nil, redactToken(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	out := map[string]interface{}{}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("telegram returned status %d with a non-JSON body", resp.StatusCode)
	}
	if resp.StatusCode >= 300 || out["ok"] == false {
		return nil, fmt.Errorf("telegram returned status %d: %s", resp.StatusCode, tgStr(out["description"]))
	}
	return out, nil
}

var botTokenPattern = regexp.MustCompile(`/bot[^/]+/`)

// redactToken keeps the bot token out of transport errors, which quote the
// request URL.
func redactToken(err error) error {
	return fmt.Errorf("%s", botTokenPattern.ReplaceAllString(err.Error(), "/bot<token>/"))
}

// ResolvesOwnExpressions tells the engine to pass raw parameters: the node
// resolves n8n expressions itself, once per input item.
func (n *TelegramNode) ResolvesOwnExpressions() bool { return true }
