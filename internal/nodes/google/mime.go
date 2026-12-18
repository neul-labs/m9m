package google

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/textproto"
	"strings"
	"time"
)

// mailAttachment is one file attached to an outgoing message.
type mailAttachment struct {
	FileName string
	MimeType string
	Content  []byte
}

// outgoingMail is an RFC 2822 message built the way n8n's MailComposer use
// does for the Gmail node. Empty headers are left out.
type outgoingMail struct {
	From, To, Cc, Bcc, ReplyTo string
	Subject                    string
	InReplyTo, References      string
	Text, HTML                 string
	Attachments                []mailAttachment
	Date                       time.Time
}

func encodeHeader(s string) string {
	return mime.QEncoding.Encode("utf-8", s)
}

// encodeAddressList encodes the display names of a comma-separated address
// list that holds non-ASCII text, leaving the addresses as they are.
func encodeAddressList(s string) string {
	if isASCII(s) {
		return s
	}
	parts := strings.Split(s, ",")
	for i, p := range parts {
		p = strings.TrimSpace(p)
		if lt := strings.LastIndex(p, "<"); lt > 0 {
			name := strings.Trim(strings.TrimSpace(p[:lt]), `"`)
			p = encodeHeader(name) + " " + p[lt:]
		}
		parts[i] = p
	}
	return strings.Join(parts, ", ")
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func qpEncode(s string) []byte {
	var b bytes.Buffer
	w := quotedprintable.NewWriter(&b)
	_, _ = w.Write([]byte(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\n", "\r\n")))
	_ = w.Close()
	return b.Bytes()
}

func writeBase64Lines(b *bytes.Buffer, data []byte) {
	enc := base64.StdEncoding.EncodeToString(data)
	for len(enc) > 76 {
		b.WriteString(enc[:76] + "\r\n")
		enc = enc[76:]
	}
	b.WriteString(enc + "\r\n")
}

// Bytes renders the message.
func (m *outgoingMail) Bytes() []byte {
	var b bytes.Buffer
	h := func(k, v string) {
		if v != "" {
			b.WriteString(k + ": " + v + "\r\n")
		}
	}
	h("From", encodeAddressList(m.From))
	h("To", encodeAddressList(m.To))
	h("Cc", encodeAddressList(m.Cc))
	h("Bcc", encodeAddressList(m.Bcc))
	h("Reply-To", encodeAddressList(m.ReplyTo))
	h("Subject", encodeHeader(m.Subject))
	h("In-Reply-To", m.InReplyTo)
	h("References", m.References)
	date := m.Date
	if date.IsZero() {
		date = time.Now()
	}
	h("Date", date.Format(time.RFC1123Z))
	h("MIME-Version", "1.0")

	bodyType, body := "text/plain", m.Text
	if m.HTML != "" {
		bodyType, body = "text/html", m.HTML
	}

	if len(m.Attachments) == 0 {
		h("Content-Type", bodyType+"; charset=utf-8")
		h("Content-Transfer-Encoding", "quoted-printable")
		b.WriteString("\r\n")
		b.Write(qpEncode(body))
		return b.Bytes()
	}

	var parts bytes.Buffer
	mw := multipart.NewWriter(&parts)
	h("Content-Type", fmt.Sprintf("multipart/mixed; boundary=%q", mw.Boundary()))
	b.WriteString("\r\n")

	ph := textproto.MIMEHeader{}
	ph.Set("Content-Type", bodyType+"; charset=utf-8")
	ph.Set("Content-Transfer-Encoding", "quoted-printable")
	pw, _ := mw.CreatePart(ph)
	_, _ = pw.Write(qpEncode(body))

	for _, a := range m.Attachments {
		ct := a.MimeType
		if ct == "" {
			ct = "application/octet-stream"
		}
		ah := textproto.MIMEHeader{}
		ah.Set("Content-Type", mime.FormatMediaType(ct, map[string]string{"name": a.FileName}))
		ah.Set("Content-Transfer-Encoding", "base64")
		ah.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": a.FileName}))
		aw, _ := mw.CreatePart(ah)
		var enc bytes.Buffer
		writeBase64Lines(&enc, a.Content)
		_, _ = aw.Write(enc.Bytes())
	}
	_ = mw.Close()
	b.Write(parts.Bytes())
	return b.Bytes()
}

// Raw returns the message as Gmail's "raw" field wants it: base64url
// without padding.
func (m *outgoingMail) Raw() string {
	return base64.RawURLEncoding.EncodeToString(m.Bytes())
}
