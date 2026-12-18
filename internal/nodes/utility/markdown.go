package utility

import (
	"bytes"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer/html"
	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// MarkdownNode implements n8n's Markdown node (n8n-nodes-base.markdown,
// v1). mode "markdownToHtml" converts the markdown parameter (GitHub
// flavoured: tables, strikethrough, task lists, autolinks; raw HTML kept;
// heading ids generated the way showdown does unless options.noHeaderId),
// mode "htmlToMarkdown" converts the html parameter (node-html-markdown
// style: "*" bullets, fenced code, "_" emphasis, "**" strong). The result
// goes to destinationKey (default "data", dot paths allowed). Most of
// n8n's showdown/node-html-markdown fine-tuning options are ignored.
type MarkdownNode struct{ *base.BaseNode }

// NewMarkdownNode creates a Markdown node.
func NewMarkdownNode() *MarkdownNode {
	return &MarkdownNode{base.NewBaseNode(base.NodeDescription{Name: "Markdown", Description: "Convert data between Markdown and HTML", Category: "Data"})}
}

// ValidateParameters checks the mode.
func (n *MarkdownNode) ValidateParameters(params map[string]interface{}) error {
	switch m := str(params, "mode", "htmlToMarkdown"); m {
	case "htmlToMarkdown", "markdownToHtml":
		return nil
	default:
		return fmt.Errorf("unknown markdown mode %q", m)
	}
}

// Execute converts every item.
func (n *MarkdownNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	if err := n.ValidateParameters(nodeParams); err != nil {
		return nil, err
	}
	out := make([]model.DataItem, 0, len(inputData))
	for i, it := range inputData {
		p, err := base.ResolveItemParams(nodeParams, "Markdown", inputData, i)
		if err != nil {
			return nil, err
		}
		var result string
		if str(p, "mode", "htmlToMarkdown") == "markdownToHtml" {
			result, err = MarkdownToHTML(str(p, "markdown", ""), !boolean(opts(p, "options"), "noHeaderId", false))
		} else {
			result, err = HTMLToMarkdown(str(p, "html", ""))
		}
		if err != nil {
			return nil, fmt.Errorf("item %d: %v", i, err)
		}
		j := copyItem(it)
		setPath(j, str(p, "destinationKey", "data"), result)
		out = append(out, model.DataItem{JSON: j, Binary: it.Binary, PairedItem: paired(i)})
	}
	return out, nil
}

// showdownIDs generates heading ids like showdown: non-word characters
// removed, lower-cased, duplicates suffixed -1, -2...
type showdownIDs struct{ seen map[string]int }

var nonWord = regexp.MustCompile(`[^\w]`)

func (s *showdownIDs) Generate(value []byte, kind ast.NodeKind) []byte {
	id := strings.ToLower(nonWord.ReplaceAllString(string(value), ""))
	if n, ok := s.seen[id]; ok {
		s.seen[id] = n + 1
		return []byte(id + "-" + strconv.Itoa(n+1))
	}
	s.seen[id] = 0
	return []byte(id)
}

func (s *showdownIDs) Put(value []byte) { s.seen[string(value)] = 0 }

// MarkdownToHTML renders GitHub-flavoured markdown.
func MarkdownToHTML(md string, headingIDs bool) (string, error) {
	popts := []parser.Option{}
	if headingIDs {
		popts = append(popts, parser.WithAutoHeadingID())
	}
	gm := goldmark.New(
		goldmark.WithExtensions(extension.GFM),
		goldmark.WithParserOptions(popts...),
		goldmark.WithRendererOptions(html.WithUnsafe()),
	)
	var b bytes.Buffer
	ctx := parser.NewContext(parser.WithIDs(&showdownIDs{seen: map[string]int{}}))
	if err := gm.Convert([]byte(md), &b, parser.WithContext(ctx)); err != nil {
		return "", err
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

// HTMLToMarkdown converts HTML to markdown.
func HTMLToMarkdown(h string) (string, error) {
	nodes, err := xhtml.ParseFragment(strings.NewReader(h), &xhtml.Node{Type: xhtml.ElementNode, Data: "body", DataAtom: atom.Body})
	if err != nil {
		return "", err
	}
	c := &mdConv{}
	for _, n := range nodes {
		c.block(n, "")
	}
	out := regexp.MustCompile(`\n{3,}`).ReplaceAllString(c.b.String(), "\n\n")
	return strings.TrimSpace(out), nil
}

type mdConv struct {
	b strings.Builder
}

var wsRun = regexp.MustCompile(`[ \t\r\n]+`)

func attr(n *xhtml.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

// inline renders n's inline content.
func (c *mdConv) inline(n *xhtml.Node) string {
	var b strings.Builder
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		b.WriteString(c.inlineNode(ch))
	}
	return b.String()
}

func wrap(delim, s string) string {
	t := strings.TrimSpace(s)
	if t == "" {
		return s
	}
	lead := s[:len(s)-len(strings.TrimLeft(s, " "))]
	trail := s[len(strings.TrimRight(s, " ")):]
	return lead + delim + t + delim + trail
}

func (c *mdConv) inlineNode(n *xhtml.Node) string {
	switch n.Type {
	case xhtml.TextNode:
		return wsRun.ReplaceAllString(n.Data, " ")
	case xhtml.ElementNode:
	default:
		return ""
	}
	switch n.DataAtom {
	case atom.Strong, atom.B:
		return wrap("**", c.inline(n))
	case atom.Em, atom.I:
		return wrap("_", c.inline(n))
	case atom.Del, atom.S, atom.Strike:
		return wrap("~~", c.inline(n))
	case atom.Code:
		return "`" + textContent(n) + "`"
	case atom.Br:
		return "  \n"
	case atom.A:
		t := strings.TrimSpace(c.inline(n))
		href := attr(n, "href")
		if href == "" {
			return t
		}
		if title := attr(n, "title"); title != "" {
			return fmt.Sprintf("[%s](%s \"%s\")", t, href, title)
		}
		return fmt.Sprintf("[%s](%s)", t, href)
	case atom.Img:
		return fmt.Sprintf("![%s](%s)", attr(n, "alt"), attr(n, "src"))
	case atom.Script, atom.Style:
		return ""
	}
	return c.inline(n)
}

func textContent(n *xhtml.Node) string {
	var b strings.Builder
	var walk func(*xhtml.Node)
	walk = func(n *xhtml.Node) {
		if n.Type == xhtml.TextNode {
			b.WriteString(n.Data)
		}
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			walk(ch)
		}
	}
	walk(n)
	return b.String()
}

func isBlock(n *xhtml.Node) bool {
	if n.Type != xhtml.ElementNode {
		return false
	}
	switch n.DataAtom {
	case atom.P, atom.Div, atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6, atom.Ul, atom.Ol,
		atom.Pre, atom.Blockquote, atom.Hr, atom.Table, atom.Section, atom.Article, atom.Header,
		atom.Footer, atom.Main, atom.Nav, atom.Li, atom.Html, atom.Body, atom.Head:
		return true
	}
	return false
}

func (c *mdConv) write(prefix, s string) {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if i > 0 {
			c.b.WriteString("\n")
		}
		c.b.WriteString(strings.TrimRight(prefix+l, " ") + map[bool]string{true: "  ", false: ""}[strings.HasSuffix(l, "  ")])
	}
}

// block renders n as block content with every line prefixed.
func (c *mdConv) block(n *xhtml.Node, prefix string) {
	if !isBlock(n) {
		// Gather a run of inline siblings into one paragraph.
		t := strings.TrimSpace(c.inlineNode(n))
		if t != "" {
			c.write(prefix, t)
			c.b.WriteString("\n\n")
		}
		return
	}
	switch n.DataAtom {
	case atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6:
		level := int(n.Data[1] - '0')
		c.write(prefix, strings.Repeat("#", level)+" "+strings.TrimSpace(c.inline(n)))
		c.b.WriteString("\n\n")
	case atom.P:
		c.write(prefix, strings.TrimSpace(c.inline(n)))
		c.b.WriteString("\n\n")
	case atom.Hr:
		c.write(prefix, "---")
		c.b.WriteString("\n\n")
	case atom.Pre:
		lang := ""
		if code := n.FirstChild; code != nil && code.DataAtom == atom.Code {
			for _, cls := range strings.Fields(attr(code, "class")) {
				if strings.HasPrefix(cls, "language-") {
					lang = strings.TrimPrefix(cls, "language-")
				}
			}
		}
		c.write(prefix, "```"+lang+"\n"+strings.TrimRight(textContent(n), "\n")+"\n```")
		c.b.WriteString("\n\n")
	case atom.Blockquote:
		c.children(n, prefix+"> ")
	case atom.Ul, atom.Ol:
		i := 1
		if s := attr(n, "start"); s != "" {
			if v, err := strconv.Atoi(s); err == nil {
				i = v
			}
		}
		for li := n.FirstChild; li != nil; li = li.NextSibling {
			if li.DataAtom != atom.Li {
				continue
			}
			marker := "* "
			if n.DataAtom == atom.Ol {
				marker = strconv.Itoa(i) + ". "
				i++
			}
			var inl strings.Builder
			var nested []*xhtml.Node
			for ch := li.FirstChild; ch != nil; ch = ch.NextSibling {
				if isBlock(ch) && ch.DataAtom != atom.P {
					nested = append(nested, ch)
					continue
				}
				if ch.DataAtom == atom.P {
					inl.WriteString(c.inline(ch))
					continue
				}
				inl.WriteString(c.inlineNode(ch))
			}
			c.write(prefix, marker+strings.TrimSpace(inl.String()))
			c.b.WriteString("\n")
			for _, nn := range nested {
				sub := &mdConv{}
				sub.block(nn, "")
				c.write(prefix+strings.Repeat(" ", len(marker)), strings.TrimRight(sub.b.String(), "\n"))
				c.b.WriteString("\n")
			}
		}
		c.b.WriteString("\n")
	case atom.Table:
		c.table(n, prefix)
	default:
		c.children(n, prefix)
	}
}

func (c *mdConv) children(n *xhtml.Node, prefix string) {
	var run strings.Builder
	flush := func() {
		t := strings.TrimSpace(run.String())
		if t != "" {
			c.write(prefix, t)
			c.b.WriteString("\n\n")
		}
		run.Reset()
	}
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		if isBlock(ch) {
			flush()
			c.block(ch, prefix)
			continue
		}
		run.WriteString(c.inlineNode(ch))
	}
	flush()
}

