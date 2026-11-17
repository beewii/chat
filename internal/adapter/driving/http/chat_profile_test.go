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
			// One icon per model, its label in a tooltip; only the selected
			// model's shows.
			`<span data-model-pseudonymization="acme/large" class="inline-flex">`, `aria-label="Large : pseudonymisation"`, "lucide-shield-check",
			`<span data-model-pseudonymization="acme/small" hidden class="inline-flex">`, `aria-label="Small : sans pseudonymisation"`, "lucide-shield-off",
			`role="img"`, `data-slot="tooltip-content"`, "data-model-status",
		)
		refuteContains(t, body, "configurée par la passerelle", "Pseudonymisation possible", "indisponible", "<details data-model-pseudonymization")
	}
	if logs := f.logs.String(); !strings.Contains(logs, "read chat model profiles") || strings.Contains(logs, "compliance") {
		t.Errorf("logs = %q, want the profile failure without any configuration", logs)
	}
}

func TestConversationTellsWhetherTheGatewayPseudonymizesItsModel(t *testing.T) {
	for name, tt := range map[string]struct {
		profile chatdomain.ModelProfile
		label   string
		icon    string
	}{
		// A pseudonymizer step shows, confirmed or not; nothing detected,
		// even in a profile that could not be read, shows none.
		"confirmed":   {pseudonymizing, "Small : pseudonymisation", "lucide-shield-check"},
		"unconfirmed": {chatdomain.ModelProfile{Steps: pseudonymizing.Steps}, "Small : pseudonymisation", "lucide-shield-check"},
		"none":        {chatdomain.ModelProfile{Exact: true}, "Small : sans pseudonymisation", "lucide-shield-off"},
		"unknown":     {chatdomain.ModelProfile{}, "Small : sans pseudonymisation", "lucide-shield-off"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newChatFixtureWithProfiles(t, fakeProfiles{"acme/small": tt.profile, "acme/large": pseudonymizing})
			path := f.start(t, "Bonjour")
			full, fragment := pageBodies(t, f.handler, path)
			for _, body := range []string{full, fragment} {
				status := body[strings.Index(body, `data-model-pseudonymization="acme/small"`):]
				assertContains(t, status, `aria-label="`+tt.label+`"`, tt.icon)
				// The other model's shows once it is selected.
				assertContains(t, body, `data-model-pseudonymization="acme/large" hidden`)
			}
		})
	}
}

// A model the gateway no longer serves has no profile to tell: the composer
// tells the one of the model it preselects instead.
func TestConversationOfAModelGoneTellsThePseudonymizationOfAnother(t *testing.T) {
	f := newChatFixtureWithProfiles(t, fakeProfiles{"acme/small": pseudonymizing, "acme/large": pseudonymizing})
	path := f.start(t, "Bonjour")
	f.xolo.update(func(x *fakeXolo) { x.models = `{"data":[{"id":"acme/large","name":"Large"}]}` })
	full, fragment := pageBodies(t, f.handler, path)
	for _, body := range []string{full, fragment} {
		assertContains(t, body, "Le modèle de cette conversation n&#39;est plus disponible.</strong>", `data-model-pseudonymization="acme/large" class=`)
		refuteContains(t, body, `data-model-pseudonymization="acme/small"`)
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
