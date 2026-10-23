package httpadapter

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
)

// fakeProfiles serves the profile of each model it holds and cannot read the
// others.
type fakeProfiles map[string]chatdomain.ModelProfile

func (p fakeProfiles) ModelProfile(_ context.Context, _ chatdomain.Owner, model string) (chatdomain.ModelProfile, error) {
	profile, ok := p[model]
	if !ok {
		return chatdomain.ModelProfile{}, fmt.Errorf("%w: status 503: unknown", chatdomain.ErrProfileUnavailable)
	}
	return profile, nil
}

var pseudonymizing = chatdomain.ModelProfile{Steps: []chatdomain.PluginStep{{Plugin: chatdomain.PluginPseudonymizer, Origin: chatdomain.OriginMiddleware, Source: "compliance", Config: []byte("{}")}}, Exact: true}

func TestNewChatTellsWhetherTheGatewayPseudonymizesEachModel(t *testing.T) {
	f := newChatFixtureWithProfiles(t, fakeProfiles{"acme/large": pseudonymizing})
	full, fragment := pageBodies(t, f.handler, "/o/main/chat")
	for _, body := range []string{full, fragment} {
		assertContains(t, body,
			`id="composer-pseudonymization" aria-live="polite"`,
			`<details data-model-pseudonymization="acme/large" class=`, `aria-label="Large : pseudonymisation configurée par la passerelle. Afficher le détail"`,
			`<details data-model-pseudonymization="acme/small" hidden class=`, `aria-label="Small : configuration de pseudonymisation indisponible. Afficher le détail"`,
			"Pseudonymisation configurée par la passerelle", "Configuration de pseudonymisation indisponible",
			`<span class="truncate max-md:sr-text">`, "max-md:size-10", "data-model-status",
			"La passerelle est configurée pour remplacer les valeurs personnelles qu&#39;elle détecte avant de les transmettre au modèle. Si ce traitement échoue, elle transmet le message tel quel.",
			"La configuration de la passerelle pour ce modèle n&#39;a pas pu être lue ou vérifiée entièrement.",
		)
	}
	if logs := f.logs.String(); !strings.Contains(logs, "read chat model profiles") || strings.Contains(logs, "compliance") {
		t.Errorf("logs = %q, want the profile failure without any configuration", logs)
	}
}

func TestConversationTellsWhetherTheGatewayPseudonymizesItsModel(t *testing.T) {
	for name, tt := range map[string]struct {
		profile    chatdomain.ModelProfile
		label      string
		unexpected string
	}{
		"none":     {chatdomain.ModelProfile{Exact: true}, "Small : sans pseudonymisation", "pseudonymisation configurée par la passerelle"},
		"possible": {chatdomain.ModelProfile{Steps: pseudonymizing.Steps}, "Small : pseudonymisation possible", "sans pseudonymisation"},
		"unknown":  {chatdomain.ModelProfile{}, "Small : configuration de pseudonymisation indisponible", "sans pseudonymisation"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newChatFixtureWithProfiles(t, fakeProfiles{"acme/small": tt.profile, "acme/large": pseudonymizing})
			path := f.start(t, "Bonjour")
			full, fragment := pageBodies(t, f.handler, path)
			for _, body := range []string{full, fragment} {
				assertContains(t, body, `<details data-model-pseudonymization="acme/small" class=`, tt.label)
				refuteContains(t, body, `data-model-pseudonymization="acme/large"`, tt.unexpected)
			}
		})
	}
}

func TestPseudonymizationDetailAnnouncesThePreview(t *testing.T) {
	const preview = "Si votre message contient des valeurs que la passerelle remplace, un aperçu vous les montre avant l&#39;envoi."
	const direct = "Vos messages sont envoyés sans aperçu."
	withPreview := newChatFixtureWithPreview(t, fakeProfiles{"acme/large": pseudonymizing}, reviewPseudonymizer{})
	full, fragment := pageBodies(t, withPreview.handler, "/o/main/chat")
	for _, body := range []string{full, fragment} {
		assertContains(t, body, preview, direct)
	}

	without := newChatFixtureWithProfiles(t, fakeProfiles{"acme/large": pseudonymizing})
	full, fragment = pageBodies(t, without.handler, "/o/main/chat")
	for _, body := range []string{full, fragment} {
		assertContains(t, body, "Pseudonymisation configurée par la passerelle")
		refuteContains(t, body, preview, direct)
	}
}

func TestConversationOfAModelGoneTellsNoPseudonymization(t *testing.T) {
	f := newChatFixtureWithProfiles(t, fakeProfiles{"acme/small": pseudonymizing, "acme/large": pseudonymizing})
	path := f.start(t, "Bonjour")
	f.xolo.update(func(x *fakeXolo) { x.models = `{"data":[{"id":"acme/large","name":"Large"}]}` })
	full, fragment := pageBodies(t, f.handler, path)
	for _, body := range []string{full, fragment} {
		assertContains(t, body, "Le modèle de cette conversation n'est plus disponible.</strong>")
		refuteContains(t, body, "data-model-pseudonymization", "Pseudonymisation")
	}
}

// countedProfiles counts the profiles read.
type countedProfiles struct{ reads atomic.Int32 }

func (p *countedProfiles) ModelProfile(context.Context, chatdomain.Owner, string) (chatdomain.ModelProfile, error) {
	p.reads.Add(1)
	return pseudonymizing, nil
}

func TestExportReadsNoProfile(t *testing.T) {
	profiles := &countedProfiles{}
	f := newChatFixtureWithProfiles(t, profiles)
	path := f.start(t, "Bonjour")
	if rec := pageRequest(t, f.handler, path+"/export", false); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Bonjour") {
		t.Fatalf("export status=%d", rec.Code)
	}
	if reads := profiles.reads.Load(); reads != 0 {
		t.Errorf("the export read %d profiles, want none", reads)
	}
}
