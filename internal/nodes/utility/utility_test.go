package utility

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/model"
)

type m = map[string]interface{}

func one(j m) []model.DataItem { return []model.DataItem{{JSON: j}} }

func TestCryptoNode(t *testing.T) {
	c := NewCryptoNode()
	out, err := c.Execute(one(m{"pw": "hello"}), m{"action": "hash", "type": "SHA256", "value": "={{ $json.pw }}", "dataPropertyName": "digest"})
	require.NoError(t, err)
	assert.Equal(t, "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824", out[0].JSON["digest"])
	assert.Equal(t, "hello", out[0].JSON["pw"])

	out, err = c.Execute(one(m{}), m{"action": "hmac", "type": "SHA256", "value": "msg", "secret": "key", "encoding": "base64"})
	require.NoError(t, err)
	assert.Equal(t, "LZPLwb4We8sWN6SiPL/wGnh48MUO6DOVTqUiG7G4xig=", out[0].JSON["data"])

	out, err = c.Execute(one(m{}), m{"action": "hash", "type": "SHA3-256", "value": ""})
	require.NoError(t, err)
	assert.Equal(t, "a7ffc6f8bf1ed76651c14756a061d662f580ff4de43b49fa82d80a4b80f8434a", out[0].JSON["data"])

	out, err = c.Execute(one(m{}), m{"action": "generate", "encodingType": "uuid"})
	require.NoError(t, err)
	assert.Len(t, out[0].JSON["data"], 36)
	out, err = c.Execute(one(m{}), m{"action": "generate", "encodingType": "hex", "stringLength": float64(10)})
	require.NoError(t, err)
	assert.Len(t, out[0].JSON["data"], 10)

	bin := []model.DataItem{{JSON: m{}, Binary: map[string]model.BinaryData{"data": {Data: base64.StdEncoding.EncodeToString([]byte("hello"))}}}}
	out, err = c.Execute(bin, m{"action": "hash", "type": "MD5", "binaryData": true})
	require.NoError(t, err)
	assert.Equal(t, "5d41402abc4b2a76b9719d911017c592", out[0].JSON["data"])

	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	pemKey := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	out, err = c.Execute(one(m{}), m{"action": "sign", "algorithm": "RSA-SHA256", "privateKey": pemKey, "value": "data"})
	require.NoError(t, err)
	sig, _ := hex.DecodeString(out[0].JSON["data"].(string))
	d := sha256.Sum256([]byte("data"))
	assert.NoError(t, rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, d[:], sig))

	ek, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.MarshalPKCS8PrivateKey(ek)
	out, err = c.Execute(one(m{}), m{"action": "sign", "algorithm": "SHA256", "privateKey": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), "value": "data"})
	require.NoError(t, err)
	sig, _ = hex.DecodeString(out[0].JSON["data"].(string))
	assert.True(t, ecdsa.VerifyASN1(&ek.PublicKey, d[:], sig))

	_, err = c.Execute(one(m{}), m{"action": "hash", "type": "CRC"})
	assert.Error(t, err)
}

func TestCryptoRSAVerify(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	pemKey := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	out, err := NewCryptoNode().Execute(one(m{}), m{"action": "sign", "algorithm": "RSA-SHA256", "privateKey": pemKey, "value": "data", "encoding": "base64"})
	require.NoError(t, err)
	sig, _ := base64.StdEncoding.DecodeString(out[0].JSON["data"].(string))
	d := sha256.Sum256([]byte("data"))
	assert.NoError(t, rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, d[:], sig))
}

