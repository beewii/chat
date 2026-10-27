package components

import (
	"context"
	"slices"
	"strings"
	"testing"

	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
)

var (
	declaredModel = chatdomain.Model{
		ID: "acme/gpt", Name: "gpt", Description: "Rédaction et synthèse",
		Capabilities:  &chatdomain.ModelCapabilities{Vision: true, Reasoning: true},
		ContextLength: 128_000,
		Price:         &chatdomain.ModelPrice{Prompt: 0.00015, Completion: 0.0006, Currency: "EUR"},
	}
	undeclaredModel = chatdomain.Model{ID: "acme/assistant", Name: "assistant"}
)

func TestModelBadges(t *testing.T) {
	if got := ModelBadges(context.Background(), declaredModel); !slices.Equal(got, []string{"Lit les images", "Raisonnement"}) {
		t.Errorf("declared badges = %v", got)
	}
	if got := ModelBadges(context.Background(), chatdomain.Model{Capabilities: &chatdomain.ModelCapabilities{}}); got == nil || len(got) != 0 {
		t.Errorf("a model declaring no capability has no badge but is declared, got %#v", got)
	}
	if got := ModelBadges(context.Background(), undeclaredModel); got != nil {
		t.Errorf("undeclared badges = %v", got)
	}
}

func TestModelMeta(t *testing.T) {
	for _, tt := range []struct {
		name  string
		model chatdomain.Model
		want  []string
	}{
		{"declared", declaredModel, []string{"Contexte 128 000 tokens", "0,15 € / 0,60 € par million de tokens (entrée / sortie)"}},
		{"undeclared", undeclaredModel, []string{"Taille de contexte non déclarée", "Non communiqué par la passerelle"}},
		{"free", chatdomain.Model{Price: &chatdomain.ModelPrice{Currency: "EUR"}}, []string{"Taille de contexte non déclarée", "Gratuit"}},
		{"tiny price", chatdomain.Model{Price: &chatdomain.ModelPrice{Prompt: 0.000001, Completion: 1.5, Currency: "USD"}}, []string{"Taille de contexte non déclarée", "moins de 0,01 $ / 1 500,00 $ par million de tokens (entrée / sortie)"}},
		{"other currency", chatdomain.Model{Price: &chatdomain.ModelPrice{Prompt: 0.0025, Completion: 0.01, Currency: "CHF"}}, []string{"Taille de contexte non déclarée", "2,50 CHF / 10,00 CHF par million de tokens (entrée / sortie)"}},
	} {
		if got := modelMeta(context.Background(), tt.model); !slices.Equal(got, tt.want) {
			t.Errorf("%s: meta = %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestModelLabelAndFirstName(t *testing.T) {
	if got := ModelLabel("acme/gpt", []chatdomain.Model{declaredModel}); got != "gpt" {
		t.Errorf("listed label = %q", got)
	}
	if got := ModelLabel("acme/team/withdrawn", nil); got != "withdrawn" {
		t.Errorf("unlisted label = %q", got)
	}
	if got := FirstName("  Ada Lovelace "); got != "Ada" {
		t.Errorf("first name = %q", got)
	}
}

func TestOfferedModelsKeepTheSelectedAlias(t *testing.T) {
	models := []chatdomain.Model{{ID: "acme/default"}, {ID: "acme/team/default", Alias: true}, {ID: "acme/small"}}
	ids := func(models []chatdomain.Model) (out []string) {
		for _, model := range models {
			out = append(out, model.ID)
		}
		return out
	}
	if got := ids(OfferedModels(models, "acme/small")); !slices.Equal(got, []string{"acme/default", "acme/small"}) {
		t.Errorf("offered = %v", got)
	}
	if got := ids(OfferedModels(models, "acme/team/default")); !slices.Equal(got, []string{"acme/default", "acme/team/default", "acme/small"}) {
		t.Errorf("offered with a selected alias = %v", got)
	}
}

func TestLowerFirstKeepsTheFirstRuneWhole(t *testing.T) {
	for in, want := range map[string]string{"Sans pseudonymisation": "sans pseudonymisation", "État inconnu": "état inconnu", "": ""} {
		if got := lowerFirst(in); got != want {
			t.Errorf("lowerFirst(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPseudonymizationNoticesTellModelsOfTheSameNameApart(t *testing.T) {
	models := []chatdomain.Model{{ID: "acme/default", Name: "default"}, {ID: "acme/team/default", Name: "default", Alias: true}, {ID: "acme/small", Name: "Small"}}
	pseudonymizing := chatdomain.ModelProfile{Steps: []chatdomain.PluginStep{{Plugin: chatdomain.PluginPseudonymizer}}, Exact: true}
	composer := Composer{
		Models:   OfferedModels(models, "acme/team/default"),
		Selected: "acme/team/default",
		Profiles: map[string]chatdomain.ModelProfile{"acme/default": {Exact: true}, "acme/team/default": pseudonymizing, "acme/small": {Exact: true}},
	}
	var texts []string
	for _, notice := range composer.pseudonymizations(context.Background(), OfferedLabels(composer.Models)) {
		texts = append(texts, notice.Text)
	}
	want := []string{
		"acme/default : sans pseudonymisation",
		"acme/team/default : pseudonymisation",
		"Small : sans pseudonymisation",
	}
	if !slices.Equal(texts, want) {
		t.Errorf("notices = %q, want %q", texts, want)
	}

	// The model select and the model menu name the models as the notices do.
	html := render(t, ChatComposer(composer))
	for _, fragment := range []string{
		`value="acme/default">acme/default</option>`, `value="acme/team/default" selected>acme/team/default</option>`, `value="acme/small">Small</option>`,
		`<span class="min-w-0 flex-1 truncate font-semibold">acme/default</span>`, `<span class="min-w-0 flex-1 truncate font-semibold">acme/team/default</span>`, `<span class="min-w-0 flex-1 truncate font-semibold">Small</span>`,
	} {
		if !strings.Contains(html, fragment) {
			t.Errorf("composer and model menu miss %q", fragment)
		}
	}
}

func TestComposerOfOneModelShowsItsName(t *testing.T) {
	html := render(t, ChatComposer(Composer{Action: "/o/main/chat", Models: []chatdomain.Model{declaredModel}, Selected: declaredModel.ID}))
	assertHTML(t, html, `<input type="hidden" name="model" value="acme/gpt">`, ">gpt</span>")
	refuteHTML(t, html, `id="composer-model"`, "data-model-trigger", `id="model-dialog"`)
}

func TestModelDialogHelpers(t *testing.T) {
	if got := capabilityKeys(declaredModel); got != "vision reasoning" {
		t.Errorf("capabilityKeys = %q", got)
	}
	if got := capabilityKeys(undeclaredModel); got != "" {
		t.Errorf("undeclared capabilityKeys = %q", got)
	}
	if got := optionID("acme/team/large.v2"); got != "acme-team-large-v2" {
		t.Errorf("optionID = %q", got)
	}
	if modelCount(context.Background(), 1) != "1 modèle disponible" || modelCount(context.Background(), 40) != "40 modèles disponibles" {
		t.Error("modelCount wording")
	}
}
