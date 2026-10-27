package components

import (
	"context"
	"testing"
	"time"

	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
)

func TestUsagePeriodsNameTheirResetAndRemainder(t *testing.T) {
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Skip("no time zone database")
	}
	now := time.Date(2026, 12, 31, 20, 0, 0, 0, paris)
	daily, monthly := int64(1_000_000), int64(5_000_000)
	budget := UsageBudget{Now: now, Quota: chatdomain.Quota{Source: chatdomain.QuotaShared, Currency: "EUR",
		// Midnight UTC is already the next day in Paris.
		Daily:   chatdomain.QuotaPeriod{Budget: &daily, Spent: 1_200_000, ResetsAt: time.Date(2026, 12, 31, 23, 0, 0, 0, time.UTC)},
		Monthly: chatdomain.QuotaPeriod{Budget: &monthly, Spent: 1_500_000, ResetsAt: time.Date(2027, 1, 1, 0, 0, 0, 0, paris)},
		Yearly:  chatdomain.QuotaPeriod{Spent: 1_500_000, ResetsAt: time.Date(2027, 1, 1, 0, 0, 0, 0, paris)},
	}}
	want := []UsagePeriod{
		{ID: "usage-day", Label: "Aujourd'hui", Of: "du jour", Spent: "1,20 €", Resets: "Renouvelé le 1er janvier 2027", Limited: true, Exceeded: true, Budget: "1,00 €", Remains: "0,00 €", Percent: 100},
		{ID: "usage-month", Label: "En décembre", Of: "du mois", Spent: "1,50 €", Resets: "Renouvelé le 1er janvier 2027", Limited: true, Budget: "5,00 €", Remains: "3,50 €", Percent: 30},
		{ID: "usage-year", Label: "En 2026", Of: "de l'année", Spent: "1,50 €", Resets: "Renouvelé le 1er janvier 2027"},
	}
	got := budget.Periods(context.Background())
	if len(got) != len(want) {
		t.Fatalf("Periods() = %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("period %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if label := budget.SourceLabel(context.Background()); label != "Votre part du budget de l'organisation" {
		t.Errorf("SourceLabel() = %q", label)
	}
	if date := localDate(context.Background(), time.Date(2026, 3, 15, 0, 0, 0, 0, paris), now); date != "15 mars" {
		t.Errorf("a date of the current year = %q", date)
	}
	if today := budget.Today(context.Background()); today != want[0] {
		t.Errorf("Today() = %+v", today)
	}
	if got, want := (UsagePeriod{Percent: 21}).RingDashoffset(), "178.7"; got != want {
		t.Errorf("RingDashoffset() = %q, want %q", got, want)
	}
}

func TestUsagePaceAveragesTheMonthAndCountsTheDaysLeft(t *testing.T) {
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Skip("no time zone database")
	}
	budget := UsageBudget{Now: time.Date(2026, 10, 23, 14, 0, 0, 0, paris), Quota: chatdomain.Quota{Currency: "EUR",
		Monthly: chatdomain.QuotaPeriod{Spent: 31_280_000, ResetsAt: time.Date(2026, 11, 1, 0, 0, 0, 0, paris)},
	}}
	want := UsagePace{Title: "Votre rythme en octobre", Average: "1,36 €", Since: "par jour en moyenne depuis le 1er octobre", Days: "9 jours", Until: "avant le renouvellement du 1er novembre"}
	if got := budget.Pace(context.Background()); got != want {
		t.Fatalf("Pace() = %+v, want %+v", got, want)
	}
	budget.Now = time.Date(2026, 10, 31, 9, 0, 0, 0, paris)
	if got := budget.Pace(context.Background()).Days; got != "1 jour" {
		t.Fatalf("last day = %q", got)
	}
}

func TestModelTariffsCompareThePricesOfTheOfferedModels(t *testing.T) {
	models := []chatdomain.Model{
		{ID: "acme/large", Name: "Large", Price: &chatdomain.ModelPrice{Prompt: 0.0018, Completion: 0.0054, Currency: "EUR"}},
		{ID: "acme/small", Name: "Small", Price: &chatdomain.ModelPrice{Prompt: 0.00018, Completion: 0.00054, Currency: "EUR"}},
		{ID: "acme/latest", Name: "Large", Alias: true},
		{ID: "acme/free", Name: "Free", Price: &chatdomain.ModelPrice{Currency: "EUR"}},
		{ID: "acme/llama", Name: "Llama"},
	}
	want := []ModelTariff{
		{Name: "Large", Known: true, Prompt: "1,80 €", Completion: "5,40 €", PromptShare: 33, CompletionShare: 100},
		{Name: "Small", Known: true, Prompt: "0,18 €", Completion: "0,54 €", PromptShare: 3, CompletionShare: 10},
		{Name: "Free", Known: true, Free: true, Prompt: "0,00 €", Completion: "0,00 €"},
		{Name: "Llama"},
	}
	got := ModelTariffs(context.Background(), models)
	if len(got) != len(want) {
		t.Fatalf("ModelTariffs(context.Background()) = %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("tariff %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}
