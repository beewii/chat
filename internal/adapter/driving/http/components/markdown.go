package components

import (
	"bytes"
	"context"
	"io"
	"regexp"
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
// third-party content chosen by the model.
var markdownPolicy = func() *bluemonday.Policy {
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
	return policy
}()

// RenderMarkdown turns assistant Markdown into sanitized HTML, then frames
// its code blocks and tables, captioned in the language of ctx.
func RenderMarkdown(ctx context.Context, source string) string {
	var rendered bytes.Buffer
	if err := markdown.Convert([]byte(source), &rendered); err != nil {
		return markdownPolicy.Sanitize(templ.EscapeString(source))
	}
	return frameBlocks(ctx, markdownPolicy.Sanitize(rendered.String()))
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
