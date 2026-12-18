package google

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
	"github.com/neul-labs/m9m/internal/nodes/email"
)

const (
	gmailBaseURLEnv     = "M9M_GMAIL_BASE_URL"
	gmailDefaultBaseURL = "https://gmail.googleapis.com"
	gmailNodeName       = "Gmail"
)

var gmailSimpleHeaders = []string{"From", "To", "Cc", "Bcc", "Subject"}

// GmailNode implements n8n-nodes-base.gmail (typeVersion 2 and 2.1).
type GmailNode struct {
	*base.BaseNode
	httpClient *http.Client
}

// NewGmailNode creates a Gmail node.
func NewGmailNode() *GmailNode {
	return &GmailNode{
		BaseNode: base.NewBaseNode(base.NodeDescription{
			Name:        gmailNodeName,
			Description: "Send, read and manage Gmail messages, labels and drafts",
			Category:    "communication",
		}),
		httpClient: newHTTPClient(),
	}
}

// Execute runs the node once per input item.
func (n *GmailNode) Execute(items []model.DataItem, params map[string]interface{}) ([]model.DataItem, error) {
	return n.ExecuteWithContext(context.Background(), items, params)
}

// ExecuteWithContext runs the node once per input item.
func (n *GmailNode) ExecuteWithContext(ctx context.Context, items []model.DataItem, params map[string]interface{}) ([]model.DataItem, error) {
	cred := base.Credential(params, "gmailOAuth2", "gmailOAuth2Api")
	token, err := OAuthToken(cred)
	if err != nil {
		return nil, fmt.Errorf("gmail: %w", err)
	}
	r := &gmailRun{c: &apiClient{
		http:    n.httpClient,
		baseURL: base.ServiceBaseURL(cred, gmailBaseURLEnv, gmailDefaultBaseURL),
		token:   token,
		ctx:     ctx,
	}}
	if len(items) == 0 {
		items = []model.DataItem{{JSON: map[string]interface{}{}}}
	}
	var out []model.DataItem
	for i := range items {
		p, err := base.ResolveItemParams(params, gmailNodeName, items, i)
		if err != nil {
			return nil, fmt.Errorf("gmail: item %d: %w", i, err)
		}
		res, err := r.item(p, items[i])
		if err != nil {
			return nil, fmt.Errorf("gmail: item %d: %w", i, err)
		}
		out = append(out, pair(res, i)...)
	}
	return out, nil
}

// pair sets pairedItem on outputs that came from input item i.
func pair(items []model.DataItem, i int) []model.DataItem {
	for j := range items {
		if items[j].PairedItem == nil {
			items[j].PairedItem = map[string]interface{}{"item": i}
		}
	}
	return items
}

type gmailRun struct {
	c       *apiClient
	labels  []interface{}
	profile string
}

func jsonItem(m map[string]interface{}) model.DataItem {
	return model.DataItem{JSON: m}
}

func (r *gmailRun) item(p map[string]interface{}, item model.DataItem) ([]model.DataItem, error) {
	resource := str(p["resource"])
	if resource == "" {
		resource = "message"
	}
	op := str(p["operation"])
	switch resource {
	case "message":
		if op == "" {
			op = "send"
		}
		return r.message(op, p, item)
	case "label":
		if op == "" {
			op = "getAll"
		}
		return r.label(op, p)
	case "draft":
		if op == "" {
			op = "create"
		}
		return r.draft(op, p, item)
	}
	return nil, fmt.Errorf("unsupported resource %q", resource)
}

