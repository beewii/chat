package components

import (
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
		{Label: "Aujourd'hui", Spent: "1,20 €", Resets: "Renouvelé le 1er janvier 2027", Limited: true, Exceeded: true, Budget: "1,00 €", Remains: "0,00 €", Max: 1_000_000, Value: 1_000_000},
		{Label: "En décembre", Spent: "1,50 €", Resets: "Renouvelé le 1er janvier 2027", Limited: true, Budget: "5,00 €", Remains: "3,50 €", Max: 5_000_000, Value: 1_500_000},
		{Label: "En 2026", Spent: "1,50 €", Resets: "Renouvelé le 1er janvier 2027"},
	}
	got := budget.Periods()
	if len(got) != len(want) {
		t.Fatalf("Periods() = %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("period %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if label := budget.SourceLabel(); label != "Votre part du budget de l'organisation" {
		t.Errorf("SourceLabel() = %q", label)
	}
	if date := frenchDate(time.Date(2026, 3, 15, 0, 0, 0, 0, paris), now); date != "15 mars" {
		t.Errorf("a date of the current year = %q", date)
	}
}
