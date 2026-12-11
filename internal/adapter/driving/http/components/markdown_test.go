package components

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
)

// activeMarkup matches real elements or attributes that could run code, load
// content or restyle the page. Escaped text such as &lt;img&gt; does not match.
var activeMarkup = regexp.MustCompile(`<(script|img|iframe|style|div|input|object|embed|form)\b|<[a-z][^>]*\s(on[a-z]+|style|src)=|href="(javascript|data|vbscript):`)

func TestRenderMarkdownFormatsCommonBlocks(t *testing.T) {
	source := "# Title\n\nSome **bold**, *italic* and ~~gone~~ text\nwith a hard break.\n\n" +
		"- one\n- two\n\n3. three\n4. four\n\n> quoted\n\n" +
		"```go\nfmt.Println(\"<hi>\")\n```\n\n" +
		"| Left | Right |\n|:-----|------:|\n| a | b |\n\n" +
		"See https://example.com and [docs](https://example.com/docs)."
	got := RenderMarkdown(context.Background(), source)
	for _, want := range []string{
		"<h1>Title</h1>", "<strong>bold</strong>", "<em>italic</em>", "<del>gone</del>", "text<br/>",
		"<ul>", "<li>one</li>", `<ol start="3">`, "<blockquote>",
		`<figure class="overflow-hidden rounded-xl border border-border bg-code" data-code-block="">`,
		`<span class="flex-1 font-mono">go</span>`, `aria-label="Copier le code go" data-copy-code="" hidden=""`,
		`group-data-copied/copy:hidden">Copier</span>`, `hidden group-data-copied/copy:inline">Copié</span>`, "lucide-check",
		`<pre tabindex="0" aria-label="Code go"><code class="language-go">fmt.Println(&#34;&lt;hi&gt;&#34;)`,
		`<div role="region" aria-label="Tableau, défilable horizontalement" tabindex="0" class="overflow-x-auto rounded-xl border border-border" data-table-block=""><table>`,
		`<th align="left">Left</th>`, `<td align="right">b</td>`,
		`<a href="https://example.com" rel="nofollow noreferrer noopener" target="_blank">https://example.com</a>`,
		`<a href="https://example.com/docs" rel="nofollow noreferrer noopener" target="_blank">docs</a>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("rendered Markdown misses %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "style=") {
		t.Error("rendered Markdown carries an inline style the CSP would refuse")
	}
}

func TestRenderMarkdownNeutralizesActiveContent(t *testing.T) {
	for _, source := range []string{
		"<script>alert(1)</script>",
		"<img src=x onerror=alert(1)>",
		"[click](javascript:alert(1))",
		"[data](data:text/html;base64,PHNjcmlwdD4=)",
		"![tracker](https://evil.example/pixel.png)",
		`<a href="https://example.com" onclick="alert(1)">x</a>`,
		"<iframe src=\"https://evil.example\"></iframe>",
		"```\n</code></pre><script>alert(1)</script>\n```",
		"<style>body{display:none}</style>",
		"`code` <div class=\"x\" style=\"color:red\">raw</div>",
	} {
		got := strings.ToLower(RenderMarkdown(context.Background(), source))
		if activeMarkup.MatchString(got) {
			t.Errorf("Markdown %q rendered active markup: %q", source, got)
		}
	}
}

// fuzzActiveMarkup is activeMarkup without div, which the trusted table
// frame uses; copyIcon is an icon of the trusted copy button, its copy icon or
// the check that replaces it once copied.
var (
	copyIcon = regexp.MustCompile(`(?s)<svg[^>]*class="lucide lucide-(copy|check) [^"]*group-data-copied/copy:[^"]*"[^>]*>.*?</svg>`)
	// fuzzAllowedImage is the only image a reply may carry: the rebuilt
	// element of an origin the context allows, here fuzzImageOrigin.
	fuzzAllowedImage = regexp.MustCompile(`<img src="https://media\.example\.com/[^"\s]*" alt="[^"]*" referrerpolicy="no-referrer" loading="lazy" decoding="async"/>`)
	fuzzActiveMarkup = regexp.MustCompile(`<(script|img|iframe|style|input|object|embed|form|svg|math|link|meta|base)\b|<[a-z][^>]*\s(on[a-z]+|style|src|srcdoc|formaction)=|href="\s*(javascript|data|vbscript):`)
)

const fuzzImageOrigin = "https://media.example.com"

// FuzzRenderMarkdown checks that no model reply renders active markup,
// whatever goldmark, the sanitizer policies or the frames become: without
// image origins, and with one, where only its rebuilt images may remain.
func FuzzRenderMarkdown(f *testing.F) {
	for _, seed := range []string{
		"# Title\n\n**bold** [docs](https://example.com)",
		"```go\nfmt.Println(\"<hi>\")\n```",
		"| a | b |\n|---|---|\n| <script>x</script> | `<img src=x onerror=alert(1)>` |",
		"<script>alert(1)</script>",
		"<img src=x onerror=alert(1)>",
		"[click](javascript:alert(1))",
		"[click](JaVaScRiPt&#58;alert(1))",
		"<a href=\"https://example.com\" onclick=\"alert(1)\">x</a>",
		"```\n</code></pre><script>alert(1)</script>\n```",
		"<svg onload=alert(1)>",
		"<iframe srcdoc=\"<script>alert(1)</script>\"></iframe>",
		"![gif](https://media.example.com/a.gif) ![pixel](https://evil.example/p.gif)",
		"<img src=\"https://media.example.com/a.gif\" onerror=\"alert(1)\" style=\"x\">",
		"![x](https://media.example.com:8443/a.gif) ![y](http://media.example.com/a.gif) ![z](https://u@media.example.com/a.gif)",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, source string) {
		if got := copyIcon.ReplaceAllString(strings.ToLower(RenderMarkdown(context.Background(), source)), ""); fuzzActiveMarkup.MatchString(got) {
			t.Errorf("Markdown %q rendered active markup: %q", source, got)
		}
		withImages := RenderMarkdown(WithImageOrigins(context.Background(), []string{fuzzImageOrigin}), source)
		if got := fuzzAllowedImage.ReplaceAllString(copyIcon.ReplaceAllString(strings.ToLower(withImages), ""), ""); fuzzActiveMarkup.MatchString(got) {
			t.Errorf("Markdown %q rendered active markup with an image origin: %q", source, got)
		}
	})
}