func (r *gmailRun) message(op string, p map[string]interface{}, item model.DataItem) ([]model.DataItem, error) {
	opts := mapParam(p["options"])
	switch op {
	case "send":
		m, err := r.compose(p, opts, item, "html")
		if err != nil {
			return nil, err
		}
		m.To = emailList(p["sendTo"])
		if m.To == "" {
			return nil, fmt.Errorf("sendTo is required")
		}
		if name := str(opts["senderName"]); name != "" {
			addr, err := r.me()
			if err != nil {
				return nil, err
			}
			m.From = fmt.Sprintf("%s <%s>", name, addr)
		}
		m.ReplyTo = emailList(opts["replyTo"])
		res, err := r.c.json("POST", "/gmail/v1/users/me/messages/send", nil, map[string]interface{}{"raw": m.Raw()})
		if err != nil {
			return nil, err
		}
		return []model.DataItem{jsonItem(res)}, nil

	case "reply":
		return r.reply(p, opts, item)

	case "get":
		id := str(p["messageId"])
		if id == "" {
			return nil, fmt.Errorf("messageId is required")
		}
		it, err := r.fetchMessage(id, boolParam(p["simple"], true), opts)
		if err != nil {
			return nil, err
		}
		return []model.DataItem{it}, nil

	case "getAll":
		return r.getAll(p, opts)

	case "delete":
		id := str(p["messageId"])
		if _, err := r.c.json("DELETE", "/gmail/v1/users/me/messages/"+url.PathEscape(id), nil, nil); err != nil {
			return nil, err
		}
		return []model.DataItem{jsonItem(map[string]interface{}{"success": true})}, nil

	case "markAsRead", "markAsUnread", "addLabels", "removeLabels":
		id := str(p["messageId"])
		body := map[string]interface{}{}
		switch op {
		case "markAsRead":
			body["removeLabelIds"] = []string{"UNREAD"}
		case "markAsUnread":
			body["addLabelIds"] = []string{"UNREAD"}
		case "addLabels":
			body["addLabelIds"] = stringList(p["labelIds"])
		case "removeLabels":
			body["removeLabelIds"] = stringList(p["labelIds"])
		}
		res, err := r.c.json("POST", "/gmail/v1/users/me/messages/"+url.PathEscape(id)+"/modify", nil, body)
		if err != nil {
			return nil, err
		}
		return []model.DataItem{jsonItem(res)}, nil
	}
	return nil, fmt.Errorf("unsupported message operation %q", op)
}

// compose builds the shared parts of an outgoing message: subject, body,
// cc/bcc and attachments. emailType defaults to defaultType (n8n 2.1
// defaults to html for send/reply; n8n 2.0 exports always carry the field
// because its default was text).
func (r *gmailRun) compose(p, opts map[string]interface{}, item model.DataItem, defaultType string) (*outgoingMail, error) {
	m := &outgoingMail{
		Subject: str(p["subject"]),
		Cc:      emailList(opts["ccList"]),
		Bcc:     emailList(opts["bccList"]),
	}
	emailType := str(p["emailType"])
	if emailType == "" {
		emailType = defaultType
	}
	if emailType == "html" {
		m.HTML = str(p["message"])
	} else {
		m.Text = str(p["message"])
	}
	atts, err := binaryAttachments(opts["attachmentsUi"], item)
	if err != nil {
		return nil, err
	}
	m.Attachments = atts
	return m, nil
}

// binaryAttachments reads options.attachmentsUi.attachmentsBinary[].property
// (each a comma-separated list of binary property names).
func binaryAttachments(ui interface{}, item model.DataItem) ([]mailAttachment, error) {
	var props []string
	switch v := mapParam(ui)["attachmentsBinary"].(type) {
	case []interface{}:
		for _, e := range v {
			props = append(props, stringList(mapParam(e)["property"])...)
		}
	case map[string]interface{}:
		props = stringList(v["property"])
	}
	var out []mailAttachment
	for _, prop := range props {
		bin, ok := item.Binary[prop]
		if !ok {
			return nil, fmt.Errorf("binary property %q does not exist on the input item", prop)
		}
		data, err := base64.StdEncoding.DecodeString(bin.Data)
		if err != nil {
			return nil, fmt.Errorf("binary property %q: %w", prop, err)
		}
		out = append(out, mailAttachment{FileName: bin.FileName, MimeType: bin.MimeType, Content: data})
	}
	return out, nil
}

// emailList normalises n8n's comma-separated address inputs.
func emailList(v interface{}) string {
	return strings.Join(stringList(v), ", ")
}

