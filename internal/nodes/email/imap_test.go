package email

import (
	"bytes"
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/emersion/go-imap/backend/memory"
	"github.com/emersion/go-imap/server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const multipartMail = "From: Ada Lovelace <ada@example.com>\r\n" +
	"To: me@example.com\r\n" +
	"Cc: bob@example.com\r\n" +
	"Subject: Invoice 42\r\n" +
	"Date: Mon, 02 Jan 2023 15:04:05 +0000\r\n" +
	"Message-ID: <inv42@example.com>\r\n" +
	"X-Custom: yes\r\n" +
	"MIME-Version: 1.0\r\n" +
	"Content-Type: multipart/mixed; boundary=OUTER\r\n" +
	"\r\n" +
	"--OUTER\r\n" +
	"Content-Type: multipart/alternative; boundary=INNER\r\n" +
	"\r\n" +
	"--INNER\r\n" +
	"Content-Type: text/plain; charset=utf-8\r\n" +
	"\r\n" +
	"Please pay.\r\n" +
	"--INNER\r\n" +
	"Content-Type: text/html; charset=utf-8\r\n" +
	"\r\n" +
	"<p>Please pay.</p>\r\n" +
	"--INNER--\r\n" +
	"--OUTER\r\n" +
	"Content-Type: application/pdf\r\n" +
	"Content-Disposition: attachment; filename=invoice.pdf\r\n" +
	"Content-Transfer-Encoding: base64\r\n" +
	"\r\n" +
	"JVBERi0xLjQ=\r\n" +
	"--OUTER--\r\n"

const plainMail = "From: bob@example.com\r\n" +
	"To: me@example.com\r\n" +
	"Subject: Lunch?\r\n" +
	"Date: Tue, 03 Jan 2023 12:00:00 +0000\r\n" +
	"Content-Type: text/plain\r\n" +
	"\r\n" +
	"Noon at the usual place."

// startFakeIMAP runs an in-process IMAP server (plain TCP, user "username",
// password "password") holding the memory backend's one seen message plus
// the given unseen messages in INBOX.
func startFakeIMAP(t *testing.T, msgs ...string) (host string, port int) {
	t.Helper()
	be := memory.New()
	u, err := be.Login(nil, "username", "password")
	require.NoError(t, err)
	mbox, err := u.GetMailbox("INBOX")
	require.NoError(t, err)
	for _, m := range msgs {
		require.NoError(t, mbox.CreateMessage(nil, time.Now(), bytes.NewBufferString(m)))
	}
	s := server.New(be)
	s.AllowInsecureAuth = true
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	go func() { _ = s.Serve(l) }()
	t.Cleanup(func() { _ = s.Close() })
	addr := l.Addr().(*net.TCPAddr)
	return "127.0.0.1", addr.Port
}

func imapParams(host string, port int, extra map[string]interface{}) map[string]interface{} {
	p := map[string]interface{}{
		"imap_host": host, "imap_port": strconv.Itoa(port), "imap_user": "username",
		"imap_password": "password", "imap_secure": "false",
	}
	for k, v := range extra {
		p[k] = v
	}
	return p
}

func TestImapSimpleMarksRead(t *testing.T) {
	host, port := startFakeIMAP(t, multipartMail, plainMail)
	n := NewEmailReadImapNode()
	out, err := n.Execute(nil, imapParams(host, port, map[string]interface{}{"mailbox": "INBOX", "postProcessAction": "read", "format": "simple"}))
	require.NoError(t, err)
	require.Len(t, out, 2)

	j := out[0].JSON
	assert.Equal(t, "Ada Lovelace <ada@example.com>", j["from"])
	assert.Equal(t, "me@example.com", j["to"])
	assert.Equal(t, "bob@example.com", j["cc"])
	assert.Equal(t, "Invoice 42", j["subject"])
	assert.Equal(t, "Mon, 02 Jan 2023 15:04:05 +0000", j["date"])
	assert.Equal(t, "<p>Please pay.</p>", j["textHtml"])
	assert.Equal(t, "Please pay.", j["textPlain"])
	meta := j["metadata"].(map[string]interface{})
	assert.Equal(t, "yes", meta["x-custom"])
	assert.Equal(t, "<inv42@example.com>", meta["message-id"])
	assert.NotNil(t, j["attributes"].(map[string]interface{})["uid"])
	assert.Nil(t, out[0].Binary, "simple format downloads attachments only when asked")
	assert.Equal(t, "Noon at the usual place.", out[1].JSON["textPlain"])
	assert.NotContains(t, out[1].JSON, "textHtml")

	// They were marked read, so the next run finds nothing.
	out, err = n.Execute(nil, imapParams(host, port, nil))
	require.NoError(t, err)
	assert.Empty(t, out)
}

func TestImapResolvedNothingAndCustomSearch(t *testing.T) {
	host, port := startFakeIMAP(t, multipartMail, plainMail)
	n := NewEmailReadImapNode()
	out, err := n.Execute(nil, imapParams(host, port, map[string]interface{}{
		"format": "resolved", "postProcessAction": "nothing", "dataPropertyAttachmentsPrefixName": "file_",
	}))
	require.NoError(t, err)
	require.Len(t, out, 2)
	j := out[0].JSON
	assert.Equal(t, "Invoice 42", j["subject"])
	assert.Equal(t, "<p>Please pay.</p>", j["html"])
	assert.Equal(t, "2023-01-02T15:04:05Z", j["date"])
	from := j["from"].(map[string]interface{})
	assert.Equal(t, []interface{}{map[string]interface{}{"address": "ada@example.com", "name": "Ada Lovelace"}}, from["value"])
	assert.Equal(t, "Subject: Invoice 42", j["headers"].(map[string]interface{})["subject"])
	require.Contains(t, out[0].Binary, "file_0")
	assert.Equal(t, "invoice.pdf", out[0].Binary["file_0"].FileName)
	assert.Equal(t, "application/pdf", out[0].Binary["file_0"].MimeType)
	assert.Equal(t, "JVBERi0xLjQ=", out[0].Binary["file_0"].Data)

	// postProcessAction "nothing" leaves them unseen.
	out, err = n.Execute(nil, imapParams(host, port, map[string]interface{}{"postProcessAction": "nothing"}))
	require.NoError(t, err)
	assert.Len(t, out, 2)

	// Custom search: all messages from bob, including seen ones.
	out, err = n.Execute(nil, imapParams(host, port, map[string]interface{}{
		"postProcessAction": "nothing",
		"options":           map[string]interface{}{"customEmailConfig": `["ALL", ["FROM", "bob@example.com"]]`},
	}))
	require.NoError(t, err)
	require.Len(t, out, 1)
	assert.Equal(t, "Lunch?", out[0].JSON["subject"])

	out, err = n.Execute(nil, imapParams(host, port, map[string]interface{}{"format": "raw", "postProcessAction": "nothing"}))
	require.NoError(t, err)
	assert.NotEmpty(t, out[0].JSON["raw"])
}

func TestImapErrors(t *testing.T) {
	_, err := NewEmailReadImapNode().Execute(nil, map[string]interface{}{})
	assert.ErrorContains(t, err, "imap credential")

	host, port := startFakeIMAP(t)
	p := imapParams(host, port, nil)
	p["imap_password"] = "wrong"
	_, err = NewEmailReadImapNode().Execute(nil, p)
	assert.ErrorContains(t, err, "login")

	_, err = parseSearchCriteria(`["NOPE"]`)
	assert.Error(t, err)
}

func TestPrettyBytes(t *testing.T) {
	assert.Equal(t, "12 B", PrettyBytes(12))
	assert.Equal(t, "1.5 kB", PrettyBytes(1500))
	assert.Equal(t, "2.31 MB", PrettyBytes(2310000))
}
