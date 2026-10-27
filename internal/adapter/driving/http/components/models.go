package components

import (
	"context"
	"math"
	"regexp"
	"strconv"
	"strings"

	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
)

// modelCapability is a capability the model dialog shows as a badge and
// filters on, by Key; labelKey is the message key of its name.
type modelCapability struct {
	Key      string
	labelKey string
	has      func(chatdomain.ModelCapabilities) bool
}

var modelCapabilities = []modelCapability{
	{"vision", "models.capability.vision", func(c chatdomain.ModelCapabilities) bool { return c.Vision }},
	{"tools", "models.capability.tools", func(c chatdomain.ModelCapabilities) bool { return c.Tools }},
	{"reasoning", "models.capability.reasoning", func(c chatdomain.ModelCapabilities) bool { return c.Reasoning }},
}

// Label names the capability in the request language.
func (c modelCapability) Label(ctx context.Context) string { return t(ctx, c.labelKey) }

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
func modelCount(ctx context.Context, count int) string {
	return t(ctx, "models.count", count)
}

// optionUnsafe matches what an element ID of a model option cannot hold.
var optionUnsafe = regexp.MustCompile(`[^A-Za-z0-9_-]`)

// optionID turns a model ID, such as "acme/team/large", into an element ID.
func optionID(model string) string {
	return optionUnsafe.ReplaceAllString(model, "-")
}

// ModelBadges names the declared capabilities of a model; nil when the gateway
// declares none.
func ModelBadges(ctx context.Context, model chatdomain.Model) []string {
	if model.Capabilities == nil {
		return nil
	}
	badges := []string{}
	for _, capability := range modelCapabilities {
		if capability.has(*model.Capabilities) {
			badges = append(badges, capability.Label(ctx))
		}
	}
	return badges
}

// modelMeta is the context and the price of a model, as the gateway
// declares them, under its name in the model menu.
func modelMeta(ctx context.Context, model chatdomain.Model) []string {
	size := t(ctx, "models.context_unknown")
	if model.ContextLength > 0 {
		size = t(ctx, "models.context", groupDigits(ctx, int64(model.ContextLength)))
	}
	return []string{size, modelPrice(ctx, model.Price)}
}

// modelPrice writes a price per 1,000 tokens per million tokens, the unit
// providers publish.
func modelPrice(ctx context.Context, price *chatdomain.ModelPrice) string {
	switch {
	case price == nil:
		return t(ctx, "models.price_unknown")
	case price.Prompt == 0 && price.Completion == 0:
		return t(ctx, "models.free")
	}
	return t(ctx, "models.price", perMillionTokens(ctx, price.Prompt, price.Currency), perMillionTokens(ctx, price.Completion, price.Currency))
}

// perMillionTokens writes a price per 1,000 tokens as the amount of a million
// tokens.
func perMillionTokens(ctx context.Context, perThousand float64, currency string) string {
	return formatAmount(ctx, int64(math.Round(perThousand*1e9)), currency)
}

// formatAmount writes millionths of a currency unit rounded to the cent, with
// the separators of the request language.
func formatAmount(ctx context.Context, millionths int64, currency string) string {
	symbol := currency
	switch currency {
	case "EUR":
		symbol = "€"
	case "USD":
		symbol = "$"
	}
	if millionths > 0 && millionths < 10_000 {
		return t(ctx, "models.amount_below", "0"+t(ctx, "models.number.decimal_separator")+"01 "+symbol)
	}
	cents := (millionths + 5_000) / 10_000
	return groupDigits(ctx, cents/100) + t(ctx, "models.number.decimal_separator") + strconv.FormatInt(100+cents%100, 10)[1:] + " " + symbol
}

// groupDigits writes a non-negative integer in thousands groups, such as
// "128 000" in French. The digits are not formatted by the printer, whose
// grouping would differ from the catalog's separator.
func groupDigits(ctx context.Context, n int64) string {
	separator := t(ctx, "models.number.group_separator")
	digits := strconv.FormatInt(n, 10)
	var grouped strings.Builder
	for i, digit := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			grouped.WriteString(separator)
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
func Pseudonymization(ctx context.Context, profiles map[string]chatdomain.ModelProfile, model string) (ModelPseudonymization, bool) {
	if profiles == nil {
		return ModelPseudonymization{}, false
	}
	if len(profiles[model].StepsOf(chatdomain.PluginPseudonymizer)) > 0 {
		return ModelPseudonymization{Active: true, Label: t(ctx, "models.pseudonymization")}, true
	}
	return ModelPseudonymization{Label: t(ctx, "models.no_pseudonymization")}, true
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