func (r *gmailRun) me() (string, error) {
	if r.profile != "" {
		return r.profile, nil
	}
	res, err := r.c.json("GET", "/gmail/v1/users/me/profile", nil, nil)
	if err != nil {
		return "", err
	}
	r.profile = str(res["emailAddress"])
	return r.profile, nil
}

func headerValue(headers []interface{}, name string) string {
	for _, h := range headers {
		hm := mapParam(h)
		if strings.EqualFold(str(hm["name"]), name) {
			return str(hm["value"])
		}
	}
	return ""
}

// reply follows n8n's replyToEmail: fetch the original's metadata, reply in
// its thread to the sender (and the other To recipients unless
// replyToSenderOnly), with In-Reply-To/References set to its Message-ID.
func (r *gmailRun) reply(p, opts map[string]interface{}, item model.DataItem) ([]model.DataItem, error) {
	id := str(p["messageId"])
	if id == "" {
		return nil, fmt.Errorf("messageId is required")
	}
	orig, err := r.c.json("GET", "/gmail/v1/users/me/messages/"+url.PathEscape(id), url.Values{"format": {"metadata"}}, nil)
	if err != nil {
		return nil, err
	}
	headers, _ := mapParam(orig["payload"])["headers"].([]interface{})
	me, err := r.me()
	if err != nil {
		return nil, err
	}
	m, err := r.compose(p, opts, item, "html")
	if err != nil {
		return nil, err
	}
	m.Subject = headerValue(headers, "subject")
	msgID := headerValue(headers, "message-id")
	m.InReplyTo, m.References = msgID, msgID

	var to []string
	if from := headerValue(headers, "from"); from != "" {
		if strings.Contains(from, "<") {
			to = append(to, from)
		} else {
			to = append(to, "<"+from+">")
		}
	}
	if !boolParam(opts["replyToSenderOnly"], false) {
		for _, addr := range strings.Split(headerValue(headers, "to"), ",") {
			addr = strings.TrimSpace(addr)
			if addr != "" && (me == "" || !strings.Contains(addr, me)) {
				to = append(to, addr)
			}
		}
	}
	m.To = strings.Join(to, ", ")
	if name := str(opts["senderName"]); name != "" {
		m.From = fmt.Sprintf("%s <%s>", name, me)
	}
	body := map[string]interface{}{"raw": m.Raw(), "threadId": str(orig["threadId"])}
	res, err := r.c.json("POST", "/gmail/v1/users/me/messages/send", nil, body)
	if err != nil {
		return nil, err
	}
	return []model.DataItem{jsonItem(res)}, nil
}

func messageQuery(simple bool) url.Values {
	qs := url.Values{}
	if simple {
		qs.Set("format", "metadata")
		qs["metadataHeaders"] = gmailSimpleHeaders
	} else {
		qs.Set("format", "raw")
	}
	return qs
}

func attachmentPrefix(opts map[string]interface{}) string {
	if prefix := str(opts["dataPropertyAttachmentsPrefixName"]); prefix != "" {
		return prefix
	}
	return "attachment_"
}

func (r *gmailRun) fetchMessage(id string, simple bool, opts map[string]interface{}) (model.DataItem, error) {
	res, err := r.c.json("GET", "/gmail/v1/users/me/messages/"+url.PathEscape(id), messageQuery(simple), nil)
	if err != nil {
		return model.DataItem{}, err
	}
	if simple {
		return r.simplify(res)
	}
	return parseRawGmail(res, attachmentPrefix(opts), boolParam(opts["downloadAttachments"], false))
}

