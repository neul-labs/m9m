package email

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"html"
	"io"
	"math"
	"mime"
	"path/filepath"
	"strings"
	"time"

	_ "github.com/emersion/go-message/charset" // non-UTF-8 charsets
	"github.com/emersion/go-message/mail"

	"github.com/neul-labs/m9m/internal/model"
)

// ParsedEmail is a MIME message split into the pieces n8n's email nodes
// output.
type ParsedEmail struct {
	// JSON is the message in the shape of mailparser's simpleParser, as
	// n8n's IMAP (format "resolved") and Gmail (simple=false) nodes output
	// it: headers (lowercase name -> full header line), html (or false),
	// text, textAsHtml, subject, date, from/to/cc/bcc/replyTo address
	// objects, messageId, inReplyTo, references.
	JSON map[string]interface{}
	// Headers holds each header's first value, keyed by lowercase name.
	Headers map[string]string
	// Text and HTML are the decoded text/plain and text/html bodies.
	Text, HTML string
	// Attachments in message order.
	Attachments []Attachment
}

// Attachment is one attachment of a parsed message.
type Attachment struct {
	FileName    string
	ContentType string
	Content     []byte
}

// ParseRawEmail parses an RFC 5322 message.
func ParseRawEmail(raw []byte) (*ParsedEmail, error) {
	r, err := mail.CreateReader(bytes.NewReader(raw))
	if err != nil && r == nil {
		return nil, fmt.Errorf("parse email: %w", err)
	}
	defer r.Close()

	p := &ParsedEmail{JSON: map[string]interface{}{}, Headers: map[string]string{}}
	headerLines := map[string]interface{}{}
	fields := r.Header.Fields()
	for fields.Next() {
		key := strings.ToLower(fields.Key())
		headerLines[key] = fields.Key() + ": " + fields.Value()
		if _, seen := p.Headers[key]; !seen {
			p.Headers[key] = fields.Value()
		}
	}

	for {
		part, err := r.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			// Keep what was parsed: a broken trailing part should not lose
			// the message.
			break
		}
		body, _ := io.ReadAll(part.Body)
		switch h := part.Header.(type) {
		case *mail.InlineHeader:
			ct, ctParams, _ := h.ContentType()
			switch {
			case ct == "text/plain" || ct == "":
				p.Text = joinBody(p.Text, string(body))
			case ct == "text/html":
				p.HTML = joinBody(p.HTML, string(body))
			default:
				name := ctParams["name"]
				p.Attachments = append(p.Attachments, Attachment{FileName: name, ContentType: ct, Content: body})
			}
		case *mail.AttachmentHeader:
			name, _ := h.Filename()
			ct, _, _ := h.ContentType()
			if ct == "" {
				ct = "application/octet-stream"
			}
			p.Attachments = append(p.Attachments, Attachment{FileName: name, ContentType: ct, Content: body})
		}
	}

	j := p.JSON
	j["headers"] = headerLines
	if p.HTML != "" {
		j["html"] = p.HTML
	} else {
		j["html"] = false
	}
	j["text"] = p.Text
	j["textAsHtml"] = textToHTML(p.Text)
	if s, err := r.Header.Subject(); err == nil && r.Header.Has("Subject") {
		j["subject"] = s
	}
	if d, err := r.Header.Date(); err == nil && r.Header.Has("Date") {
		j["date"] = d.UTC().Format(time.RFC3339Nano)
	}
	for key, out := range map[string]string{"From": "from", "To": "to", "Cc": "cc", "Bcc": "bcc", "Reply-To": "replyTo"} {
		if !r.Header.Has(key) {
			continue
		}
		if addrs, err := r.Header.AddressList(key); err == nil && len(addrs) > 0 {
			j[out] = AddressObject(addrs)
		}
	}
	if v := r.Header.Get("Message-Id"); v != "" {
		j["messageId"] = strings.TrimSpace(v)
	}
	if v := r.Header.Get("In-Reply-To"); v != "" {
		j["inReplyTo"] = strings.TrimSpace(v)
	}
	if v := r.Header.Get("References"); v != "" {
		refs := strings.Fields(v)
		if len(refs) == 1 {
			j["references"] = refs[0]
		} else {
			list := make([]interface{}, len(refs))
			for i, ref := range refs {
				list[i] = ref
			}
			j["references"] = list
		}
	}
	return p, nil
}

