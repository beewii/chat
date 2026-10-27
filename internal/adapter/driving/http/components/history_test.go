package components

import (
	"context"
	"reflect"
	"testing"
	"time"

	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
)

func TestGroupConversationsByCalendarDay(t *testing.T) {
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Skip("no time zone database")
	}
	now := time.Date(2026, 10, 21, 0, 30, 0, 0, paris)
	at := func(day, hour int) time.Time { return time.Date(2026, 10, day, hour, 0, 0, 0, paris) }
	conversations := []chatdomain.Conversation{
		{ID: "a", Title: "Minuit", UpdatedAt: at(21, 0)},
		// UTC on the previous day, today in Paris.
		{ID: "b", Title: "Hier soir UTC", UpdatedAt: time.Date(2026, 10, 20, 22, 15, 0, 0, time.UTC)},
		{ID: "c", Title: "Hier", UpdatedAt: at(20, 23)},
		{ID: "d", Title: "Il y a 7 jours", UpdatedAt: at(14, 0)},
		{ID: "e", Title: "Avant", UpdatedAt: at(13, 23)},
	}
	groups := GroupConversations(context.Background(), conversations, now, func(id string) string { return "/c/" + id })
	got := map[string][]string{}
	var keys []string
	for _, group := range groups {
		keys = append(keys, group.Key)
		for _, link := range group.Conversations {
			got[group.Key] = append(got[group.Key], link.ID+link.Href)
		}
	}
	want := map[string][]string{"today": {"a/c/a", "b/c/b"}, "week": {"c/c/c", "d/c/d"}, "older": {"e/c/e"}}
	if !reflect.DeepEqual(keys, []string{"today", "week", "older"}) || !reflect.DeepEqual(got, want) {
		t.Fatalf("groups = %v %v", keys, got)
	}
	if groups := GroupConversations(context.Background(), conversations[4:], now, func(string) string { return "" }); len(groups) != 1 || groups[0].Label != "Plus anciennes" {
		t.Fatalf("groups without recent conversations = %+v", groups)
	}
	if groups := GroupConversations(context.Background(), nil, now, func(string) string { return "" }); len(groups) != 0 {
		t.Fatalf("groups of nothing = %+v", groups)
	}
}

func TestConversationDate(t *testing.T) {
	now := time.Date(2026, 10, 21, 18, 0, 0, 0, time.UTC)
	for at, want := range map[time.Time]string{
		time.Date(2026, 10, 21, 10, 42, 0, 0, time.UTC): "Aujourd'hui, 10:42",
		time.Date(2026, 10, 19, 16, 20, 0, 0, time.UTC): "Lundi, 16:20",
		time.Date(2026, 10, 15, 9, 0, 0, 0, time.UTC):   "Jeudi, 09:00",
		time.Date(2026, 10, 14, 9, 0, 0, 0, time.UTC):   "14 octobre",
		time.Date(2026, 9, 1, 9, 0, 0, 0, time.UTC):     "1er septembre",
		time.Date(2025, 12, 24, 9, 0, 0, 0, time.UTC):   "24 décembre 2025",
	} {
		if got := ConversationDate(context.Background(), at, now); got != want {
			t.Errorf("ConversationDate(context.Background(), %v) = %q, want %q", at, got, want)
		}
	}
}
