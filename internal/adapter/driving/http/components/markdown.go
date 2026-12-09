package components

import (
	"bytes"
	"context"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/a-h/templ"
	"github.com/microcosm-cc/bluemonday"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/renderer"
	goldmarkhtml "github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/util"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
	tenantdomain "github.com/beewii/chat/internal/core/tenancy/domain"
)

// markdown shows raw HTML as text and aligns table cells with an attribute,
// because the CSP refuses inline styles.
var markdown = goldmark.New(
	goldmark.WithExtensions(
		extension.NewTable(extension.WithTableCellAlignMethod(extension.TableCellAlignAttribute)),
		extension.Strikethrough,
		extension.Linkify,
	),
	goldmark.WithRendererOptions(
		goldmarkhtml.WithHardWraps(),
		// A lower value registers later and overrides the default renderer.
		renderer.WithNodeRenderers(util.Prioritized(escapedHTMLRenderer{}, 100)),
	),
)

// escapedHTMLRenderer renders HTML written in a reply as visible text, where
// the default renderer would drop it: models often mention tags in prose.
type escapedHTMLRenderer struct{}

func (escapedHTMLRenderer) RegisterFuncs(registerer renderer.NodeRendererFuncRegisterer) {
	registerer.Register(ast.KindRawHTML, renderEscapedRawHTML)
	registerer.Register(ast.KindHTMLBlock, renderEscapedHTMLBlock)
}

func renderEscapedRawHTML(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if entering {
		segments := node.(*ast.RawHTML).Segments
		for i := range segments.Len() {
			segment := segments.At(i)
			_, _ = w.Write(util.EscapeHTML(segment.Value(source)))
		}
	}
	return ast.WalkSkipChildren, nil
}

func renderEscapedHTMLBlock(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	block := node.(*ast.HTMLBlock)
	if entering {
		_, _ = w.WriteString("<p>")
		lines := block.Lines()
		for i := range lines.Len() {
			line := lines.At(i)
			_, _ = w.Write(util.EscapeHTML(line.Value(source)))
		}
		return ast.WalkContinue, nil
	}
	if block.HasClosure() {
		_, _ = w.Write(util.EscapeHTML(block.ClosureLine.Value(source)))
	}
	_, _ = w.WriteString("</p>\n")
	return ast.WalkContinue, nil
}

// markdownPolicy is the allowlist applied after rendering, in case a renderer
// change ever lets model output through. Images are left out: they would load
// third-party content chosen by the model. markdownImagePolicy adds them, and
// filterImages then keeps only those of the tenant's image origins and puts a
// notice in place of every other.
var (
	markdownPolicy      = newMarkdownPolicy(false)
	markdownImagePolicy = newMarkdownPolicy(true)
)

func newMarkdownPolicy(images bool) *bluemonday.Policy {
	policy := bluemonday.NewPolicy()
	policy.AllowElements("p", "br", "strong", "em", "del", "code", "pre", "blockquote", "ul", "ol", "li",
		"h1", "h2", "h3", "h4", "h5", "h6", "hr", "table", "thead", "tbody", "tr", "th", "td", "a")
	policy.AllowAttrs("href").OnElements("a")
	policy.AllowURLSchemes("http", "https", "mailto")
	policy.RequireParseableURLs(true)
	policy.RequireNoFollowOnLinks(true)
	policy.RequireNoReferrerOnLinks(true)
	policy.AddTargetBlankToFullyQualifiedLinks(true)
	policy.AllowAttrs("class").Matching(regexp.MustCompile(`^language-[A-Za-z0-9+#_.-]{1,32}$`)).OnElements("code")
	policy.AllowAttrs("align").Matching(regexp.MustCompile(`^(left|center|right)$`)).OnElements("th", "td")
	policy.AllowAttrs("start").Matching(bluemonday.Integer).OnElements("ol")
	if images {
		policy.AllowAttrs("src", "alt").OnElements("img")
	}
	return policy
}

type imageOriginsKey struct{}

