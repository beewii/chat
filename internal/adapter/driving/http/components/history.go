package components

import (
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
func GroupConversations(conversations []chatdomain.Conversation, now time.Time, href func(id string) string) []ConversationGroup {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	groups := []ConversationGroup{
		{Key: "today", Label: "Aujourd'hui"},
		{Key: "week", Label: "7 derniers jours"},
		{Key: "older", Label: "Plus anciennes"},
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

var (
	frenchWeekdays = [...]string{"Dimanche", "Lundi", "Mardi", "Mercredi", "Jeudi", "Vendredi", "Samedi"}
	frenchMonths   = [...]string{"janvier", "février", "mars", "avril", "mai", "juin", "juillet", "août", "septembre", "octobre", "novembre", "décembre"}
)

// ConversationDate tells when a conversation was last active, in now's
// location: the time today, the weekday within the previous six days, then
// the date, with its year when it is not now's.
func ConversationDate(at, now time.Time) string {
	at = at.In(now.Location())
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	switch {
	case !at.Before(today):
		return "Aujourd'hui, " + at.Format("15:04")
	case !at.Before(today.AddDate(0, 0, -6)):
		return frenchWeekdays[at.Weekday()] + ", " + at.Format("15:04")
	}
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
