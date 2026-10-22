package components

import (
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
// Budget, what Remains of it, and Max and Value for its progress bar.
type UsagePeriod struct {
	Label    string
	Spent    string
	Resets   string
	Limited  bool
	Exceeded bool
	Budget   string
	Remains  string
	Max      int
	Value    int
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
		label  string
		period chatdomain.QuotaPeriod
	}{
		{"Aujourd'hui", quota.Daily},
		{"En " + frenchMonths[b.Now.Month()-1], quota.Monthly},
		{"En " + strconv.Itoa(b.Now.Year()), quota.Yearly},
	}
	periods := make([]UsagePeriod, 0, len(entries))
	for _, entry := range entries {
		view := UsagePeriod{Label: entry.label, Spent: formatAmount(entry.period.Spent, quota.Currency), Resets: "Renouvelé le " + frenchDate(entry.period.ResetsAt.In(b.Now.Location()), b.Now)}
		if remaining, ok := entry.period.Remaining(); ok {
			budget := *entry.period.Budget
			view.Limited = true
			view.Exceeded = remaining == 0
			view.Budget = formatAmount(budget, quota.Currency)
			view.Remains = formatAmount(remaining, quota.Currency)
			view.Max = int(max(budget, 1))
			view.Value = int(min(entry.period.Spent, budget))
		}
		periods = append(periods, view)
	}
	return periods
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