// WithImageOrigins returns ctx carrying the HTTPS origins, each
// https://hostname, that the replies rendered with it may load images from.
// The page that renders them must allow the same origins in its Content
// Security Policy.
func WithImageOrigins(ctx context.Context, origins []string) context.Context {
	return context.WithValue(ctx, imageOriginsKey{}, origins)
}

func imageOriginsFrom(ctx context.Context) []string {
	origins, _ := ctx.Value(imageOriginsKey{}).([]string)
	return origins
}

// RenderMarkdown turns assistant Markdown into sanitized HTML, then frames
// its code blocks and tables, captioned in the language of ctx.
func RenderMarkdown(ctx context.Context, source string) string {
	var rendered bytes.Buffer
	if err := markdown.Convert([]byte(source), &rendered); err != nil {
		return markdownPolicy.Sanitize(templ.EscapeString(source))
	}
	return frameBlocks(ctx, filterImages(ctx, markdownImagePolicy.Sanitize(rendered.String()), imageOriginsFrom(ctx)))
}

// filterImages runs on sanitized HTML. It keeps an image whose source is on
// one of origins, which it asks to load without a referrer, and replaces any
// other by its alternative text and a notice naming the host it would have
// loaded from, so a member can tell the tenant owner what replies miss. It
// drops every image when it cannot parse the HTML.
func filterImages(ctx context.Context, sanitized string, origins []string) string {
	container := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	nodes, err := html.ParseFragment(strings.NewReader(sanitized), container)
	if err != nil {
		return markdownPolicy.Sanitize(sanitized)
	}
	for _, node := range nodes {
		container.AppendChild(node)
	}
	var images []*html.Node
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node.Type == html.ElementNode && node.DataAtom == atom.Img {
			images = append(images, node)
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(container)
	for _, image := range images {
		var source, alt string
		for _, attribute := range image.Attr {
			switch attribute.Key {
			case "src":
				source = attribute.Val
			case "alt":
				alt = attribute.Val
			}
		}
		if !slices.Contains(origins, imageOrigin(source)) {
			if alt != "" {
				image.Parent.InsertBefore(&html.Node{Type: html.TextNode, Data: alt + " "}, image)
			}
			image.Parent.InsertBefore(blockedImageNotice(ctx, source), image)
			image.Parent.RemoveChild(image)
			continue
		}
		image.Attr = []html.Attribute{
			{Key: "src", Val: source}, {Key: "alt", Val: alt},
			{Key: "referrerpolicy", Val: "no-referrer"}, {Key: "loading", Val: "lazy"}, {Key: "decoding", Val: "async"},
		}
	}
	var result strings.Builder
	for child := container.FirstChild; child != nil; child = child.NextSibling {
		if err := html.Render(&result, child); err != nil {
			return markdownPolicy.Sanitize(sanitized)
		}
	}
	return result.String()
}

// blockedImageHost accepts the host of a refused image only as a plain DNS
// name, never an IP address: the notice shows it, and the model chose it.
var blockedImageHost = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,62}\.)+[a-z0-9-]{1,63}$`)

// blockedImageNotice is the trusted notice put in place of a refused image.
// It names the host of source when that host is a plain DNS name.
func blockedImageNotice(ctx context.Context, source string) *html.Node {
	text := t(ctx, "markdown.image_blocked_unknown")
	if parsed, err := url.Parse(source); err == nil {
		if host := strings.ToLower(parsed.Hostname()); len(host) <= 253 && blockedImageHost.MatchString(host) && !tenantdomain.HostEndsInNumber(host) {
			text = t(ctx, "markdown.image_blocked", host)
		}
	}
	notice := &html.Node{Type: html.ElementNode, Data: "span", DataAtom: atom.Span, Attr: []html.Attribute{{Key: "class", Val: "image-blocked"}}}
	notice.AppendChild(&html.Node{Type: html.TextNode, Data: text})
	return notice
}

// imageOrigin is https://hostname for an HTTPS URL without credentials or
// port, the only form an allowed origin takes, and empty otherwise.
func imageOrigin(source string) string {
	parsed, err := url.Parse(source)
	if err != nil || parsed.Scheme != "https" || parsed.User != nil || parsed.Port() != "" || parsed.Hostname() == "" {
		return ""
	}
	return "https://" + strings.ToLower(parsed.Hostname())
}

var languageClass = regexp.MustCompile(`(?:^|\s)language-(\S+)`)

// frameBlocks wraps each code block in a captioned figure with a copy button
// and each table in a focusable region that scrolls horizontally. It runs on
// sanitized HTML and only adds trusted markup to it.
func frameBlocks(ctx context.Context, sanitized string) string {
	container := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	nodes, err := html.ParseFragment(strings.NewReader(sanitized), container)
	if err != nil {
		return sanitized
	}
	for _, node := range nodes {
		container.AppendChild(node)
	}
	var blocks []*html.Node
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node.Type == html.ElementNode && (node.DataAtom == atom.Pre || node.DataAtom == atom.Table) {
			blocks = append(blocks, node)
			return
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(container)
	for _, block := range blocks {
		var frame bytes.Buffer
		var err error
		if block.DataAtom == atom.Pre {
			language := codeLanguage(block)
			block.Attr = append(block.Attr, html.Attribute{Key: "tabindex", Val: "0"}, html.Attribute{Key: "aria-label", Val: strings.TrimSpace(t(ctx, "markdown.code", language))})
			err = codeFrame(language).Render(ctx, &frame)
		} else {
			err = tableFrame().Render(ctx, &frame)
		}
		if err != nil {
			return sanitized
		}
		replaceWithFrame(block, frame.String())
	}
	var result strings.Builder
	for child := container.FirstChild; child != nil; child = child.NextSibling {
		if err := html.Render(&result, child); err != nil {
			return sanitized
		}
	}
	return result.String()
}

// codeLanguage reads the language goldmark noted on the block's code.
func codeLanguage(pre *html.Node) string {
	for child := pre.FirstChild; child != nil; child = child.NextSibling {
		if child.DataAtom != atom.Code {
			continue
		}
		for _, attribute := range child.Attr {
			if attribute.Key == "class" {
				if match := languageClass.FindStringSubmatch(attribute.Val); match != nil {
					return match[1]
				}
			}
		}
	}
	return ""
}

// replaceWithFrame puts block in place of the frame's data-frame-slot
// element, then the frame in place of block.
func replaceWithFrame(block *html.Node, frameHTML string) {
	parent := block.Parent
	frames, err := html.ParseFragment(strings.NewReader(frameHTML), parent)
	if err != nil || len(frames) == 0 {
		return
	}
	frame := frames[0]
	var slot *html.Node
	var find func(*html.Node)
	find = func(node *html.Node) {
		for _, attribute := range node.Attr {
			if attribute.Key == "data-frame-slot" {
				slot = node
				return
			}
		}
		for child := node.FirstChild; child != nil && slot == nil; child = child.NextSibling {
			find(child)
		}
	}
	find(frame)
	if slot == nil {
		return
	}
	parent.InsertBefore(frame, block)
	parent.RemoveChild(block)
	slot.Parent.InsertBefore(block, slot)
	slot.Parent.RemoveChild(slot)
}

// Markdown renders assistant Markdown as sanitized HTML.
func Markdown(source string) templ.Component {
	return templ.ComponentFunc(func(ctx context.Context, w io.Writer) error {
		_, err := io.WriteString(w, RenderMarkdown(ctx, source))
		return err
	})
}

// ReplyMarkdown renders a reply's Markdown with its citations linked to the
// cards of their sources (RenderReply).
func ReplyMarkdown(m chatdomain.Message) templ.Component {
	return templ.ComponentFunc(func(ctx context.Context, w io.Writer) error {
		_, err := io.WriteString(w, RenderReply(ctx, m.Content, messageID(m), m.Citations))
		return err
	})
}

// RenderReply renders a reply as RenderMarkdown does, then turns each [n]
// marker of a stored citation into a link to its source card, sourceID(id,
// n). A number the reply does not cite, and any marker in code or in a link,
// stays text.
func RenderReply(ctx context.Context, source, id string, citations []chatdomain.Citation) string {
	rendered := RenderMarkdown(ctx, source)
	if len(citations) == 0 {
		return rendered
	}
	return linkCitations(ctx, rendered, id, citations)
}

// SourceID is the id of the card of citation number under the reply id.
func SourceID(id string, number int) string {
	return id + "-source-" + strconv.Itoa(number)
}

var citationMarker = regexp.MustCompile(`\[(\d{1,3})\]`)

// linkCitations runs on the sanitized, framed HTML of a reply and only adds
// trusted markup to it.
func linkCitations(ctx context.Context, rendered, id string, citations []chatdomain.Citation) string {
	cited := make(map[int]chatdomain.Citation, len(citations))
	for _, citation := range citations {
		cited[citation.Number] = citation
	}
	container := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	nodes, err := html.ParseFragment(strings.NewReader(rendered), container)
	if err != nil {
		return rendered
	}
	for _, node := range nodes {
		container.AppendChild(node)
	}
	var texts []*html.Node
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node.Type == html.ElementNode {
			switch node.DataAtom {
			case atom.Pre, atom.Code, atom.A, atom.Figcaption, atom.Button:
				return
			}
		}
		if node.Type == html.TextNode && strings.Contains(node.Data, "[") {
			texts = append(texts, node)
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(container)
	for _, text := range texts {
		linkMarkers(ctx, text, id, cited)
	}
	var result strings.Builder
	for child := container.FirstChild; child != nil; child = child.NextSibling {
		if err := html.Render(&result, child); err != nil {
			return rendered
		}
	}
	return result.String()
}

// linkMarkers replaces the text node by its text with each cited marker
// turned into a citation chip.
func linkMarkers(ctx context.Context, node *html.Node, id string, cited map[int]chatdomain.Citation) {
	text := node.Data
	var parts []*html.Node
	last := 0
	for _, match := range citationMarker.FindAllStringSubmatchIndex(text, -1) {
		number, err := strconv.Atoi(text[match[2]:match[3]])
		citation, ok := cited[number]
		if err != nil || !ok {
			continue
		}
		if match[0] > last {
			parts = append(parts, &html.Node{Type: html.TextNode, Data: text[last:match[0]]})
		}
		parts = append(parts, citationChip(ctx, id, citation))
		last = match[1]
	}
	if len(parts) == 0 {
		return
	}
	if last < len(text) {
		parts = append(parts, &html.Node{Type: html.TextNode, Data: text[last:]})
	}
	for _, part := range parts {
		node.Parent.InsertBefore(part, node)
	}
	node.Parent.RemoveChild(node)
}

// citationChip links to the card of its source. Its brackets stay as hidden
// text, so a copied reply still reads [n].
func citationChip(ctx context.Context, id string, citation chatdomain.Citation) *html.Node {
	number := strconv.Itoa(citation.Number)
	chip := &html.Node{Type: html.ElementNode, Data: "a", DataAtom: atom.A, Attr: []html.Attribute{
		{Key: "href", Val: "#" + SourceID(id, citation.Number)},
		{Key: "class", Val: "citation"},
		{Key: "aria-label", Val: t(ctx, "chat.citation_label", citation.Number, citation.DocumentName)},
		{Key: "data-citation", Val: number},
	}}
	bracket := func(text string) *html.Node {
		span := &html.Node{Type: html.ElementNode, Data: "span", DataAtom: atom.Span, Attr: []html.Attribute{{Key: "class", Val: "sr-text"}}}
		span.AppendChild(&html.Node{Type: html.TextNode, Data: text})
		return span
	}
	chip.AppendChild(bracket("["))
	chip.AppendChild(&html.Node{Type: html.TextNode, Data: number})
	chip.AppendChild(bracket("]"))
	return chip
}
