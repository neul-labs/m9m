package email

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-imap"
	"github.com/emersion/go-imap/client"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

const imapNodeName = "Email Trigger (IMAP)"

// imapTopLevelHeaders are the headers n8n's simple format puts at the top
// level of the output; every other header goes under metadata.
var imapTopLevelHeaders = map[string]bool{"cc": true, "date": true, "from": true, "subject": true, "to": true}

// EmailReadImapNode implements n8n-nodes-base.emailReadImap (typeVersion 2,
// 2.1). n8n runs it as a polling trigger; in m9m one execution connects,
// fetches the messages that match the search (UNSEEN by default), marks
// them read per postProcessAction and outputs one item per message.
type EmailReadImapNode struct {
	*base.BaseNode
	dialTimeout time.Duration
}

// NewEmailReadImapNode creates the IMAP email trigger node.
func NewEmailReadImapNode() *EmailReadImapNode {
	return &EmailReadImapNode{
		BaseNode: base.NewBaseNode(base.NodeDescription{
			Name:        imapNodeName,
			Description: "Read new emails from an IMAP mailbox",
			Category:    "Trigger",
		}),
		dialTimeout: 30 * time.Second,
	}
}

// Execute fetches new mail.
func (n *EmailReadImapNode) Execute(items []model.DataItem, params map[string]interface{}) ([]model.DataItem, error) {
	return n.ExecuteWithContext(context.Background(), items, params)
}

type imapConfig struct {
	host, user, password string
	port                 int
	secure, insecureTLS  bool
}

func imapStr(v interface{}) string {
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

func imapBool(v interface{}, def bool) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		if b, err := strconv.ParseBool(t); err == nil {
			return b
		}
	}
	return def
}

func imapCredential(params map[string]interface{}, opts map[string]interface{}) (*imapConfig, error) {
	cred := base.Credential(params, "imap")
	if cred == nil || cred["host"] == "" {
		return nil, fmt.Errorf("an imap credential with host, user and password is required")
	}
	cfg := &imapConfig{
		host:        cred["host"],
		user:        cred["user"],
		password:    cred["password"],
		port:        993,
		secure:      imapBool(cred["secure"], true),
		insecureTLS: imapBool(cred["allowUnauthorizedCerts"], false) || imapBool(opts["allowUnauthorizedCerts"], false),
	}
	if p := cred["port"]; p != "" {
		port, err := strconv.ParseFloat(p, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid imap port %q", p)
		}
		cfg.port = int(port)
	}
	return cfg, nil
}