// simplify is n8n's simplifyOutput: labelIds become labels [{id, name}] and
// the payload headers become top-level keys (From, To, Subject...).
func (r *gmailRun) simplify(msg map[string]interface{}) (model.DataItem, error) {
	if ids, ok := msg["labelIds"].([]interface{}); ok {
		if r.labels == nil {
			res, err := r.c.json("GET", "/gmail/v1/users/me/labels", nil, nil)
			if err != nil {
				return model.DataItem{}, err
			}
			r.labels, _ = res["labels"].([]interface{})
			if r.labels == nil {
				r.labels = []interface{}{}
			}
		}
		want := map[string]bool{}
		for _, id := range ids {
			want[str(id)] = true
		}
		labels := []interface{}{}
		for _, l := range r.labels {
			lm := mapParam(l)
			if want[str(lm["id"])] {
				labels = append(labels, map[string]interface{}{"id": lm["id"], "name": lm["name"]})
			}
		}
		msg["labels"] = labels
		delete(msg, "labelIds")
	}
	if payload, ok := msg["payload"].(map[string]interface{}); ok {
		if headers, ok := payload["headers"].([]interface{}); ok {
			for _, h := range headers {
				hm := mapParam(h)
				msg[str(hm["name"])] = hm["value"]
			}
			delete(payload, "headers")
		}
	}
	return jsonItem(msg), nil
}

// parseRawGmail is n8n's parseRawEmail for a format=raw message: the
// mailparser fields plus id, threadId, labelIds and sizeEstimate.
// Attachments become binary properties when withAttachments is set.
func parseRawGmail(msg map[string]interface{}, prefix string, withAttachments bool) (model.DataItem, error) {
	raw, err := base64.URLEncoding.DecodeString(padBase64(str(msg["raw"])))
	if err != nil {
		return model.DataItem{}, fmt.Errorf("decode raw message: %w", err)
	}
	parsed, err := email.ParseRawEmail(raw)
	if err != nil {
		return model.DataItem{}, err
	}
	j := map[string]interface{}{
		"id":           msg["id"],
		"threadId":     msg["threadId"],
		"labelIds":     msg["labelIds"],
		"sizeEstimate": msg["sizeEstimate"],
	}
	for k, v := range parsed.JSON {
		j[k] = v
	}
	it := jsonItem(j)
	if withAttachments {
		it.Binary = parsed.BinaryAttachments(prefix)
	}
	return it, nil
}

func padBase64(s string) string {
	s = strings.TrimRight(s, "=")
	if m := len(s) % 4; m != 0 {
		s += strings.Repeat("=", 4-m)
	}
	return s
}

// gmailQuery is n8n's prepareQuery for message getAll filters.
func gmailQuery(filters map[string]interface{}) url.Values {
	qs := url.Values{}
	var q []string
	if s := str(filters["q"]); s != "" {
		q = append(q, s)
	}
	if s := str(filters["sender"]); s != "" {
		q = append(q, "from:"+s)
	}
	if s := str(filters["readStatus"]); s == "unread" || s == "read" {
		q = append(q, "is:"+s)
	}
	for _, f := range []struct{ key, op string }{{"receivedAfter", "after"}, {"receivedBefore", "before"}} {
		if s := str(filters[f.key]); s != "" {
			if t, err := parseTime(s); err == nil {
				q = append(q, fmt.Sprintf("%s:%d", f.op, t.Unix()))
			}
		}
	}
	if len(q) > 0 {
		qs.Set("q", strings.Join(q, " "))
	}
	if ids := stringList(filters["labelIds"]); len(ids) > 0 {
		qs["labelIds"] = ids
	}
	if boolParam(filters["includeSpamTrash"], false) {
		qs.Set("includeSpamTrash", "true")
	}
	return qs
}

func parseTime(s string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("unrecognised date %q", s)
}