func (c *mdConv) table(n *xhtml.Node, prefix string) {
	var rows [][]string
	var walk func(*xhtml.Node)
	walk = func(x *xhtml.Node) {
		if x.DataAtom == atom.Tr {
			var row []string
			for td := x.FirstChild; td != nil; td = td.NextSibling {
				if td.DataAtom == atom.Td || td.DataAtom == atom.Th {
					row = append(row, strings.ReplaceAll(strings.TrimSpace(c.inline(td)), "|", `\|`))
				}
			}
			rows = append(rows, row)
			return
		}
		for ch := x.FirstChild; ch != nil; ch = ch.NextSibling {
			walk(ch)
		}
	}
	walk(n)
	if len(rows) == 0 {
		return
	}
	cols := 0
	for _, r := range rows {
		if len(r) > cols {
			cols = len(r)
		}
	}
	line := func(r []string) string {
		cells := make([]string, cols)
		copy(cells, r)
		return "| " + strings.Join(cells, " | ") + " |"
	}
	var b strings.Builder
	b.WriteString(line(rows[0]) + "\n")
	seps := make([]string, cols)
	for i := range seps {
		seps[i] = "---"
	}
	b.WriteString("| " + strings.Join(seps, " | ") + " |")
	for _, r := range rows[1:] {
		b.WriteString("\n" + line(r))
	}
	c.write(prefix, b.String())
	c.b.WriteString("\n\n")
}