// ExecuteWithContext fetches new mail.
func (n *EmailReadImapNode) ExecuteWithContext(ctx context.Context, items []model.DataItem, params map[string]interface{}) ([]model.DataItem, error) {
	p, err := base.ResolveItemParams(params, imapNodeName, items, 0)
	if err != nil {
		return nil, fmt.Errorf("imap: %w", err)
	}
	opts, _ := p["options"].(map[string]interface{})
	if opts == nil {
		opts = map[string]interface{}{}
	}
	cfg, err := imapCredential(params, opts)
	if err != nil {
		return nil, fmt.Errorf("imap: %w", err)
	}
	mailbox := imapStr(p["mailbox"])
	if mailbox == "" {
		mailbox = "INBOX"
	}
	format := imapStr(p["format"])
	if format == "" {
		format = "simple"
	}
	postProcess := imapStr(p["postProcessAction"])
	if postProcess == "" {
		postProcess = "read"
	}
	prefix := imapStr(p["dataPropertyAttachmentsPrefixName"])
	if prefix == "" {
		prefix = "attachment_"
	}
	criteria, err := parseSearchCriteria(imapStr(opts["customEmailConfig"]))
	if err != nil {
		return nil, fmt.Errorf("imap: customEmailConfig: %w", err)
	}

	c, err := n.connect(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("imap: %w", err)
	}
	defer func() { _ = c.Logout() }()
	stop := context.AfterFunc(ctx, func() { _ = c.Terminate() })
	defer stop()

	if err := c.Login(cfg.user, cfg.password); err != nil {
		return nil, fmt.Errorf("imap: login: %w", err)
	}
	if _, err := c.Select(mailbox, false); err != nil {
		return nil, fmt.Errorf("imap: select %q: %w", mailbox, err)
	}
	uids, err := c.UidSearch(criteria)
	if err != nil {
		return nil, fmt.Errorf("imap: search: %w", err)
	}
	if len(uids) == 0 {
		return []model.DataItem{}, nil
	}
	set := new(imap.SeqSet)
	set.AddNum(uids...)
	section := &imap.BodySectionName{Peek: true}
	msgs := make(chan *imap.Message, 16)
	done := make(chan error, 1)
	go func() {
		done <- c.UidFetch(set, []imap.FetchItem{imap.FetchUid, imap.FetchFlags, section.FetchItem()}, msgs)
	}()
	var out []model.DataItem
	var convErr error
	for msg := range msgs {
		if convErr != nil {
			continue
		}
		body := msg.GetBody(section)
		if body == nil {
			continue
		}
		raw, err := io.ReadAll(body)
		if err != nil {
			convErr = err
			continue
		}
		it, err := imapItem(raw, msg.Uid, format, prefix, imapBool(p["downloadAttachments"], false))
		if err != nil {
			convErr = err
			continue
		}
		out = append(out, it)
	}
	if err := <-done; err != nil {
		return nil, fmt.Errorf("imap: fetch: %w", err)
	}
	if convErr != nil {
		return nil, fmt.Errorf("imap: %w", convErr)
	}
	if postProcess == "read" {
		flags := []interface{}{imap.SeenFlag}
		if err := c.UidStore(set, imap.FormatFlagsOp(imap.AddFlags, true), flags, nil); err != nil {
			return nil, fmt.Errorf("imap: mark as read: %w", err)
		}
	}
	return out, nil
}

func (n *EmailReadImapNode) connect(ctx context.Context, cfg *imapConfig) (*client.Client, error) {
	addr := net.JoinHostPort(cfg.host, strconv.Itoa(cfg.port))
	d := &net.Dialer{Timeout: n.dialTimeout}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("connect %s: %w", addr, err)
	}
	if cfg.secure {
		tlsConn := tls.Client(conn, &tls.Config{ServerName: cfg.host, InsecureSkipVerify: cfg.insecureTLS}) //nolint:gosec // opt-in via allowUnauthorizedCerts
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			conn.Close()
			return nil, fmt.Errorf("tls handshake with %s: %w", addr, err)
		}
		conn = tlsConn
	}
	c, err := client.New(conn)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("imap greeting from %s: %w", addr, err)
	}
	return c, nil
}

// imapItem shapes one message like n8n's EmailReadImap v2 output.
func imapItem(raw []byte, uid uint32, format, prefix string, downloadAttachments bool) (model.DataItem, error) {
	attrs := map[string]interface{}{"uid": uid}
	if format == "raw" {
		return model.DataItem{JSON: map[string]interface{}{
			"raw":        base64.StdEncoding.EncodeToString(raw),
			"attributes": attrs,
		}}, nil
	}
	parsed, err := ParseRawEmail(raw)
	if err != nil {
		return model.DataItem{}, err
	}
	if format == "resolved" {
		j := parsed.JSON
		j["attributes"] = attrs
		return model.DataItem{JSON: j, Binary: parsed.BinaryAttachments(prefix)}, nil
	}
	// simple
	j := map[string]interface{}{"metadata": map[string]interface{}{}, "attributes": attrs}
	if parsed.HTML != "" {
		j["textHtml"] = parsed.HTML
	}
	if parsed.Text != "" {
		j["textPlain"] = parsed.Text
	}
	meta := j["metadata"].(map[string]interface{})
	for k, v := range parsed.Headers {
		if imapTopLevelHeaders[k] {
			j[k] = v
		} else {
			meta[k] = v
		}
	}
	it := model.DataItem{JSON: j}
	if downloadAttachments {
		it.Binary = parsed.BinaryAttachments(prefix)
	}
	return it, nil
}

