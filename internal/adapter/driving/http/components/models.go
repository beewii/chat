package components

import (
	"math"
	"strconv"
	"strings"

	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
)

// modelCapability is a capability the model list shows as a badge and a
// detail. Undeclared agrees with the gender of Row.
type modelCapability struct {
	Label, Row, Undeclared string
	has                    func(chatdomain.ModelCapabilities) bool
}

var modelCapabilities = []modelCapability{
	{"Lit les images", "Lecture des images", "Non déclarée", func(c chatdomain.ModelCapabilities) bool { return c.Vision }},
	{"Utilise des outils", "Utilisation d'outils", "Non déclarée", func(c chatdomain.ModelCapabilities) bool { return c.Tools }},
	{"Raisonnement", "Raisonnement étendu", "Non déclaré", func(c chatdomain.ModelCapabilities) bool { return c.Reasoning }},
}

// ModelDetailRow is one line of a model's details.
type ModelDetailRow struct {
	Label, Value string
}

// ModelBadges names the declared capabilities of a model; nil when the gateway
// declares none.
func ModelBadges(model chatdomain.Model) []string {
	if model.Capabilities == nil {
		return nil
	}
	badges := []string{}
	for _, capability := range modelCapabilities {
		if capability.has(*model.Capabilities) {
			badges = append(badges, capability.Label)
		}
	}
	return badges
}

// ModelDetailRows describes a model as the gateway declares it.
func ModelDetailRows(model chatdomain.Model) []ModelDetailRow {
	rows := make([]ModelDetailRow, 0, len(modelCapabilities)+2)
	for _, capability := range modelCapabilities {
		value := capability.Undeclared
		if model.Capabilities != nil {
			value = "Non"
			if capability.has(*model.Capabilities) {
				value = "Oui"
			}
		}
		rows = append(rows, ModelDetailRow{capability.Row, value})
	}
	context := "Non déclarée"
	if model.ContextLength > 0 {
		context = groupDigits(int64(model.ContextLength)) + " tokens"
	}
	rows = append(rows, ModelDetailRow{"Taille de contexte", context})
	return append(rows, ModelDetailRow{"Tarif", modelPrice(model.Price)})
}

// modelPrice writes a price per 1,000 tokens per million tokens, the unit
// providers publish.
func modelPrice(price *chatdomain.ModelPrice) string {
	switch {
	case price == nil:
		return "Non communiqué par la passerelle"
	case price.Prompt == 0 && price.Completion == 0:
		return "Gratuit"
	}
	return perMillionTokens(price.Prompt, price.Currency) + " / " + perMillionTokens(price.Completion, price.Currency) + " par million de tokens (entrée / sortie)"
}

// perMillionTokens writes a price per 1,000 tokens as the amount of a million
// tokens.
func perMillionTokens(perThousand float64, currency string) string {
	return formatAmount(int64(math.Round(perThousand*1e9)), currency)
}

// formatAmount writes millionths of a currency unit rounded to the cent, in
// French notation.
func formatAmount(millionths int64, currency string) string {
	symbol := currency
	switch currency {
	case "EUR":
		symbol = "€"
	case "USD":
		symbol = "$"
	}
	if millionths > 0 && millionths < 10_000 {
		return "moins de 0,01 " + symbol
	}
	cents := (millionths + 5_000) / 10_000
	return groupDigits(cents/100) + "," + strconv.FormatInt(100+cents%100, 10)[1:] + " " + symbol
}

// groupDigits writes a non-negative integer with French thousands groups,
// such as "128 000".
func groupDigits(n int64) string {
	digits := strconv.FormatInt(n, 10)
	var grouped strings.Builder
	for i, digit := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			grouped.WriteByte(' ')
		}
		grouped.WriteRune(digit)
	}
	return grouped.String()
}

// PseudonymizationTone sorts what the gateway does with the personal values
// a model receives.
type PseudonymizationTone int

const (
	// PseudonymizationUnavailable means the gateway's configuration of the
	// model could not be read or confirmed entirely, such as a personal
	// model's, which the provisioning API does not serve.
	PseudonymizationUnavailable PseudonymizationTone = iota
	PseudonymizationActive
	// PseudonymizationPossible means a pseudonymizing rule may apply, which
	// the configuration read cannot confirm.
	PseudonymizationPossible
	PseudonymizationNone
)

// ModelPseudonymization says whether the gateway is configured to
// pseudonymize the messages sent to a model.
type ModelPseudonymization struct {
	Tone          PseudonymizationTone
	Label, Detail string
}

// Pseudonymization describes the profile of model among profiles. ok is
// false when the chat does not read the gateway's configuration at all.
func Pseudonymization(profiles map[string]chatdomain.ModelProfile, model string) (ModelPseudonymization, bool) {
	if profiles == nil {
		return ModelPseudonymization{}, false
	}
	profile, read := profiles[model]
	steps := len(profile.StepsOf(chatdomain.PluginPseudonymizer)) > 0
	switch {
	case read && steps && profile.Exact:
		// The gateway passes a message through as typed when its pseudonymizer
		// fails: the chat only knows the configuration.
		return ModelPseudonymization{PseudonymizationActive, "Pseudonymisation configurée par la passerelle", "La passerelle est configurée pour remplacer les valeurs personnelles qu'elle détecte avant de les transmettre au modèle. Si ce traitement échoue, elle transmet le message tel quel."}, true
	case read && steps:
		return ModelPseudonymization{PseudonymizationPossible, "Pseudonymisation possible", "Une règle de la passerelle peut pseudonymiser vos messages pour ce modèle, sans que cela ait pu être vérifié."}, true
	case read && profile.Exact:
		return ModelPseudonymization{PseudonymizationNone, "Sans pseudonymisation", "Aucune pseudonymisation n'est configurée par la passerelle pour ce modèle."}, true
	}
	return ModelPseudonymization{PseudonymizationUnavailable, "Configuration de pseudonymisation indisponible", "La configuration de la passerelle pour ce modèle n'a pas pu être lue ou vérifiée entièrement."}, true
}

// OfferedModels are the models a new conversation offers: each model once,
// under its first name, and the selected one under whichever name it is.
func OfferedModels(models []chatdomain.Model, selected string) []chatdomain.Model {
	offered := make([]chatdomain.Model, 0, len(models))
	for _, model := range models {
		if !model.Alias || model.ID == selected {
			offered = append(offered, model)
		}
	}
	return offered
}

// ModelLabel names a model for display: its gateway name when the gateway
// lists it, the last segment of its ID otherwise.
func ModelLabel(id string, models []chatdomain.Model) string {
	for _, model := range models {
		if model.ID == id && model.Name != "" {
			return model.Name
		}
	}
	return id[strings.LastIndex(id, "/")+1:]
}

// OfferedLabels names each offered model by its ID: its label, or its ID
// when another offered model has the same label, as a team and its
// organization may offer models of the same name, to which the gateway
// applies different middlewares. A page computes it once for all the places
// that name a model.
func OfferedLabels(offered []chatdomain.Model) map[string]string {
	labels := make(map[string]string, len(offered))
	uses := make(map[string]int, len(offered))
	for _, model := range offered {
		label := model.Name
		if label == "" {
			label = model.ID[strings.LastIndex(model.ID, "/")+1:]
		}
		labels[model.ID] = label
		uses[label]++
	}
	for id, label := range labels {
		if uses[label] > 1 {
			labels[id] = id
		}
	}
	return labels
}

// FirstName is the first word of a display name, used to greet the member.
func FirstName(name string) string {
	first, _, _ := strings.Cut(strings.TrimSpace(name), " ")
	return first
}
