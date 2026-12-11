package components

import (
	"context"
	"strings"
	"testing"
)

func TestCompleteStreamedMarkdown(t *testing.T) {
	for _, tc := range []struct {
		name, text, want string
	}{
		{"complete text", "Du **gras** et `code`.", "Du **gras** et `code`."},
		{"open bold", "Du **gras", "Du **gras**"},
		{"open italic", "Du *texte", "Du *texte*"},
		{"open bold and italic", "Du ***texte", "Du ***texte***"},
		{"open strikethrough", "Du ~~barré", "Du ~~barré~~"},
		{"half a strikethrough closer", "Du ~~barré~", "Du ~~barré~~"},
		{"open code span", "Un `appel(", "Un `appel(`"},
		{"emphasis inside a code span", "Un `a * b", "Un `a * b`"},
		{"nested spans close innermost first", "Du **gras et `code", "Du **gras et `code`**"},
		{"bold opener alone", "Du **", "Du"},
		{"closed at the end", "Du **gras**", "Du **gras**"},
		{"opener after closed spans", "Un *mot* et **", "Un *mot* et"},
		{"code opener alone", "Un `", "Un"},
		{"trailing space before the closer", "Du **gras ", "Du **gras**"},
		{"multiplication", "2 * 3 = 6", "2 * 3 = 6"},
		{"escaped star", `Un \*astérisque`, `Un \*astérisque`},
		{"list bullet", "Liste :\n* un", "Liste :\n* un"},
		{"emphasis in an earlier paragraph", "Du **gras\n\nSuite", "Du **gras\n\nSuite"},
		{"partial link text", "Voir [la doc", "Voir la doc"},
		{"partial link target", "Voir [la doc](https://exa", "Voir la doc"},
		{"citation", "Selon [1]", "Selon [1]"},
		{"bracket in a closed code span", "Lancez `grep -F '['` puis", "Lancez `grep -F '['` puis"},
		{"bracket in an open code span", "Lancez `grep -F '[", "Lancez `grep -F '[`"},
		{"image bracket in a code span", "Un `![x](", "Un `![x](`"},
		{"backslash in a code span", "Un `a\\` et **b", "Un `a\\` et **b**"},
		{"partial image", "Voici ![Arthur](https://media.exa", "Voici "},
		{"partial fence", "Exemple :\n``", "Exemple :\n"},
		{"fence opener", "Exemple :\n```go", "Exemple :\n"},
		{"open fence", "```go\nx := a * b", "```go\nx := a * b"},
		{"bracket in a closed tilde fence", "~~~sh\nprintf '['\n~~~\nSuite", "~~~sh\nprintf '['\n~~~\nSuite"},
		{"star in a closed fence", "~~~\na*b\n~~~\nDu **gras", "~~~\na*b\n~~~\nDu **gras**"},
		{"indented bullet", "Liste :\n   * un", "Liste :\n   * un"},
		{"closing fence arriving", "```go\nx := 1\n``", "```go\nx := 1\n"},
		{"closed fence", "```go\nx := 1\n```\nDu **gras", "```go\nx := 1\n```\nDu **gras**"},
		{"heading marker", "Intro\n\n##", "Intro\n\n"},
		{"heading", "Intro\n\n## Ti", "Intro\n\n## Ti"},
		{"list marker", "Liste :\n- un\n-", "Liste :\n- un\n"},
		{"table header", "Tableau :\n\n| a | b |\n", "Tableau :\n\n"},
		{"table header alone", "| a | b |\n", ""},
		{"partial table row", "| a | b |\n| --- | --- |\n| 1 |", "| a | b |\n| --- | --- |\n"},
		{"table", "| a | b |\n| --- | --- |\n| 1 | 2 |\n", "| a | b |\n| --- | --- |\n| 1 | 2 |\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := completeStreamedMarkdown(tc.text); got != tc.want {
				t.Fatalf("completeStreamedMarkdown(%q) = %q, want %q", tc.text, got, tc.want)
			}
		})
	}
}

// Every prefix of a reply renders, and none shows a marker the full reply
// renders as formatting.
func TestRenderStreamedMarkdownTakesEveryPrefix(t *testing.T) {
	reply := "## Titre\n\nDu **gras**, de l'*italique*, du `code` et [un lien](https://example.com).\n\n" +
		"- un\n- deux\n\n| a | b |\n| --- | --- |\n| 1 | 2 |\n\n```go\nx := a * b\n```\n\nFin ~~barrée~~."
	for i := range len(reply) + 1 {
		rendered := RenderStreamedMarkdown(context.Background(), reply[:i])
		for _, marker := range []string{"**", "~~", "`", "](", "| a", "<h2>#"} {
			if strings.Contains(rendered, marker) {
				t.Fatalf("prefix %q renders %q: %s", reply[:i], marker, rendered)
			}
		}
	}
}
