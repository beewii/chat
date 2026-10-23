package components

import (
	"math"
	"regexp"
	"strconv"
	"strings"

	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
)

// modelCapability is a capability the model dialog shows as a badge and
// filters on, by Key.
type modelCapability struct {
	Key, Label string
	has        func(chatdomain.ModelCapabilities) bool
}

var modelCapabilities = []modelCapability{
	{"vision", "Lit les images", func(c chatdomain.ModelCapabilities) bool { return c.Vision }},
	{"tools", "Utilise des outils", func(c chatdomain.ModelCapabilities) bool { return c.Tools }},
	{"reasoning", "Raisonnement", func(c chatdomain.ModelCapabilities) bool { return c.Reasoning }},
}

// capabilityKeys lists the declared capabilities of a model for the
// dialog's filters, empty when the gateway declares none.
func capabilityKeys(model chatdomain.Model) string {
	if model.Capabilities == nil {
		return ""
	}
	var keys []string
	for _, capability := range modelCapabilities {
		if capability.has(*model.Capabilities) {
			keys = append(keys, capability.Key)
		}
	}
	return strings.Join(keys, " ")
}

// modelCount says how many models the member may choose from.
func modelCount(count int) string {
	if count == 1 {
		return "1 modèle disponible"
	}
	return strconv.Itoa(count) + " modèles disponibles"
}

// optionUnsafe matches what an element ID of a model option cannot hold.
var optionUnsafe = regexp.MustCompile(`[^A-Za-z0-9_-]`)

// optionID turns a model ID, such as "acme/team/large", into an element ID.
func optionID(model string) string {
	return optionUnsafe.ReplaceAllString(model, "-")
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

// modelMeta is the context and the price of a model, as the gateway
// declares them, under its name in the model menu.
func modelMeta(model chatdomain.Model) []string {
	context := "Taille de contexte non déclarée"
	if model.ContextLength > 0 {
		context = "Contexte " + groupDigits(int64(model.ContextLength)) + " tokens"
	}
	return []string{context, modelPrice(model.Price)}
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

// ModelPseudonymization says whether the gateway exposes a pseudonymizer
// for the messages sent to a model: Active when a step of its profile, from
// a middleware around the model or a plugin of its virtual model, is one.
type ModelPseudonymization struct {
	Active bool
	Label  string
}

// Pseudonymization describes the profile of model among profiles. ok is
// false when the chat does not read the gateway's configuration at all. A
// model whose profile could not be read shows no pseudonymizer, since none
// was detected.
func Pseudonymization(profiles map[string]chatdomain.ModelProfile, model string) (ModelPseudonymization, bool) {
	if profiles == nil {
		return ModelPseudonymization{}, false
	}
	if len(profiles[model].StepsOf(chatdomain.PluginPseudonymizer)) > 0 {
		return ModelPseudonymization{Active: true, Label: "Pseudonymisation"}, true
	}
	return ModelPseudonymization{Label: "Sans pseudonymisation"}, true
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

// ModelPriceOf is the declared price of model among models, nil when the
// gateway does not list it or declares none.
func ModelPriceOf(id string, models []chatdomain.Model) *chatdomain.ModelPrice {
	for _, model := range models {
		if model.ID == id {
			return model.Price
		}
	}
	return nil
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