func TestRenderMarkdownShowsHTMLAsText(t *testing.T) {
	tests := map[string]string{
		"Use the <div> element.":                 "Use the &lt;div&gt; element.",
		"<script>alert(1)</script>":              "&lt;script&gt;alert(1)&lt;/script&gt;",
		"<table>\n<tr><td>x</td></tr>\n</table>": "&lt;table&gt;",
		"`<b>` in code":                          "<code>&lt;b&gt;</code> in code",
	}
	for source, want := range tests {
		if got := RenderMarkdown(context.Background(), source); !strings.Contains(got, want) {
			t.Errorf("RenderMarkdown(context.Background(), %q) = %q, want it to contain %q", source, got, want)
		}
	}
}

func TestRenderReplyLinksTheCitedMarkersToTheirSources(t *testing.T) {
	ctx := context.Background()
	citations := []chatdomain.Citation{{Number: 1, DocumentName: `voyage "d'été" <b>.md`}, {Number: 2, DocumentName: "frais.md"}}
	source := "Réservez au bureau [1][2], pas [4].\n\n- liste [2]\n\n`code [1]` et [lien [1]](https://example.com)\n\n```\nbloc [1]\n```"
	got := RenderReply(ctx, source, "message-7", citations)
	chip := func(n, name string) string {
		return `<a href="#message-7-source-` + n + `" class="citation" aria-label="Source ` + n + ` : ` + name + `" data-citation="` + n + `"><span class="sr-text">[</span>` + n + `<span class="sr-text">]</span></a>`
	}
	for _, want := range []string{
		"Réservez au bureau " + chip("1", "voyage &#34;d&#39;été&#34; &lt;b&gt;.md") + chip("2", "frais.md") + ", pas [4].",
		"<li>liste " + chip("2", "frais.md") + "</li>",
		"<code>code [1]</code>",
		">lien [1]</a>",
		"bloc [1]",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("rendered reply misses %q in:\n%s", want, got)
		}
	}
	if strings.Count(got, `class="citation"`) != 3 || activeMarkup.MatchString(got) {
		t.Fatalf("rendered reply = %s", got)
	}
	if plain := RenderReply(ctx, "Sans source [1].", "message-7", nil); plain != RenderMarkdown(ctx, "Sans source [1].") {
		t.Fatalf("reply without citations = %s", plain)
	}
}

