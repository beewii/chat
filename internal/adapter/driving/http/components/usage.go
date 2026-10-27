package components

import (
	"context"
	"math"
	"strconv"
	"time"

	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
)

// UsageBudget is the member's own budget in one organization, as the
// gateway reports it, read at Now.
type UsageBudget struct {
	Quota chatdomain.Quota
	Now   time.Time
}

// UsagePeriod is one budget window of the usage page. A Limited period has a
// Budget, what Remains of it, and the Percent of it spent, which its gauge
// draws; Of names the period in the gauge's label ("du jour" in French).
type UsagePeriod struct {
	ID       string
	Label    string
	Of       string
	Spent    string
	Resets   string
	Limited  bool
	Exceeded bool
	Budget   string
	Remains  string
	Percent  int
}

// ringCircumference is the length of the gauge circle, of radius 36.
const ringCircumference = 2 * math.Pi * 36

// RingDasharray and RingDashoffset draw the spent part of the gauge as SVG
// attributes, which the content security policy allows where inline styles
// are refused.
func (p UsagePeriod) RingDasharray() string {
	return strconv.FormatFloat(ringCircumference, 'f', 1, 64)
}

func (p UsagePeriod) RingDashoffset() string {
	return strconv.FormatFloat(ringCircumference*(1-float64(p.Percent)/100), 'f', 1, 64)
}

// RingLabel says what the gauge shows, such as "21 % du budget du jour
// utilisés" in French.
func (p UsagePeriod) RingLabel(ctx context.Context) string {
	return t(ctx, "usage.ring", p.Percent, p.Of)
}

// SourceLabel says where the budget comes from.
func (b UsageBudget) SourceLabel(ctx context.Context) string {
	switch b.Quota.Source {
	case chatdomain.QuotaPersonal:
		return t(ctx, "usage.source.personal")
	case chatdomain.QuotaShared:
		return t(ctx, "usage.source.shared")
	default:
		return t(ctx, "usage.source.none")
	}
}

// Periods are the day, month and year of the budget, in the server's time
// zone.
func (b UsageBudget) Periods(ctx context.Context) []UsagePeriod {
	quota := b.Quota
	// The year is not formatted by the printer, which would group its digits.
	entries := []struct {
		id, label, of string
		period        chatdomain.QuotaPeriod
	}{
		{"usage-day", t(ctx, "usage.period.today"), t(ctx, "usage.period.of_day"), quota.Daily},
		{"usage-month", t(ctx, "usage.period.month", monthName(ctx, b.Now)), t(ctx, "usage.period.of_month"), quota.Monthly},
		{"usage-year", t(ctx, "usage.period.year", strconv.Itoa(b.Now.Year())), t(ctx, "usage.period.of_year"), quota.Yearly},
	}
	periods := make([]UsagePeriod, 0, len(entries))
	for _, entry := range entries {
		periods = append(periods, b.period(ctx, entry.id, entry.label, entry.of, entry.period))
	}
	return periods
}

// Today is the day of the budget, which the sidebar previews.
func (b UsageBudget) Today(ctx context.Context) UsagePeriod {
	return b.period(ctx, "usage-day", t(ctx, "usage.period.today"), t(ctx, "usage.period.of_day"), b.Quota.Daily)
}

func (b UsageBudget) period(ctx context.Context, id, label, of string, period chatdomain.QuotaPeriod) UsagePeriod {
	currency := b.Quota.Currency
	view := UsagePeriod{ID: id, Label: label, Of: of, Spent: formatAmount(ctx, period.Spent, currency),
		Resets: t(ctx, "usage.period.resets", localDate(ctx, period.ResetsAt.In(b.Now.Location()), b.Now))}
	if remaining, ok := period.Remaining(); ok {
		budget := *period.Budget
		view.Limited = true
		view.Exceeded = remaining == 0
		view.Budget = formatAmount(ctx, budget, currency)
		view.Remains = formatAmount(ctx, remaining, currency)
		view.Percent = 100
		if budget > 0 {
			view.Percent = int(min(math.Round(float64(period.Spent)*100/float64(budget)), 100))
		}
	}
	return view
}

// UsagePace is the month so far, computed from the monthly amounts: the
// average spent per day since the first of the month and the days left
// before the monthly renewal.
type UsagePace struct {
	Title   string
	Average string
	Since   string
	Days    string
	Until   string
}

// Pace is the member's pace in the current month.
func (b UsageBudget) Pace(ctx context.Context) UsagePace {
	month := monthName(ctx, b.Now)
	resets := b.Quota.Monthly.ResetsAt.In(b.Now.Location())
	days := max(int(math.Ceil(resets.Sub(b.Now).Hours()/24)), 1)
	return UsagePace{
		Title:   t(ctx, "usage.pace.title", month),
		Average: formatAmount(ctx, b.Quota.Monthly.Spent/int64(b.Now.Day()), b.Quota.Currency),
		Since:   t(ctx, "usage.pace.since", month),
		Days:    t(ctx, "usage.pace.days", days),
		Until:   t(ctx, "usage.pace.until", localDate(ctx, resets, b.Now)),
	}
}

// ModelTariff is the declared price of one model per million tokens. Its
// shares size the bars against the highest price listed.
type ModelTariff struct {
	Name                         string
	Known                        bool
	Free                         bool
	Prompt, Completion           string
	PromptShare, CompletionShare int
}

// ModelTariffs lists the prices of the models offered to the member, in the
// gateway's order.
func ModelTariffs(ctx context.Context, models []chatdomain.Model) []ModelTariff {
	offered := OfferedModels(models, "")
	labels := OfferedLabels(offered)
	highest := 0.0
	for _, model := range offered {
		if model.Price != nil {
			highest = max(highest, model.Price.Prompt, model.Price.Completion)
		}
	}
	share := func(price float64) int {
		if highest == 0 {
			return 0
		}
		return int(math.Round(price * 100 / highest))
	}
	tariffs := make([]ModelTariff, 0, len(offered))
	for _, model := range offered {
		tariff := ModelTariff{Name: labels[model.ID]}
		if price := model.Price; price != nil {
			tariff.Known = true
			tariff.Free = price.Prompt == 0 && price.Completion == 0
			tariff.Prompt = perMillionTokens(ctx, price.Prompt, price.Currency)
			tariff.Completion = perMillionTokens(ctx, price.Completion, price.Currency)
			tariff.PromptShare, tariff.CompletionShare = share(price.Prompt), share(price.Completion)
		}
		tariffs = append(tariffs, tariff)
	}
	return tariffs
}