func TestXMLNode(t *testing.T) {
	x := NewXMLNode()
	src := `<?xml version="1.0"?><library id="L1"><book lang="en"><title>Go</title><year>2015</year></book><book lang="de"><title>Rust</title></book><note>hi</note></library>`
	out, err := x.Execute(one(m{"data": src}), m{"mode": "xmlToJson", "options": m{}})
	require.NoError(t, err)
	assert.Equal(t, m{"library": m{
		"id": "L1",
		"book": []interface{}{
			m{"lang": "en", "title": "Go", "year": "2015"},
			m{"lang": "de", "title": "Rust"},
		},
		"note": "hi",
	}}, out[0].JSON)

	out, err = x.Execute(one(m{"data": `<a x="1">t</a>`}), m{"mode": "xmlToJson", "options": m{"mergeAttrs": false}})
	require.NoError(t, err)
	assert.Equal(t, m{"a": m{"$": m{"x": "1"}, "_": "t"}}, out[0].JSON)

	out, err = x.Execute(one(m{"order": m{"$": m{"id": "7"}, "item": []interface{}{"a", "b&c"}, "total": 3.5}}), m{"mode": "jsonToxml", "options": m{}})
	require.NoError(t, err)
	assert.Equal(t, "<?xml version=\"1.0\" encoding=\"UTF-8\" standalone=\"yes\"?>\n<order id=\"7\">\n  <item>a</item>\n  <item>b&amp;c</item>\n  <total>3.5</total>\n</order>", out[0].JSON["data"])

	out, err = x.Execute(one(m{"a": 1.0, "b": "x"}), m{"mode": "jsonToxml", "options": m{"headless": true}})
	require.NoError(t, err)
	assert.Equal(t, "<root>\n  <a>1</a>\n  <b>x</b>\n</root>", out[0].JSON["data"])

	_, err = x.Execute(one(m{"data": "<a><b></a>"}), m{"mode": "xmlToJson"})
	_ = err
}

func TestMarkdownNode(t *testing.T) {
	md := NewMarkdownNode()
	out, err := md.Execute(one(m{"text": "World"}), m{"mode": "markdownToHtml", "markdown": "=# Hello {{ $json.text }}\n\n**bold** and [link](https://x.y)\n\n| a | b |\n|---|---|\n| 1 | 2 |", "destinationKey": "html", "options": m{}})
	require.NoError(t, err)
	h := out[0].JSON["html"].(string)
	assert.Contains(t, h, `<h1 id="helloworld">Hello World</h1>`)
	assert.Contains(t, h, `<strong>bold</strong>`)
	assert.Contains(t, h, `<table>`)

	out, err = md.Execute(one(m{}), m{"mode": "htmlToMarkdown", "html": `<h2>Title</h2><p>Some <strong>bold</strong> and <em>it</em> <a href="https://a.b">link</a>.</p><ul><li>one</li><li>two</li></ul><ol><li>x</li></ol><pre><code class="language-go">fmt.Println()</code></pre><blockquote><p>quote</p></blockquote><table><tr><th>a</th><th>b</th></tr><tr><td>1</td><td>2</td></tr></table>`})
	require.NoError(t, err)
	assert.Equal(t, "## Title\n\nSome **bold** and _it_ [link](https://a.b).\n\n* one\n* two\n\n1. x\n\n```go\nfmt.Println()\n```\n\n> quote\n\n| a | b |\n| --- | --- |\n| 1 | 2 |", out[0].JSON["data"])
}

func TestHTMLNode(t *testing.T) {
	h := NewHTMLNode()
	page := `<html><body><h1 class="t"> My
	  Title </h1><a class="l" href="/a">A</a><a class="l" href="/b">B</a><input id="q" value="v"/><div id="d"><p>keep</p><span class="ad">skip</span></div></body></html>`
	out, err := h.Execute(one(m{"data": page}), m{"operation": "extractHtmlContent", "extractionValues": m{"values": []interface{}{
		m{"key": "title", "cssSelector": "h1"},
		m{"key": "links", "cssSelector": "a.l", "returnValue": "attribute", "attribute": "href", "returnArray": true},
		m{"key": "q", "cssSelector": "#q", "returnValue": "value"},
		m{"key": "d", "cssSelector": "#d", "skipSelectors": ".ad"},
		m{"key": "inner", "cssSelector": "#d", "returnValue": "html"},
		m{"key": "missing", "cssSelector": ".nope"},
	}}, "options": m{}})
	require.NoError(t, err)
	assert.Equal(t, "My Title", out[0].JSON["title"])
	assert.Equal(t, []interface{}{"/a", "/b"}, out[0].JSON["links"])
	assert.Equal(t, "v", out[0].JSON["q"])
	assert.Equal(t, "keep", out[0].JSON["d"])
	assert.Equal(t, `<p>keep</p><span class="ad">skip</span>`, out[0].JSON["inner"])
	assert.Nil(t, out[0].JSON["missing"])

	out, err = h.Execute(one(m{"n": "Ada"}), m{"operation": "generateHtmlTemplate", "html": "=<p>Hi {{ $json.n }}</p>"})
	require.NoError(t, err)
	assert.Equal(t, m{"html": "<p>Hi Ada</p>"}, out[0].JSON)

	items := []model.DataItem{{JSON: m{"a": "1<", "b": 2.0}}, {JSON: m{"a": "x"}}}
	out, err = h.Execute(items, m{"operation": "convertToHtmlTable", "options": m{"capitalize": true, "tableAttributes": "border=\"1\""}})
	require.NoError(t, err)
	assert.Equal(t, `<table border="1"><thead><tr><th>A</th><th>B</th></tr></thead><tbody><tr><td>1&lt;</td><td>2</td></tr><tr><td>x</td><td></td></tr></tbody></table>`, out[0].JSON["table"])
}