// BinaryAttachments returns the attachments as n8n binary properties named
// prefix0, prefix1, ... (n8n's default prefix is "attachment_"). It returns
// nil when there are none.
func (p *ParsedEmail) BinaryAttachments(prefix string) map[string]model.BinaryData {
	if len(p.Attachments) == 0 {
		return nil
	}
	if prefix == "" {
		prefix = "attachment_"
	}
	out := make(map[string]model.BinaryData, len(p.Attachments))
	for i, a := range p.Attachments {
		out[fmt.Sprintf("%s%d", prefix, i)] = NewBinaryData(a.Content, a.FileName, a.ContentType)
	}
	return out
}

// AddressObject renders addresses like mailparser's address objects:
// {value: [{address, name}], text, html}.
func AddressObject(addrs []*mail.Address) map[string]interface{} {
	values := make([]interface{}, 0, len(addrs))
	texts := make([]string, 0, len(addrs))
	htmls := make([]string, 0, len(addrs))
	for _, a := range addrs {
		values = append(values, map[string]interface{}{"address": a.Address, "name": a.Name})
		link := fmt.Sprintf(`<a href="mailto:%s" class="mp_address_email">%s</a>`, html.EscapeString(a.Address), html.EscapeString(a.Address))
		if a.Name != "" {
			texts = append(texts, fmt.Sprintf("%q <%s>", a.Name, a.Address))
			htmls = append(htmls, fmt.Sprintf(`<span class="mp_address_group"><span class="mp_address_name">%s</span> &lt;%s&gt;</span>`, html.EscapeString(a.Name), link))
		} else {
			texts = append(texts, a.Address)
			htmls = append(htmls, fmt.Sprintf(`<span class="mp_address_group">%s</span>`, link))
		}
	}
	return map[string]interface{}{
		"value": values,
		"text":  strings.Join(texts, ", "),
		"html":  strings.Join(htmls, ", "),
	}
}

// NewBinaryData builds an n8n binary property from raw bytes.
func NewBinaryData(content []byte, fileName, mimeType string) model.BinaryData {
	if mimeType == "" {
		mimeType = mime.TypeByExtension(filepath.Ext(fileName))
		if mimeType == "" {
			mimeType = "application/octet-stream"
		}
	}
	if i := strings.Index(mimeType, ";"); i >= 0 {
		mimeType = strings.TrimSpace(mimeType[:i])
	}
	ext := strings.TrimPrefix(filepath.Ext(fileName), ".")
	if ext == "" {
		if exts, _ := mime.ExtensionsByType(mimeType); len(exts) > 0 {
			ext = strings.TrimPrefix(exts[0], ".")
		}
	}
	return model.BinaryData{
		Data:          base64.StdEncoding.EncodeToString(content),
		MimeType:      mimeType,
		FileName:      fileName,
		FileSize:      PrettyBytes(len(content)),
		FileExtension: ext,
	}
}

// PrettyBytes formats a size the way n8n's binary metadata does
// ("12 B", "1.5 kB", "2.31 MB").
func PrettyBytes(n int) string {
	if n < 1000 {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"kB", "MB", "GB", "TB"}
	v := float64(n)
	u := -1
	for v >= 1000 && u < len(units)-1 {
		v /= 1000
		u++
	}
	v = math.Round(v*100) / 100
	return fmt.Sprintf("%s %s", strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", v), "0"), "."), units[u])
}

func joinBody(a, b string) string {
	if a == "" {
		return b
	}
	return a + "\n" + b
}

// textToHTML is a small version of mailparser's textAsHtml: escape, one
// <p> per paragraph, <br/> for line breaks.
func textToHTML(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.TrimRight(text, "\n")
	if text == "" {
		return ""
	}
	var paras []string
	for _, p := range strings.Split(text, "\n\n") {
		p = strings.Trim(p, "\n")
		if p == "" {
			continue
		}
		paras = append(paras, "<p>"+strings.ReplaceAll(html.EscapeString(p), "\n", "<br/>")+"</p>")
	}
	return strings.Join(paras, "")
}
