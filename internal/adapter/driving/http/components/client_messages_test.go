package components

import (
	"strings"
	"testing"

	"github.com/beewii/chat/internal/i18n"
)

func TestClientMessagesFormatEveryVerb(t *testing.T) {
	bundle, err := i18n.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, tag := range bundle.Supported() {
		ctx := bundle.WithLanguage(t.Context(), tag)
		for key, text := range clientMessages(ctx) {
			if strings.Contains(text, "%!") {
				t.Errorf("%s %s = %q, want every verb given an argument", tag, key, text)
			}
		}
		if text := clientMessages(ctx)["client.shell.organization_switched"]; !strings.Contains(text, "{name}") {
			t.Errorf("%s organization_switched = %q, want the {name} placeholder", tag, text)
		}
	}
}
