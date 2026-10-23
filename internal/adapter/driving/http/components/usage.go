package components

import (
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
// draws; Of names the period in the gauge's label ("du jour").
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
// utilisés".
func (p UsagePeriod) RingLabel() string {
	return strconv.Itoa(p.Percent) + " % du budget " + p.Of + " utilisés"
}

// SourceLabel says where the budget comes from.
func (b UsageBudget) SourceLabel() string {
	switch b.Quota.Source {
	case chatdomain.QuotaPersonal:
		return "Budget personnel"
	case chatdomain.QuotaShared:
		return "Votre part du budget de l'organisation"
	default:
		return "Aucun budget personnel"
	}
}

// Periods are the day, month and year of the budget, in the server's time
// zone.
func (b UsageBudget) Periods() []UsagePeriod {
	quota := b.Quota
	entries := []struct {
		id, label, of string
		period        chatdomain.QuotaPeriod
	}{
		{"usage-day", "Aujourd'hui", "du jour", quota.Daily},
		{"usage-month", "En " + frenchMonths[b.Now.Month()-1], "du mois", quota.Monthly},
		{"usage-year", "En " + strconv.Itoa(b.Now.Year()), "de l'année", quota.Yearly},
	}
	periods := make([]UsagePeriod, 0, len(entries))
	for _, entry := range entries {
		periods = append(periods, b.period(entry.id, entry.label, entry.of, entry.period))
	}
	return periods
}

// Today is the day of the budget, which the sidebar previews.
func (b UsageBudget) Today() UsagePeriod {
	return b.period("usage-day", "Aujourd'hui", "du jour", b.Quota.Daily)
}

func (b UsageBudget) period(id, label, of string, period chatdomain.QuotaPeriod) UsagePeriod {
	currency := b.Quota.Currency
	view := UsagePeriod{ID: id, Label: label, Of: of, Spent: formatAmount(period.Spent, currency), Resets: "Renouvelé le " + frenchDate(period.ResetsAt.In(b.Now.Location()), b.Now)}
	if remaining, ok := period.Remaining(); ok {
		budget := *period.Budget
		view.Limited = true
		view.Exceeded = remaining == 0
		view.Budget = formatAmount(budget, currency)
		view.Remains = formatAmount(remaining, currency)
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
func (b UsageBudget) Pace() UsagePace {
	month := frenchMonths[b.Now.Month()-1]
	resets := b.Quota.Monthly.ResetsAt.In(b.Now.Location())
	days := max(int(math.Ceil(resets.Sub(b.Now).Hours()/24)), 1)
	count := strconv.Itoa(days) + " jours"
	if days == 1 {
		count = "1 jour"
	}
	return UsagePace{
		Title:   "Votre rythme en " + month,
		Average: formatAmount(b.Quota.Monthly.Spent/int64(b.Now.Day()), b.Quota.Currency),
		Since:   "par jour en moyenne depuis le 1er " + month,
		Days:    count,
		Until:   "avant le renouvellement du " + frenchDate(resets, b.Now),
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
func ModelTariffs(models []chatdomain.Model) []ModelTariff {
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
			tariff.Prompt = perMillionTokens(price.Prompt, price.Currency)
			tariff.Completion = perMillionTokens(price.Completion, price.Currency)
			tariff.PromptShare, tariff.CompletionShare = share(price.Prompt), share(price.Completion)
		}
		tariffs = append(tariffs, tariff)
	}
	return tariffs
}

// frenchDate names a day such as "1er novembre", with the year when it is
// not the current one.
func frenchDate(at, now time.Time) string {
	day := strconv.Itoa(at.Day())
	if at.Day() == 1 {
		day = "1er"
	}
	date := day + " " + frenchMonths[at.Month()-1]
	if at.Year() != now.Year() {
		date += " " + strconv.Itoa(at.Year())
	}
	return date
}