// parseSearchCriteria reads n8n's customEmailConfig, a JSON array of
// node-imap search criteria such as ["UNSEEN", ["SINCE", "May 20, 2018"]].
// An empty config means ["UNSEEN"].
func parseSearchCriteria(config string) (*imap.SearchCriteria, error) {
	if strings.TrimSpace(config) == "" {
		config = `["UNSEEN"]`
	}
	var list []interface{}
	if err := json.Unmarshal([]byte(config), &list); err != nil {
		return nil, fmt.Errorf("must be a JSON array: %w", err)
	}
	c := imap.NewSearchCriteria()
	for _, e := range list {
		switch t := e.(type) {
		case string:
			if err := applyFlagCriterion(c, strings.ToUpper(t)); err != nil {
				return nil, err
			}
		case []interface{}:
			if len(t) < 2 {
				return nil, fmt.Errorf("criterion %v needs an argument", t)
			}
			key := strings.ToUpper(imapStr(t[0]))
			arg := imapStr(t[1])
			switch key {
			case "SINCE", "BEFORE", "ON", "SENTSINCE", "SENTBEFORE", "SENTON":
				d, err := parseIMAPDate(arg)
				if err != nil {
					return nil, err
				}
				switch key {
				case "SINCE":
					c.Since = d
				case "BEFORE":
					c.Before = d
				case "ON":
					c.Since, c.Before = d, d.AddDate(0, 0, 1)
				case "SENTSINCE":
					c.SentSince = d
				case "SENTBEFORE":
					c.SentBefore = d
				case "SENTON":
					c.SentSince, c.SentBefore = d, d.AddDate(0, 0, 1)
				}
			case "FROM", "TO", "CC", "BCC", "SUBJECT":
				c.Header.Add(key, arg)
			case "HEADER":
				if len(t) < 3 {
					return nil, fmt.Errorf("HEADER needs a name and a value")
				}
				c.Header.Add(arg, imapStr(t[2]))
			case "BODY":
				c.Body = append(c.Body, arg)
			case "TEXT":
				c.Text = append(c.Text, arg)
			case "UID":
				set, err := imap.ParseSeqSet(arg)
				if err != nil {
					return nil, err
				}
				c.Uid = set
			default:
				return nil, fmt.Errorf("unsupported criterion %q", key)
			}
		default:
			return nil, fmt.Errorf("unsupported criterion %v", e)
		}
	}
	return c, nil
}

func applyFlagCriterion(c *imap.SearchCriteria, key string) error {
	switch key {
	case "ALL":
	case "UNSEEN":
		c.WithoutFlags = append(c.WithoutFlags, imap.SeenFlag)
	case "SEEN":
		c.WithFlags = append(c.WithFlags, imap.SeenFlag)
	case "FLAGGED":
		c.WithFlags = append(c.WithFlags, imap.FlaggedFlag)
	case "UNFLAGGED":
		c.WithoutFlags = append(c.WithoutFlags, imap.FlaggedFlag)
	case "ANSWERED":
		c.WithFlags = append(c.WithFlags, imap.AnsweredFlag)
	case "UNANSWERED":
		c.WithoutFlags = append(c.WithoutFlags, imap.AnsweredFlag)
	case "DELETED":
		c.WithFlags = append(c.WithFlags, imap.DeletedFlag)
	case "UNDELETED":
		c.WithoutFlags = append(c.WithoutFlags, imap.DeletedFlag)
	case "DRAFT":
		c.WithFlags = append(c.WithFlags, imap.DraftFlag)
	case "UNDRAFT":
		c.WithoutFlags = append(c.WithoutFlags, imap.DraftFlag)
	case "NEW":
		c.WithFlags = append(c.WithFlags, imap.RecentFlag)
		c.WithoutFlags = append(c.WithoutFlags, imap.SeenFlag)
	case "RECENT":
		c.WithFlags = append(c.WithFlags, imap.RecentFlag)
	default:
		return fmt.Errorf("unsupported criterion %q", key)
	}
	return nil
}

func parseIMAPDate(s string) (time.Time, error) {
	for _, layout := range []string{"January 2, 2006", "Jan 2, 2006", time.RFC3339, "2006-01-02", "2-Jan-2006", "02-Jan-2006"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("unrecognised date %q", s)
}

// ResolvesOwnExpressions tells the engine to pass raw parameters: the node
// resolves n8n expressions itself, once per input item.
func (n *EmailReadImapNode) ResolvesOwnExpressions() bool { return true }