func TestDateTimeNode(t *testing.T) {
	d := NewDateTimeNode()
	d.Now = func() time.Time { return time.Date(2024, 3, 10, 15, 4, 5, 0, time.UTC) }
	run := func(p m, j m) m {
		t.Helper()
		p["options"] = mergeOpts(p["options"], m{"timezone": "UTC"})
		out, err := d.Execute(one(j), p)
		require.NoError(t, err)
		return out[0].JSON
	}
	assert.Equal(t, m{"currentDate": "2024-03-10T15:04:05.000Z"}, run(m{"operation": "getCurrentDate"}, m{}))
	assert.Equal(t, m{"currentDate": "2024-03-10T00:00:00.000Z"}, run(m{"operation": "getCurrentDate", "includeTime": false}, m{}))
	assert.Equal(t, m{"newDate": "2024-04-30T10:00:00.000Z"}, run(m{"operation": "addToDate", "magnitude": "={{ $json.d }}", "timeUnit": "months", "duration": 1.0}, m{"d": "2024-03-31T10:00:00Z"}))
	assert.Equal(t, m{"newDate": "2024-03-30T10:00:00.000Z"}, run(m{"operation": "subtractFromDate", "magnitude": "2024-03-31T10:00:00Z", "timeUnit": "days", "duration": 1.0}, m{}))
	assert.Equal(t, m{"formattedDate": "2024-03-31"}, run(m{"operation": "formatDate", "date": "2024-03-31T10:00:00Z", "format": "yyyy-MM-dd"}, m{}))
	assert.Equal(t, m{"formattedDate": "Sunday, March 31 2024 10:00 AM"}, run(m{"operation": "formatDate", "date": "2024-03-31T10:00:00Z", "format": "custom", "customFormat": "EEEE, MMMM d yyyy hh:mm a"}, m{}))
	assert.Equal(t, m{"formattedDate": "1711879200"}, run(m{"operation": "formatDate", "date": "2024-03-31T10:00:00Z", "format": "X"}, m{}))
	assert.Equal(t, m{"roundedDate": "2024-03-01T00:00:00.000Z"}, run(m{"operation": "roundDate", "date": "2024-03-31T10:00:00Z", "mode": "roundDown", "toNearest": "month"}, m{}))
	assert.Equal(t, m{"roundedDate": "2024-03-31T11:00:00.000Z"}, run(m{"operation": "roundDate", "date": "2024-03-31T10:20:00Z", "mode": "roundUp", "to": "hour"}, m{}))
	assert.Equal(t, m{"timeDifference": m{"days": 2.0, "hours": 3.5}}, run(m{"operation": "getTimeBetweenDates", "startDate": "2024-03-01T00:00:00Z", "endDate": "2024-03-03T03:30:00Z", "units": []interface{}{"day", "hour"}}, m{}))
	assert.Equal(t, m{"timeDifference": "P2DT3.5H"}, run(m{"operation": "getTimeBetweenDates", "startDate": "2024-03-01T00:00:00Z", "endDate": "2024-03-03T03:30:00Z", "units": []interface{}{"day", "hour"}, "options": m{"isoString": true}}, m{}))
	assert.Equal(t, m{"datePart": 2024.0, "x": 1.0}, run(m{"operation": "extractDate", "date": "2024-03-31T10:00:00Z", "part": "year", "options": m{"includeInputFields": true}}, m{"x": 1.0}))

	_, err := d.Execute(one(m{}), m{"operation": "formatDate", "date": "not a date", "format": "yyyy"})
	assert.Error(t, err)

	loc, _ := time.LoadLocation("Europe/Berlin")
	tt, err := ParseDate("2024-07-01 12:00", loc)
	require.NoError(t, err)
	assert.Equal(t, "2024-07-01T12:00:00.000+02:00", ISO(tt))
}

func mergeOpts(a interface{}, b m) m {
	out := m{}
	for k, v := range b {
		out[k] = v
	}
	if am, ok := a.(m); ok {
		for k, v := range am {
			out[k] = v
		}
	}
	return out
}
