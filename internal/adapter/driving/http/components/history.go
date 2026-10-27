package components

import (
	"context"
	"strconv"
	"time"

	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
)

// ConversationGroup is a run of the sidebar's conversations with the same
// recency.
type ConversationGroup struct {
	Key           string
	Label         string
	Conversations []ConversationLink
}

// GroupConversations splits conversations, most recent first, into today,
// the previous seven days and older ones, by calendar day in now's location.
// Empty groups are left out.
func GroupConversations(ctx context.Context, conversations []chatdomain.Conversation, now time.Time, href func(id string) string) []ConversationGroup {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	groups := []ConversationGroup{
		{Key: "today", Label: t(ctx, "history.group.today")},
		{Key: "week", Label: t(ctx, "history.group.week")},
		{Key: "older", Label: t(ctx, "history.group.older")},
	}
	for _, conversation := range conversations {
		group := &groups[2]
		switch updated := conversation.UpdatedAt.In(now.Location()); {
		case !updated.Before(today):
			group = &groups[0]
		case !updated.Before(today.AddDate(0, 0, -7)):
			group = &groups[1]
		}
		group.Conversations = append(group.Conversations, ConversationLink{ID: conversation.ID, Href: href(conversation.ID), Title: conversation.Title})
	}
	kept := groups[:0]
	for _, group := range groups {
		if len(group.Conversations) > 0 {
			kept = append(kept, group)
		}
	}
	return kept
}

// weekdayKeys and monthKeys are the message keys of the day and month names,
// indexed by time.Weekday and by time.Month minus one.
var (
	weekdayKeys = [...]string{"history.weekday.sunday", "history.weekday.monday", "history.weekday.tuesday", "history.weekday.wednesday",
		"history.weekday.thursday", "history.weekday.friday", "history.weekday.saturday"}
	monthKeys = [...]string{"history.month.january", "history.month.february", "history.month.march", "history.month.april",
		"history.month.may", "history.month.june", "history.month.july", "history.month.august", "history.month.september",
		"history.month.october", "history.month.november", "history.month.december"}
)

// monthName names the month of at in the request language.
func monthName(ctx context.Context, at time.Time) string {
	return t(ctx, monthKeys[at.Month()-1])
}

// localDate names a day such as "1er novembre" in French, with the year when
// it is not the current one.
func localDate(ctx context.Context, at, now time.Time) string {
	day := strconv.Itoa(at.Day())
	if at.Day() == 1 {
		day = t(ctx, "history.date.first_day")
	}
	if at.Year() != now.Year() {
		return t(ctx, "history.date.with_year", day, monthName(ctx, at), strconv.Itoa(at.Year()))
	}
	return t(ctx, "history.date", day, monthName(ctx, at))
}

// ConversationDate tells when a conversation was last active, in now's
// location: the time today, the weekday within the previous six days, then
// the date, with its year when it is not now's.
func ConversationDate(ctx context.Context, at, now time.Time) string {
	at = at.In(now.Location())
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	switch {
	case !at.Before(today):
		return t(ctx, "history.today_at", at.Format("15:04"))
	case !at.Before(today.AddDate(0, 0, -6)):
		return t(ctx, "history.weekday_at", t(ctx, weekdayKeys[at.Weekday()]), at.Format("15:04"))
	}
	return localDate(ctx, at, now)
}