func (r *gmailRun) getAll(p, opts map[string]interface{}) ([]model.DataItem, error) {
	qs := gmailQuery(mapParam(p["filters"]))
	returnAll := boolParam(p["returnAll"], false)
	limit := intParam(p["limit"], 50)
	var ids []string
	for {
		if !returnAll {
			qs.Set("maxResults", fmt.Sprint(limit-len(ids)))
		}
		res, err := r.c.json("GET", "/gmail/v1/users/me/messages", qs, nil)
		if err != nil {
			return nil, err
		}
		msgs, _ := res["messages"].([]interface{})
		for _, m := range msgs {
			ids = append(ids, str(mapParam(m)["id"]))
		}
		next := str(res["nextPageToken"])
		if next == "" || (!returnAll && len(ids) >= limit) {
			break
		}
		qs.Set("pageToken", next)
	}
	if !returnAll && len(ids) > limit {
		ids = ids[:limit]
	}
	simple := boolParam(p["simple"], true)
	out := make([]model.DataItem, 0, len(ids))
	for _, id := range ids {
		it, err := r.fetchMessage(id, simple, opts)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, nil
}

func (r *gmailRun) label(op string, p map[string]interface{}) ([]model.DataItem, error) {
	switch op {
	case "getAll":
		res, err := r.c.json("GET", "/gmail/v1/users/me/labels", nil, nil)
		if err != nil {
			return nil, err
		}
		labels, _ := res["labels"].([]interface{})
		if !boolParam(p["returnAll"], false) {
			if limit := intParam(p["limit"], 50); len(labels) > limit {
				labels = labels[:limit]
			}
		}
		out := make([]model.DataItem, 0, len(labels))
		for _, l := range labels {
			out = append(out, jsonItem(mapParam(l)))
		}
		return out, nil
	case "get":
		res, err := r.c.json("GET", "/gmail/v1/users/me/labels/"+url.PathEscape(str(p["labelId"])), nil, nil)
		if err != nil {
			return nil, err
		}
		return []model.DataItem{jsonItem(res)}, nil
	case "create":
		opts := mapParam(p["options"])
		body := map[string]interface{}{
			"name":                  str(p["name"]),
			"labelListVisibility":   "labelShow",
			"messageListVisibility": "show",
		}
		if v := str(opts["labelListVisibility"]); v != "" {
			body["labelListVisibility"] = v
		}
		if v := str(opts["messageListVisibility"]); v != "" {
			body["messageListVisibility"] = v
		}
		res, err := r.c.json("POST", "/gmail/v1/users/me/labels", nil, body)
		if err != nil {
			return nil, err
		}
		return []model.DataItem{jsonItem(res)}, nil
	case "delete":
		if _, err := r.c.json("DELETE", "/gmail/v1/users/me/labels/"+url.PathEscape(str(p["labelId"])), nil, nil); err != nil {
			return nil, err
		}
		return []model.DataItem{jsonItem(map[string]interface{}{"success": true})}, nil
	}
	return nil, fmt.Errorf("unsupported label operation %q", op)
}

func (r *gmailRun) draft(op string, p map[string]interface{}, item model.DataItem) ([]model.DataItem, error) {
	opts := mapParam(p["options"])
	switch op {
	case "create":
		m, err := r.compose(p, opts, item, "text")
		if err != nil {
			return nil, err
		}
		m.To = emailList(opts["sendTo"])
		m.ReplyTo = emailList(opts["replyTo"])
		m.From = str(opts["fromAlias"])
		message := map[string]interface{}{"raw": m.Raw()}
		if t := str(opts["threadId"]); t != "" {
			message["threadId"] = t
		}
		res, err := r.c.json("POST", "/gmail/v1/users/me/drafts", nil, map[string]interface{}{"message": message})
		if err != nil {
			return nil, err
		}
		return []model.DataItem{jsonItem(res)}, nil
	case "get":
		res, err := r.c.json("GET", "/gmail/v1/users/me/drafts/"+url.PathEscape(str(p["messageId"])), url.Values{"format": {"raw"}}, nil)
		if err != nil {
			return nil, err
		}
		msg := mapParam(res["message"])
		it, err := parseRawGmail(msg, attachmentPrefix(opts), boolParam(opts["downloadAttachments"], false))
		if err != nil {
			return nil, err
		}
		it.JSON["messageId"] = msg["id"]
		it.JSON["id"] = res["id"]
		return []model.DataItem{it}, nil
	case "delete":
		if _, err := r.c.json("DELETE", "/gmail/v1/users/me/drafts/"+url.PathEscape(str(p["messageId"])), nil, nil); err != nil {
			return nil, err
		}
		return []model.DataItem{jsonItem(map[string]interface{}{"success": true})}, nil
	}
	return nil, fmt.Errorf("unsupported draft operation %q", op)
}

// ResolvesOwnExpressions tells the engine to pass raw parameters: the node
// resolves n8n expressions itself, once per input item.
func (n *GmailNode) ResolvesOwnExpressions() bool { return true }