func TestACitedReplyNamesItsModelAndListsItsSourceCards(t *testing.T) {
	reply := chatdomain.Message{ID: 9, Role: chatdomain.RoleAssistant, Status: chatdomain.StatusComplete, Content: "Voir [2].",
		CreatedAt: time.Date(2026, 11, 16, 13, 32, 0, 0, time.UTC),
		Citations: []chatdomain.Citation{{Number: 2, DocumentName: "frais.md", DocumentPath: "frais.md", SourceName: "Documents S3"}}}
	got := render(t, ChatMessage(reply, MessageView{ModelLabel: "Large"}))
	for _, want := range []string{
		`<span class="truncate text-[14px] leading-5 font-semibold">Large</span>`,
		`<time datetime="2026-11-16T13:32:00Z" class="flex-none text-[12px] leading-4 text-muted-foreground" data-local-time hidden></time>`,
		`Voir <a href="#message-9-source-2" class="citation"`,
		`<li id="message-9-source-2" class="source-card" data-source="2"><span class="source-number">2</span>`,
		`>Documents S3</span>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("reply misses %q in:\n%s", want, got)
		}
	}
	// The path equal to the name is not repeated: the name shows in the
	// chip's label, the card's title and its text only.
	if strings.Count(got, "frais.md") != 3 {
		t.Fatalf("reply = %s", got)
	}
}

func TestRenderMarkdownShowsImagesOfAllowedOriginsOnly(t *testing.T) {
	ctx := WithImageOrigins(context.Background(), []string{"https://media.example.com"})
	got := RenderMarkdown(ctx, "![A knight](https://Media.example.com/knight.gif?size=2)\n\n"+
		"![Plain](http://media.example.com/plain.gif) ![Other](https://evil.example/pixel.png) "+
		"![Port](https://media.example.com:8443/x.gif) ![Credentials](https://user@media.example.com/x.gif) "+
		"![Data](data:image/gif;base64,R0lGODlhAQABAAAAACw=) ![Sub](https://sub.media.example.com/x.gif)\n\n"+
		`<img src="https://media.example.com/raw.gif" onerror="alert(1)">`)
	want := `<img src="https://Media.example.com/knight.gif?size=2" alt="A knight" referrerpolicy="no-referrer" loading="lazy" decoding="async"/>`
	if !strings.Contains(got, want) {
		t.Errorf("rendered Markdown misses %q in:\n%s", want, got)
	}
	if strings.Count(got, "<img") != 1 {
		t.Errorf("rendered Markdown shows an image outside the allowed origin:\n%s", got)
	}
	for _, alt := range []string{"Plain", "Other", "Port", "Credentials", "Data", "Sub"} {
		if !strings.Contains(got, alt+` <span class="image-blocked">`) {
			t.Errorf("a refused image lost its alternative text %q or its notice:\n%s", alt, got)
		}
	}
	for _, host := range []string{"evil.example", "sub.media.example.com"} {
		if !strings.Contains(got, "Contenu tiers provenant de "+host+" retiré conformément à la politique de sécurité.") {
			t.Errorf("no notice names %s:\n%s", host, got)
		}
	}
	if !strings.Contains(got, `<span class="image-blocked">Image retirée conformément à la politique de sécurité.</span>`) {
		t.Errorf("the data image has no notice without a host:\n%s", got)
	}
	if regexp.MustCompile(`<[a-z][^>]*\s(on[a-z]+|style)=`).MatchString(got) {
		t.Errorf("rendered Markdown carries an active attribute:\n%s", got)
	}
}

func TestRenderMarkdownShowsNoImageWithoutOrigins(t *testing.T) {
	for _, ctx := range []context.Context{context.Background(), WithImageOrigins(context.Background(), nil)} {
		if got := RenderMarkdown(ctx, "![A knight](https://media.example.com/knight.gif)"); strings.Contains(got, "<img") {
			t.Errorf("rendered Markdown shows an image without any allowed origin: %s", got)
		}
	}
}

func TestRenderMarkdownNamesOnlyAPlainHostInTheNotice(t *testing.T) {
	for source, want := range map[string]string{
		"![](https://cdn.example.org/a.gif)":       "Contenu tiers provenant de cdn.example.org retiré",
		"![](https://CDN.Example.org:8443/a.gif)":  "Contenu tiers provenant de cdn.example.org retiré",
		"![](https://localhost/a.gif)":             "Image retirée",
		"![](https://127.0.0.1/a.gif)":             "Image retirée",
		"![](https://[::1]/a.gif)":                 "Image retirée",
		"![](https://xn--bcher-kva.example/a.gif)": "Contenu tiers provenant de xn--bcher-kva.example retiré",
		"![](https://b%C3%BCcher.example/a.gif)":   "Image retirée",
		"![](/relative.gif)":                       "Image retirée",
		"![](https://127.1/a.gif)":                 "Image retirée",
		"![](https://0x7f.0.0.1/a.gif)":            "Image retirée",
		"![](https://cdn.0x7f.example/a.gif)":      "Contenu tiers provenant de cdn.0x7f.example retiré",
	} {
		got := RenderMarkdown(context.Background(), source)
		if !strings.Contains(got, `<span class="image-blocked">`+want) || strings.Contains(got, "<img") {
			t.Errorf("Markdown %q rendered %q, want the notice %q", source, got, want)
		}
	}
}
