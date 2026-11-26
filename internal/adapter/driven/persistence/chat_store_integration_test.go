//go:build integration

package persistence

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	auth "github.com/beewii/chat/internal/core/auth/domain"
	chat "github.com/beewii/chat/internal/core/chat/domain"
	platform "github.com/beewii/chat/internal/core/platform/domain"
	"github.com/beewii/chat/internal/core/tenancy/domain"
)

func TestChatStoreRepliesArePrivateClaimedOnceAndOrdered(t *testing.T) {
	f := newPlatformStoreFixture(t)
	ctx := t.Context()
	owner := journalPool(t, f, "chat")
	app := journalPool(t, f, "chat_app")
	store := NewChatStore(app)
	tenant, err := f.store.CreateTenant(ctx, platform.Actor{PrincipalID: f.actor.ID, PlatformRole: "admin:platform"}, platform.CreateTenant{Slug: "chat", Name: "Chat", Domain: "chat.test", OwnerEmail: f.actor.Email})
	if err != nil {
		t.Fatal(err)
	}
	alice := chat.Owner{TenantID: tenant.ID}
	if err := owner.QueryRow(ctx, `SELECT o.id, u.id FROM organizations o JOIN users u ON u.tenant_id = o.tenant_id WHERE o.tenant_id = $1`, tenant.ID).Scan(&alice.OrganizationID, &alice.UserID); err != nil {
		t.Fatal(err)
	}

	first, pending, err := store.CreateConversation(ctx, alice, chat.NewConversation{Title: "First", Model: "acme/a"}, chat.MemberMessage{Content: "Hello"})
	if err != nil || pending.Status != chat.StatusPending || pending.Role != chat.RoleAssistant || pending.ID == 0 {
		t.Fatalf("CreateConversation() = %+v, %+v, %v", first, pending, err)
	}
	if _, err := store.SubmitMessage(ctx, alice, first.ID, chat.MemberMessage{Content: "Too soon"}); !errors.Is(err, chat.ErrReplyInProgress) {
		t.Fatalf("submit during a pending reply error = %v", err)
	}

	conversation, messages, stale, err := store.ClaimReply(ctx, alice, first.ID, pending.ID, time.Hour)
	if err != nil || stale == "" || conversation.Model != "acme/a" || len(messages) != 2 || messages[0].Content != "Hello" {
		t.Fatalf("ClaimReply() = %+v, %+v, %q, %v", conversation, messages, stale, err)
	}
	if _, _, token, err := store.ClaimReply(ctx, alice, first.ID, pending.ID, time.Hour); err != nil || token != "" {
		t.Fatalf("second claim = %q, %v, want refused while the lease runs", token, err)
	}
	_, _, token, err := store.ClaimReply(ctx, alice, first.ID, pending.ID, 0)
	if err != nil || token == "" || token == stale {
		t.Fatalf("claim after the lease = %q, %v", token, err)
	}
	// The generation whose lease expired no longer holds the reply.
	if late, err := store.FinishReply(ctx, alice, first.ID, pending.ID, stale, chat.Reply{Status: chat.StatusStopped, Content: "Stale"}); err != nil || late.Status != chat.StatusPending {
		t.Fatalf("finish with an expired claim = %+v, %v, want the reply left pending", late, err)
	}
	if late, err := store.FinishReply(ctx, alice, first.ID, pending.ID, "", chat.Reply{Status: chat.StatusStopped}); err != nil || late.Status != chat.StatusPending {
		t.Fatalf("finish without the claim = %+v, %v, want the reply left pending", late, err)
	}
	finished, err := store.FinishReply(ctx, alice, first.ID, pending.ID, token, chat.Reply{Status: chat.StatusFailed, Failure: chat.FailureContextTooLong, Content: "Half"})
	if err != nil || finished.Status != chat.StatusFailed || finished.Failure != chat.FailureContextTooLong || finished.Content != "Half" {
		t.Fatalf("FinishReply() = %+v, %v", finished, err)
	}
	again, err := store.FinishReply(ctx, alice, first.ID, pending.ID, token, chat.Reply{Status: chat.StatusComplete, Content: "Late"})
	if err != nil || !reflect.DeepEqual(again, finished) {
		t.Fatalf("finishing twice = %+v, %v, want the first final state", again, err)
	}
	if _, _, token, err := store.ClaimReply(ctx, alice, first.ID, pending.ID, 0); err != nil || token != "" {
		t.Fatalf("claim of a finished reply = %q, %v", token, err)
	}

	second, secondPending, err := store.CreateConversation(ctx, alice, chat.NewConversation{Title: "Second", Model: "acme/b"}, chat.MemberMessage{Content: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	next, err := store.SubmitMessage(ctx, alice, first.ID, chat.MemberMessage{Content: "Again", Model: "acme/a"})
	if err != nil || next.Status != chat.StatusPending {
		t.Fatalf("SubmitMessage() = %+v, %v", next, err)
	}
	if _, err := store.FinishReply(ctx, alice, first.ID, next.ID, "", chat.Reply{Status: chat.StatusStopped, Content: "Partial"}); err != nil {
		t.Fatal(err)
	}

	_, messages, err = store.Conversation(ctx, alice, first.ID)
	if err != nil || len(messages) != 4 {
		t.Fatalf("Conversation() = %+v, %v", messages, err)
	}
	want := []chat.Message{
		{Role: chat.RoleUser, Content: "Hello", Status: chat.StatusComplete},
		{Role: chat.RoleAssistant, Content: "Half", Status: chat.StatusFailed, Failure: chat.FailureContextTooLong},
		{Role: chat.RoleUser, Content: "Again", Status: chat.StatusComplete},
		{Role: chat.RoleAssistant, Content: "Partial", Status: chat.StatusStopped},
	}
	for i, message := range messages {
		if message.Role != want[i].Role || message.Content != want[i].Content || message.Status != want[i].Status || message.Failure != want[i].Failure {
			t.Fatalf("message %d = %+v, want %+v", i, message, want[i])
		}
		if i > 0 && message.ID <= messages[i-1].ID {
			t.Fatal("messages are not ordered")
		}
	}
	listed, err := store.ListConversations(ctx, alice, 10)
	if err != nil || len(listed) != 2 || listed[0].ID != first.ID || listed[1].ID != second.ID {
		t.Fatalf("ListConversations() = %+v, %v (the latest reply must move the first conversation up)", listed, err)
	}

	// Another member, another organization or another tenant sees nothing.
	strangers := map[string]chat.Owner{
		"member":       {TenantID: alice.TenantID, OrganizationID: alice.OrganizationID, UserID: "70000000-0000-0000-0000-000000000077"},
		"organization": {TenantID: alice.TenantID, OrganizationID: "70000000-0000-0000-0000-000000000078", UserID: alice.UserID},
	}
	otherTenant, err := f.store.CreateTenant(ctx, platform.Actor{PrincipalID: f.actor.ID, PlatformRole: "admin:platform"}, platform.CreateTenant{Slug: "chat-other", Name: "Other", Domain: "chat-other.test", OwnerEmail: f.actor.Email})
	if err != nil {
		t.Fatal(err)
	}
	strangers["tenant"] = chat.Owner{TenantID: otherTenant.ID, OrganizationID: alice.OrganizationID, UserID: alice.UserID}
	for name, stranger := range strangers {
		if _, _, err := store.Conversation(ctx, stranger, second.ID); !errors.Is(err, chat.ErrNotFound) {
			t.Errorf("%s read error = %v", name, err)
		}
		if _, err := store.SubmitMessage(ctx, stranger, first.ID, chat.MemberMessage{Content: "x"}); !errors.Is(err, chat.ErrNotFound) {
			t.Errorf("%s submit error = %v", name, err)
		}
		if _, _, _, err := store.ClaimReply(ctx, stranger, second.ID, secondPending.ID, 0); !errors.Is(err, chat.ErrNotFound) {
			t.Errorf("%s claim error = %v", name, err)
		}
		if _, err := store.FinishReply(ctx, stranger, first.ID, next.ID, "", chat.Reply{Status: chat.StatusStopped}); !errors.Is(err, chat.ErrNotFound) {
			t.Errorf("%s finish error = %v", name, err)
		}
		if listed, err := store.ListConversations(ctx, stranger, 10); err != nil || len(listed) != 0 {
			t.Errorf("%s list = %+v, %v", name, listed, err)
		}
		if _, _, err := store.CreateConversation(ctx, stranger, chat.NewConversation{Title: "Stolen", Model: "acme/a"}, chat.MemberMessage{Content: "x"}); !errors.Is(err, chat.ErrNotFound) {
			t.Errorf("%s create error = %v, want refused without a membership", name, err)
		}
	}
	if _, _, err := store.Conversation(ctx, alice, "not-a-uuid"); !errors.Is(err, chat.ErrNotFound) {
		t.Fatalf("malformed id error = %v", err)
	}
	if _, _, _, err := store.ClaimReply(ctx, alice, first.ID, 999999, 0); !errors.Is(err, chat.ErrNotFound) {
		t.Fatalf("unknown reply error = %v", err)
	}
	// A member message is not a reply.
	if _, _, _, err := store.ClaimReply(ctx, alice, first.ID, messages[0].ID, 0); !errors.Is(err, chat.ErrNotFound) {
		t.Fatalf("claiming a member message error = %v", err)
	}

	// Constraints reject what the core never produces, without a partial write.
	if _, _, err := store.CreateConversation(ctx, alice, chat.NewConversation{Title: strings.Repeat("t", 81), Model: "acme/a"}, chat.MemberMessage{Content: "x"}); err == nil || errors.Is(err, chat.ErrNotFound) {
		t.Fatalf("oversized title error = %v", err)
	}
	if _, err := store.FinishReply(ctx, alice, second.ID, secondPending.ID, "", chat.Reply{Status: chat.StatusComplete}); err == nil {
		t.Fatal("empty complete reply accepted")
	}
	if _, err := store.FinishReply(ctx, alice, second.ID, secondPending.ID, "", chat.Reply{Status: chat.StatusFailed}); err == nil {
		t.Fatal("failed reply without failure kind accepted")
	}
	if _, err := store.FinishReply(ctx, alice, second.ID, secondPending.ID, "", chat.Reply{Status: chat.StatusFailed, Failure: chat.Failure("unknown")}); err == nil {
		t.Fatal("unknown failure kind accepted")
	}
	if err := withTenant(ctx, app, tenant.ID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO chat_messages (tenant_id, conversation_id, role, status, content) VALUES ($1, $2, 'assistant', 'pending', '')`, tenant.ID, second.ID)
		return err
	}); err == nil {
		t.Fatal("a second pending reply was accepted")
	}
	if listed, _ := store.ListConversations(ctx, alice, 10); len(listed) != 2 {
		t.Fatalf("rejected writes left %d conversations", len(listed))
	}
}

// A conversation lives as long as the membership it belongs to: a pending
// member deletion freezes it, and removing the membership or purging the
// member removes it with its messages.
func TestChatStoreFollowsMembershipLifecycle(t *testing.T) {
	f := newPlatformStoreFixture(t)
	ctx := t.Context()
	owner := journalPool(t, f, "chat")
	provision := journalPool(t, f, "chat_provisioner")
	life := NewLifecycleStore(provision)
	tenancy := NewTenancyStore(provision)
	store := NewChatStore(journalPool(t, f, "chat_app"))
	tenant, err := f.store.CreateTenant(ctx, platform.Actor{PrincipalID: f.actor.ID, PlatformRole: "admin:platform"}, platform.CreateTenant{Slug: "chat-life", Name: "Chat life", Domain: "chat-life.test", OwnerEmail: f.actor.Email})
	if err != nil {
		t.Fatal(err)
	}
	var organizationID string
	if err := owner.QueryRow(ctx, `SELECT id FROM organizations WHERE tenant_id = $1`, tenant.ID).Scan(&organizationID); err != nil {
		t.Fatal(err)
	}
	remaining := func(userID string) int {
		t.Helper()
		var count int
		if err := owner.QueryRow(ctx, `SELECT (SELECT count(*) FROM chat_conversations WHERE user_id = $1) + (SELECT count(*) FROM chat_messages m JOIN chat_conversations c ON c.id = m.conversation_id WHERE c.user_id = $1)`, userID).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	member := func(userID string) chat.Owner {
		t.Helper()
		if _, err := NewUserStore(provision).EnsureUser(ctx, auth.ProvisioningActor(journalActor), auth.AccountProvisioning{TenantID: tenant.ID, UserID: userID, Email: userID + "@example.test", TenantRole: "member", Status: auth.AccountActive}, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := tenancy.EnsureOrganizationMembership(ctx, journalActor, domain.OrganizationMembership{TenantID: tenant.ID, OrganizationID: organizationID, UserID: userID, Role: domain.OrganizationRoleMember, Status: domain.StatusActive}, nil); err != nil {
			t.Fatal(err)
		}
		return chat.Owner{TenantID: tenant.ID, OrganizationID: organizationID, UserID: userID}
	}

	leaving := member("70000000-0000-0000-0000-000000000100")
	if _, _, err := store.CreateConversation(ctx, leaving, chat.NewConversation{Title: "Mine", Model: "acme/a"}, chat.MemberMessage{Content: "Hello"}); err != nil {
		t.Fatal(err)
	}
	if err := tenancy.DeleteMembership(ctx, journalActor, tenant.ID, organizationID, leaving.UserID, nil); err != nil {
		t.Fatal(err)
	}
	if count := remaining(leaving.UserID); count != 0 {
		t.Fatalf("chat rows after the membership was removed = %d", count)
	}

	purged := member("70000000-0000-0000-0000-000000000101")
	conversation, pending, err := store.CreateConversation(ctx, purged, chat.NewConversation{Title: "Mine", Model: "acme/a"}, chat.MemberMessage{Content: "Hello"})
	if err != nil {
		t.Fatal(err)
	}
	deletion, err := life.ScheduleDeletion(ctx, journalActor, "member", tenant.ID, purged.UserID, nil, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.FinishReply(ctx, purged, conversation.ID, pending.ID, "", chat.Reply{Status: chat.StatusStopped}); !errors.Is(err, chat.ErrNotFound) {
		t.Fatalf("write for a deleted member error = %v", err)
	}
	if err := store.RenameConversation(ctx, purged, conversation.ID, "Changed"); !errors.Is(err, chat.ErrNotFound) {
		t.Fatalf("rename for a deleted member error = %v", err)
	}
	if err := store.DeleteConversation(ctx, purged, conversation.ID); !errors.Is(err, chat.ErrNotFound) {
		t.Fatalf("delete for a deleted member error = %v", err)
	}
	if err := withTenant(ctx, journalPool(t, f, "chat_app"), tenant.ID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE chat_conversations SET title = 'Changed' WHERE id = $1`, conversation.ID)
		return err
	}); err == nil {
		t.Fatal("a conversation of a deleted member was changed")
	}
	if _, err := life.ConfirmExport(ctx, journalActor, "member", tenant.ID, purged.UserID, &domain.WriteCondition{UpdatedAtMicros: []int64{deletion.DeletedAt.UnixMicro()}}, strings.Repeat("a", 64)); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `UPDATE resource_deletions SET deleted_at = clock_timestamp() - interval '2 hours', purge_after = clock_timestamp() - interval '1 hour' WHERE resource_id = $1`, purged.UserID); err != nil {
		t.Fatal(err)
	}
	if count, err := NewLifecycleStore(journalPool(t, f, "chat_webhook")).PurgeDue(ctx); err != nil || count != 1 {
		t.Fatalf("member purge = %d, %v", count, err)
	}
	if count := remaining(purged.UserID); count != 0 {
		t.Fatalf("chat rows after purge = %d", count)
	}
}

func TestChatStoreRegeneratesOnlyTheLatestFinishedReply(t *testing.T) {
	f := newPlatformStoreFixture(t)
	ctx := t.Context()
	owner := journalPool(t, f, "chat")
	store := NewChatStore(journalPool(t, f, "chat_app"))
	tenant, err := f.store.CreateTenant(ctx, platform.Actor{PrincipalID: f.actor.ID, PlatformRole: "admin:platform"}, platform.CreateTenant{Slug: "chat-regen", Name: "Chat", Domain: "chat-regen.test", OwnerEmail: f.actor.Email})
	if err != nil {
		t.Fatal(err)
	}
	alice := chat.Owner{TenantID: tenant.ID}
	if err := owner.QueryRow(ctx, `SELECT o.id, u.id FROM organizations o JOIN users u ON u.tenant_id = o.tenant_id WHERE o.tenant_id = $1`, tenant.ID).Scan(&alice.OrganizationID, &alice.UserID); err != nil {
		t.Fatal(err)
	}
	conversation, first, err := store.CreateConversation(ctx, alice, chat.NewConversation{Title: "Regen", Model: "acme/a"}, chat.MemberMessage{Content: "Hello"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.RegenerateReply(ctx, alice, conversation.ID, first.ID); !errors.Is(err, chat.ErrReplyInProgress) {
		t.Fatalf("regenerating a pending reply error = %v", err)
	}
	if _, err := store.FinishReply(ctx, alice, conversation.ID, first.ID, "", chat.Reply{Status: chat.StatusFailed, Failure: chat.FailureUnavailable, Content: "Half"}); err != nil {
		t.Fatal(err)
	}
	regenerated, err := store.RegenerateReply(ctx, alice, conversation.ID, first.ID)
	if err != nil || regenerated.ID <= first.ID || regenerated.Status != chat.StatusPending || regenerated.Content != "" || regenerated.Failure != chat.FailureNone {
		t.Fatalf("RegenerateReply() = %+v, %v", regenerated, err)
	}
	// The old reply is gone: a generation still holding it cannot finish it.
	if _, err := store.FinishReply(ctx, alice, conversation.ID, first.ID, "", chat.Reply{Status: chat.StatusComplete, Content: "Stale"}); !errors.Is(err, chat.ErrNotFound) {
		t.Fatalf("finishing the replaced reply error = %v", err)
	}
	if _, messages, _ := store.Conversation(ctx, alice, conversation.ID); len(messages) != 2 || messages[1].ID != regenerated.ID {
		t.Fatalf("messages after regenerate = %+v", messages)
	}
	if _, err := store.FinishReply(ctx, alice, conversation.ID, regenerated.ID, "", chat.Reply{Status: chat.StatusComplete, Content: "Done"}); err != nil {
		t.Fatal(err)
	}
	second, err := store.SubmitMessage(ctx, alice, conversation.ID, chat.MemberMessage{Content: "Again", Model: "acme/a"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.FinishReply(ctx, alice, conversation.ID, second.ID, "", chat.Reply{Status: chat.StatusComplete, Content: "Later"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RegenerateReply(ctx, alice, conversation.ID, first.ID); !errors.Is(err, chat.ErrNotLatestReply) {
		t.Fatalf("regenerating an older reply error = %v", err)
	}
	if _, err := store.RegenerateReply(ctx, alice, conversation.ID, second.ID-1); !errors.Is(err, chat.ErrNotLatestReply) {
		t.Fatalf("regenerating a member message error = %v", err)
	}
	stranger := chat.Owner{TenantID: alice.TenantID, OrganizationID: alice.OrganizationID, UserID: "70000000-0000-0000-0000-000000000077"}
	if _, err := store.RegenerateReply(ctx, stranger, conversation.ID, second.ID); !errors.Is(err, chat.ErrNotFound) {
		t.Fatalf("stranger regenerate error = %v", err)
	}
}

// Search matches titles literally, ignoring case; rename keeps the place of a
// conversation in the list; delete removes its messages. Each is private to
// its owner.
func TestChatStoreSearchesRenamesAndDeletesConversations(t *testing.T) {
	f := newPlatformStoreFixture(t)
	ctx := t.Context()
	owner := journalPool(t, f, "chat")
	store := NewChatStore(journalPool(t, f, "chat_app"))
	tenant, err := f.store.CreateTenant(ctx, platform.Actor{PrincipalID: f.actor.ID, PlatformRole: "admin:platform"}, platform.CreateTenant{Slug: "chat-history", Name: "Chat history", Domain: "chat-history.test", OwnerEmail: f.actor.Email})
	if err != nil {
		t.Fatal(err)
	}
	alice := chat.Owner{TenantID: tenant.ID}
	if err := owner.QueryRow(ctx, `SELECT o.id, u.id FROM organizations o JOIN users u ON u.tenant_id = o.tenant_id WHERE o.tenant_id = $1`, tenant.ID).Scan(&alice.OrganizationID, &alice.UserID); err != nil {
		t.Fatal(err)
	}
	create := func(title string) chat.Conversation {
		t.Helper()
		conversation, _, err := store.CreateConversation(ctx, alice, chat.NewConversation{Title: title, Model: "acme/a"}, chat.MemberMessage{Content: "Hello"})
		if err != nil {
			t.Fatal(err)
		}
		return conversation
	}
	budget, discount, underscore, backslash := create("Budget ÉTÉ 2026"), create("Remise de 50% sur tout"), create("snake_case"), create(`C:\temp`)
	titles := func(conversations []chat.Conversation) []string {
		names := make([]string, len(conversations))
		for i, conversation := range conversations {
			names[i] = conversation.Title
		}
		return names
	}
	for query, want := range map[string][]string{
		"budget été": {budget.Title},
		"50%":        {discount.Title},
		"%":          {discount.Title},
		"_":          {underscore.Title},
		`\`:          {backslash.Title},
		"absent":     {},
	} {
		found, err := store.SearchConversations(ctx, alice, query, 10)
		if err != nil || !reflect.DeepEqual(titles(found), want) && !(len(found) == 0 && len(want) == 0) {
			t.Errorf("SearchConversations(%q) = %q, %v, want %q", query, titles(found), err, want)
		}
	}
	if found, err := store.SearchConversations(ctx, alice, "e", 2); err != nil || len(found) != 2 || found[0].ID != backslash.ID {
		t.Fatalf("bounded search = %q, %v, want the 2 most recent first", titles(found), err)
	}

	before, _ := store.ListConversations(ctx, alice, 10)
	if err := store.RenameConversation(ctx, alice, budget.ID, "Budget renommé"); err != nil {
		t.Fatal(err)
	}
	after, _ := store.ListConversations(ctx, alice, 10)
	if len(after) != len(before) || after[len(after)-1].ID != budget.ID || after[len(after)-1].Title != "Budget renommé" || !after[len(after)-1].UpdatedAt.Equal(before[len(before)-1].UpdatedAt) {
		t.Fatalf("list after rename = %+v, want the renamed conversation kept in place", after)
	}

	stranger := chat.Owner{TenantID: alice.TenantID, OrganizationID: alice.OrganizationID, UserID: "70000000-0000-0000-0000-000000000077"}
	if found, err := store.SearchConversations(ctx, stranger, "Budget", 10); err != nil || len(found) != 0 {
		t.Fatalf("stranger search = %q, %v", titles(found), err)
	}
	if err := store.RenameConversation(ctx, stranger, discount.ID, "Volé"); !errors.Is(err, chat.ErrNotFound) {
		t.Fatalf("stranger rename error = %v", err)
	}
	if err := store.DeleteConversation(ctx, stranger, discount.ID); !errors.Is(err, chat.ErrNotFound) {
		t.Fatalf("stranger delete error = %v", err)
	}
	if err := store.RenameConversation(ctx, alice, discount.ID, strings.Repeat("t", 81)); err == nil {
		t.Fatal("oversized title accepted")
	}

	if err := store.DeleteConversation(ctx, alice, discount.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Conversation(ctx, alice, discount.ID); !errors.Is(err, chat.ErrNotFound) {
		t.Fatalf("deleted conversation read error = %v", err)
	}
	var messages int
	if err := owner.QueryRow(ctx, `SELECT count(*) FROM chat_messages WHERE conversation_id = $1`, discount.ID).Scan(&messages); err != nil || messages != 0 {
		t.Fatalf("messages left after delete = %d, %v", messages, err)
	}
	if err := store.DeleteConversation(ctx, alice, discount.ID); !errors.Is(err, chat.ErrNotFound) {
		t.Fatalf("second delete error = %v", err)
	}
}

// Documents are kept with their message, in order, read back with the
// conversation and its claim, private to the tenant, and removed with it.
func TestChatStoreKeepsDocumentsWithTheirMessage(t *testing.T) {
	f := newPlatformStoreFixture(t)
	ctx := t.Context()
	owner := journalPool(t, f, "chat")
	app := journalPool(t, f, "chat_app")
	store := NewChatStore(app)
	tenant, err := f.store.CreateTenant(ctx, platform.Actor{PrincipalID: f.actor.ID, PlatformRole: "admin:platform"}, platform.CreateTenant{Slug: "chat-documents", Name: "Chat documents", Domain: "chat-documents.test", OwnerEmail: f.actor.Email})
	if err != nil {
		t.Fatal(err)
	}
	alice := chat.Owner{TenantID: tenant.ID}
	if err := owner.QueryRow(ctx, `SELECT o.id, u.id FROM organizations o JOIN users u ON u.tenant_id = o.tenant_id WHERE o.tenant_id = $1`, tenant.ID).Scan(&alice.OrganizationID, &alice.UserID); err != nil {
		t.Fatal(err)
	}
	documents := []chat.Document{
		{Name: "notes.txt", Format: chat.DocumentText, SizeBytes: 12, Text: "Bonjour Jean"},
		{Name: "clients.csv", Format: chat.DocumentCSV, SizeBytes: 9, Text: "nom\nJean"},
		{Name: "lettre.docx", Format: chat.DocumentDOCX, SizeBytes: 5086, Text: "Compte rendu"},
		{Name: "lettre.odt", Format: chat.DocumentODT, SizeBytes: 9531, Text: "Compte rendu"},
		{Name: "lettre.pdf", Format: chat.DocumentPDF, SizeBytes: 14805, Text: "Compte rendu"},
	}
	conversation, reply, err := store.CreateConversation(ctx, alice, chat.NewConversation{Title: "Docs", Model: "acme/a"}, chat.MemberMessage{Content: "Résume", Documents: documents})
	if err != nil {
		t.Fatal(err)
	}
	_, claimed, token, err := store.ClaimReply(ctx, alice, conversation.ID, reply.ID, time.Hour)
	if err != nil || token == "" || !reflect.DeepEqual(claimed[0].Documents, documents) || claimed[1].Documents != nil {
		t.Fatalf("claimed messages = %+v, %v", claimed, err)
	}
	if _, err := store.FinishReply(ctx, alice, conversation.ID, reply.ID, token, chat.Reply{Status: chat.StatusComplete, Content: "Lu"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SubmitMessage(ctx, alice, conversation.ID, chat.MemberMessage{Content: "Sans document", Model: "acme/a"}); err != nil {
		t.Fatal(err)
	}
	_, messages, err := store.Conversation(ctx, alice, conversation.ID)
	if err != nil || len(messages) != 4 || !reflect.DeepEqual(messages[0].Documents, documents) || messages[2].Documents != nil {
		t.Fatalf("Conversation() = %+v, %v", messages, err)
	}

	// The constraints refuse what the core never produces, without a partial
	// write.
	six := make([]chat.Document, 6)
	for i := range six {
		six[i] = chat.Document{Name: "a.txt", Format: chat.DocumentText, Text: "a"}
	}
	for name, invalid := range map[string][]chat.Document{
		"sixth document": six,
		"other format":   {{Name: "a.xlsx", Format: "xlsx", Text: "a"}},
		"empty text":     {{Name: "a.txt", Format: chat.DocumentText}},
		"empty name":     {{Format: chat.DocumentText, Text: "a"}},
		"oversized text": {{Name: "a.txt", Format: chat.DocumentText, Text: strings.Repeat("a", 1048577)}},
	} {
		if _, _, err := store.CreateConversation(ctx, alice, chat.NewConversation{Title: "Refusé", Model: "acme/a"}, chat.MemberMessage{Content: "x", Documents: invalid}); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if listed, _ := store.ListConversations(ctx, alice, 10); len(listed) != 1 {
		t.Fatalf("refused documents left %d conversations", len(listed))
	}

	// Another tenant reads no document, and cannot attach one to this
	// tenant's message.
	other, err := f.store.CreateTenant(ctx, platform.Actor{PrincipalID: f.actor.ID, PlatformRole: "admin:platform"}, platform.CreateTenant{Slug: "chat-documents-other", Name: "Other", Domain: "chat-documents-other.test", OwnerEmail: f.actor.Email})
	if err != nil {
		t.Fatal(err)
	}
	if err := withTenant(ctx, app, other.ID, func(tx pgx.Tx) error {
		var count int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM chat_attachments`).Scan(&count); err != nil || count != 0 {
			t.Errorf("another tenant reads %d documents, %v", count, err)
		}
		_, err := tx.Exec(ctx, `INSERT INTO chat_attachments (tenant_id, message_id, position, name, format, size_bytes, text) VALUES ($1, $2, 3, 'x.txt', 'txt', 1, 'x')`, tenant.ID, messages[0].ID)
		return err
	}); err == nil {
		t.Fatal("another tenant attached a document")
	}

	if err := store.DeleteConversation(ctx, alice, conversation.ID); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := owner.QueryRow(ctx, `SELECT count(*) FROM chat_attachments WHERE tenant_id = $1`, tenant.ID).Scan(&left); err != nil || left != 0 {
		t.Fatalf("documents left after delete = %d, %v", left, err)
	}
}

func TestChatStoreHoldsAMessageForReview(t *testing.T) {
	f := newPlatformStoreFixture(t)
	ctx := t.Context()
	owner := journalPool(t, f, "chat")
	app := journalPool(t, f, "chat_app")
	store := NewChatStore(app)
	tenant, err := f.store.CreateTenant(ctx, platform.Actor{PrincipalID: f.actor.ID, PlatformRole: "admin:platform"}, platform.CreateTenant{Slug: "chat-review", Name: "Chat review", Domain: "chat-review.test", OwnerEmail: f.actor.Email})
	if err != nil {
		t.Fatal(err)
	}
	alice := chat.Owner{TenantID: tenant.ID}
	if err := owner.QueryRow(ctx, `SELECT o.id, u.id FROM organizations o JOIN users u ON u.tenant_id = o.tenant_id WHERE o.tenant_id = $1`, tenant.ID).Scan(&alice.OrganizationID, &alice.UserID); err != nil {
		t.Fatal(err)
	}
	replacements := []chat.Replacement{
		{Kind: chat.ReplacementPerson, Original: "Jean", Replacement: "⟦PERSON_1_a⟧"},
		{Kind: chat.ReplacementSecret, Replacement: "⟦API_KEY_REDACTED⟧"},
	}
	held := chat.MemberMessage{
		Content:      "Jean, voici sk-123",
		Preview:      "⟦PERSON_1_a⟧, voici ⟦API_KEY_REDACTED⟧",
		Replacements: replacements,
		Documents:    []chat.Document{{Name: "cv.txt", Format: chat.DocumentText, SizeBytes: 4, Text: "Jean", Preview: "⟦PERSON_1_a⟧"}},
		Held:         true,
	}

	conversation, message, err := store.CreateConversation(ctx, alice, chat.NewConversation{Title: "Retenu", Model: "acme/a"}, held)
	if err != nil || message.Status != chat.StatusReview || message.Preview != held.Preview || !reflect.DeepEqual(message.Replacements, replacements) {
		t.Fatalf("CreateConversation() = %+v, %v", message, err)
	}
	_, messages, err := store.Conversation(ctx, alice, conversation.ID)
	if err != nil || len(messages) != 1 || messages[0].Status != chat.StatusReview || !reflect.DeepEqual(messages[0].Documents, held.Documents) {
		t.Fatalf("held conversation = %+v, %v, want the held message alone with its previews", messages, err)
	}
	if _, err := store.SubmitMessage(ctx, alice, conversation.ID, chat.MemberMessage{Content: "Autre"}); !errors.Is(err, chat.ErrReviewPending) {
		t.Fatalf("submit while held error = %v, want ErrReviewPending", err)
	}
	if _, err := store.SubmitMessage(ctx, alice, conversation.ID, held); !errors.Is(err, chat.ErrReviewPending) {
		t.Fatalf("second held message error = %v, want ErrReviewPending", err)
	}

	reply, err := store.ConfirmMessage(ctx, alice, conversation.ID, message.ID)
	if err != nil || reply.Status != chat.StatusPending || reply.Role != chat.RoleAssistant {
		t.Fatalf("ConfirmMessage() = %+v, %v", reply, err)
	}
	_, messages, err = store.Conversation(ctx, alice, conversation.ID)
	if err != nil || len(messages) != 2 || messages[0].Status != chat.StatusComplete || messages[0].Preview != "" || messages[0].Documents[0].Preview != "" ||
		!reflect.DeepEqual(messages[0].Replacements, replacements) {
		t.Fatalf("confirmed conversation = %+v, %v, want the message sent without previews, with its replacements", messages, err)
	}
	if _, err := store.ConfirmMessage(ctx, alice, conversation.ID, message.ID); !errors.Is(err, chat.ErrNoReview) {
		t.Fatalf("second confirm error = %v, want ErrNoReview", err)
	}
	if _, err := store.WithdrawMessage(ctx, alice, conversation.ID, message.ID); !errors.Is(err, chat.ErrNoReview) {
		t.Fatalf("withdraw of a sent message error = %v, want ErrNoReview", err)
	}

	// A held message after others is withdrawn alone; a held first message
	// takes its conversation with it.
	_, _, token, err := store.ClaimReply(ctx, alice, conversation.ID, reply.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.FinishReply(ctx, alice, conversation.ID, reply.ID, token, chat.Reply{Status: chat.StatusComplete, Content: "Lu"}); err != nil {
		t.Fatal(err)
	}
	held.Model = "acme/a"
	later, err := store.SubmitMessage(ctx, alice, conversation.ID, held)
	if err != nil || later.Status != chat.StatusReview {
		t.Fatalf("SubmitMessage(held) = %+v, %v", later, err)
	}
	draft, err := store.WithdrawMessage(ctx, alice, conversation.ID, later.ID)
	if err != nil || draft.Content != held.Content || draft.Model != "acme/a" || draft.ConversationDeleted || !reflect.DeepEqual(draft.Documents, []string{"cv.txt"}) {
		t.Fatalf("WithdrawMessage() = %+v, %v", draft, err)
	}
	if _, messages, err := store.Conversation(ctx, alice, conversation.ID); err != nil || len(messages) != 2 {
		t.Fatalf("conversation after withdrawal = %+v, %v, want the two sent messages", messages, err)
	}
	only, first, err := store.CreateConversation(ctx, alice, chat.NewConversation{Title: "Seul", Model: "acme/b"}, held)
	if err != nil {
		t.Fatal(err)
	}
	draft, err = store.WithdrawMessage(ctx, alice, only.ID, first.ID)
	if err != nil || !draft.ConversationDeleted || draft.Model != "acme/b" {
		t.Fatalf("WithdrawMessage() of a first message = %+v, %v", draft, err)
	}
	if _, _, err := store.Conversation(ctx, alice, only.ID); !errors.Is(err, chat.ErrNotFound) {
		t.Fatalf("conversation of a withdrawn first message error = %v, want it gone", err)
	}

	// The constraints refuse a preview outside a held message.
	err = withTenant(ctx, app, tenant.ID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE chat_messages SET preview = 'x' WHERE id = $1`, message.ID)
		if err == nil && tag.RowsAffected() == 0 {
			t.Error("the sent message was not found")
		}
		return err
	})
	if err == nil {
		t.Error("a sent message accepted a preview")
	}
}

func TestChatStoreKeepsTheCollectionOfAConversation(t *testing.T) {
	f := newPlatformStoreFixture(t)
	ctx := t.Context()
	owner := journalPool(t, f, "chat")
	app := journalPool(t, f, "chat_app")
	store := NewChatStore(app)
	tenant, err := f.store.CreateTenant(ctx, platform.Actor{PrincipalID: f.actor.ID, PlatformRole: "admin:platform"}, platform.CreateTenant{Slug: "chat-collection", Name: "Chat collection", Domain: "chat-collection.test", OwnerEmail: f.actor.Email})
	if err != nil {
		t.Fatal(err)
	}
	alice := chat.Owner{TenantID: tenant.ID}
	if err := owner.QueryRow(ctx, `SELECT o.id, u.id FROM organizations o JOIN users u ON u.tenant_id = o.tenant_id WHERE o.tenant_id = $1`, tenant.ID).Scan(&alice.OrganizationID, &alice.UserID); err != nil {
		t.Fatal(err)
	}
	policies := &chat.Collection{ID: "21111111-2222-4333-8444-555555555555", Name: "Politiques été"}

	linked, reply, err := store.CreateConversation(ctx, alice, chat.NewConversation{Title: "Lié", Model: "acme/a", Collection: policies}, chat.MemberMessage{Content: "Bonjour"})
	if err != nil || !reflect.DeepEqual(linked.Collection, policies) {
		t.Fatalf("CreateConversation() = %+v, %v", linked, err)
	}
	unlinked, _, err := store.CreateConversation(ctx, alice, chat.NewConversation{Title: "Seul", Model: "acme/a"}, chat.MemberMessage{Content: "Bonjour"})
	if err != nil || unlinked.Collection != nil {
		t.Fatalf("unlinked CreateConversation() = %+v, %v", unlinked, err)
	}

	// A reply and a further message addressed to the same collection leave
	// the link as it was.
	_, _, token, err := store.ClaimReply(ctx, alice, linked.ID, reply.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.FinishReply(ctx, alice, linked.ID, reply.ID, token, chat.Reply{Status: chat.StatusComplete, Content: "Lu"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SubmitMessage(ctx, alice, linked.ID, chat.MemberMessage{Content: "Encore", Model: "acme/a", Collection: policies}); err != nil {
		t.Fatal(err)
	}
	if read, _, err := store.Conversation(ctx, alice, linked.ID); err != nil || !reflect.DeepEqual(read.Collection, policies) {
		t.Fatalf("Conversation() = %+v, %v", read, err)
	}
	conversations, err := store.ListConversations(ctx, alice, 10)
	if err != nil || len(conversations) != 2 {
		t.Fatalf("ListConversations() = %+v, %v", conversations, err)
	}
	for _, conversation := range conversations {
		if want := map[string]*chat.Collection{linked.ID: policies, unlinked.ID: nil}[conversation.ID]; !reflect.DeepEqual(conversation.Collection, want) {
			t.Fatalf("listed %s with collection %+v, want %+v", conversation.ID, conversation.Collection, want)
		}
	}

	// A held first message withdrawn gives its collection back with the
	// draft.
	held, first, err := store.CreateConversation(ctx, alice, chat.NewConversation{Title: "Retenu", Model: "acme/b", Collection: policies}, chat.MemberMessage{Content: "Jean", Preview: "⟦PERSON_1_a⟧", Replacements: []chat.Replacement{{Kind: chat.ReplacementPerson, Original: "Jean", Replacement: "⟦PERSON_1_a⟧"}}, Held: true})
	if err != nil {
		t.Fatal(err)
	}
	if draft, err := store.WithdrawMessage(ctx, alice, held.ID, first.ID); err != nil || !draft.ConversationDeleted || !reflect.DeepEqual(draft.Collection, policies) {
		t.Fatalf("WithdrawMessage() = %+v, %v", draft, err)
	}

	// Half a link is refused.
	err = withTenant(ctx, app, tenant.ID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE chat_conversations SET collection_name = NULL WHERE id = $1`, linked.ID)
		return err
	})
	if err == nil {
		t.Error("a conversation kept a collection identifier without its name")
	}
}

func TestChatStoreKeepsTheCitationsOfAReply(t *testing.T) {
	f := newPlatformStoreFixture(t)
	ctx := t.Context()
	owner := journalPool(t, f, "chat")
	app := journalPool(t, f, "chat_app")
	store := NewChatStore(app)
	tenant, err := f.store.CreateTenant(ctx, platform.Actor{PrincipalID: f.actor.ID, PlatformRole: "admin:platform"}, platform.CreateTenant{Slug: "chat-citations", Name: "Chat citations", Domain: "chat-citations.test", OwnerEmail: f.actor.Email})
	if err != nil {
		t.Fatal(err)
	}
	alice := chat.Owner{TenantID: tenant.ID}
	if err := owner.QueryRow(ctx, `SELECT o.id, u.id FROM organizations o JOIN users u ON u.tenant_id = o.tenant_id WHERE o.tenant_id = $1`, tenant.ID).Scan(&alice.OrganizationID, &alice.UserID); err != nil {
		t.Fatal(err)
	}
	citations := []chat.Citation{
		{Number: 1, DocumentName: "voyage.md", DocumentPath: "politiques/voyage.md", SourceName: "Documents S3", CollectionName: "Politiques"},
		{Number: 3, DocumentName: "frais.md", DocumentPath: "politiques/frais.md", SourceName: "Documents S3", CollectionName: "Politiques"},
	}
	conversation, reply, err := store.CreateConversation(ctx, alice, chat.NewConversation{Title: "Cité", Model: "acme/a", Collection: &chat.Collection{ID: "c", Name: "Politiques"}}, chat.MemberMessage{Content: "Voyage ?"})
	if err != nil {
		t.Fatal(err)
	}
	finish := func(reply chat.Message, final chat.Reply) chat.Message {
		t.Helper()
		_, _, token, err := store.ClaimReply(ctx, alice, conversation.ID, reply.ID, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		// A finisher whose claim was taken over stores nothing.
		if stale, err := store.FinishReply(ctx, alice, conversation.ID, reply.ID, "00000000-0000-0000-0000-000000000000", final); err != nil || stale.Status != chat.StatusPending || len(stale.Citations) != 0 {
			t.Fatalf("stale FinishReply() = %+v, %v", stale, err)
		}
		finished, err := store.FinishReply(ctx, alice, conversation.ID, reply.ID, token, final)
		if err != nil {
			t.Fatal(err)
		}
		return finished
	}
	finished := finish(reply, chat.Reply{Status: chat.StatusComplete, Content: "Par le bureau [1], au forfait [3].", Citations: citations})
	if !reflect.DeepEqual(finished.Citations, citations) {
		t.Fatalf("FinishReply() citations = %+v", finished.Citations)
	}
	_, messages, err := store.Conversation(ctx, alice, conversation.ID)
	if err != nil || len(messages) != 2 || !reflect.DeepEqual(messages[1].Citations, citations) || messages[0].Citations != nil {
		t.Fatalf("Conversation() = %+v, %v", messages, err)
	}

	// Regenerating the reply removes its references with it, and the RAG
	// failures can be stored.
	regenerated, err := store.RegenerateReply(ctx, alice, conversation.ID, finished.ID)
	if err != nil {
		t.Fatal(err)
	}
	if failed := finish(regenerated, chat.Reply{Status: chat.StatusFailed, Failure: chat.FailureCollectionUnreadable}); failed.Failure != chat.FailureCollectionUnreadable || failed.Citations != nil {
		t.Fatalf("failed reply = %+v", failed)
	}
	countCitations := func() int {
		t.Helper()
		var count int
		if err := withTenant(ctx, app, tenant.ID, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT count(*) FROM chat_message_citations`).Scan(&count)
		}); err != nil {
			t.Fatal(err)
		}
		return count
	}
	if n := countCitations(); n != 0 {
		t.Fatalf("%d references outlived their regenerated reply", n)
	}
	regenerated, err = store.RegenerateReply(ctx, alice, conversation.ID, regenerated.ID)
	if err != nil {
		t.Fatal(err)
	}
	if failed := finish(regenerated, chat.Reply{Status: chat.StatusFailed, Failure: chat.FailureRAGUnavailable}); failed.Failure != chat.FailureRAGUnavailable {
		t.Fatalf("failed reply = %+v", failed)
	}
	regenerated, err = store.RegenerateReply(ctx, alice, conversation.ID, regenerated.ID)
	if err != nil {
		t.Fatal(err)
	}
	finish(regenerated, chat.Reply{Status: chat.StatusComplete, Content: "[1]", Citations: citations[:1]})

	// Another tenant reads none, and deleting the conversation removes them.
	if err := withTenant(ctx, app, "00000000-0000-0000-0000-000000000001", func(tx pgx.Tx) error {
		var count int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM chat_message_citations`).Scan(&count); err != nil || count != 0 {
			t.Errorf("another tenant reads %d references: %v", count, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteConversation(ctx, alice, conversation.ID); err != nil {
		t.Fatal(err)
	}
	if n := countCitations(); n != 0 {
		t.Fatalf("%d references outlived their conversation", n)
	}
}

func TestChatStoreKeepsTheModelThatServedAReply(t *testing.T) {
	f := newPlatformStoreFixture(t)
	ctx := t.Context()
	owner := journalPool(t, f, "chat")
	app := journalPool(t, f, "chat_app")
	store := NewChatStore(app)
	tenant, err := f.store.CreateTenant(ctx, platform.Actor{PrincipalID: f.actor.ID, PlatformRole: "admin:platform"}, platform.CreateTenant{Slug: "chat-served", Name: "Chat served", Domain: "chat-served.test", OwnerEmail: f.actor.Email})
	if err != nil {
		t.Fatal(err)
	}
	alice := chat.Owner{TenantID: tenant.ID}
	if err := owner.QueryRow(ctx, `SELECT o.id, u.id FROM organizations o JOIN users u ON u.tenant_id = o.tenant_id WHERE o.tenant_id = $1`, tenant.ID).Scan(&alice.OrganizationID, &alice.UserID); err != nil {
		t.Fatal(err)
	}
	conversation, reply, err := store.CreateConversation(ctx, alice, chat.NewConversation{Title: "Routé", Model: "org/default-smart"}, chat.MemberMessage{Content: "Salut, ça va ?"})
	if err != nil {
		t.Fatal(err)
	}
	_, _, token, err := store.ClaimReply(ctx, alice, conversation.ID, reply.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	final := chat.Reply{Status: chat.StatusComplete, Content: "Ça va, merci.", ServedModel: "qwen3:8b"}
	if stale, err := store.FinishReply(ctx, alice, conversation.ID, reply.ID, "00000000-0000-0000-0000-000000000000", final); err != nil || stale.ServedModel != "" {
		t.Fatalf("stale FinishReply() = %+v, %v", stale, err)
	}
	if finished, err := store.FinishReply(ctx, alice, conversation.ID, reply.ID, token, final); err != nil || finished.ServedModel != "qwen3:8b" {
		t.Fatalf("FinishReply() = %+v, %v", finished, err)
	}
	_, messages, err := store.Conversation(ctx, alice, conversation.ID)
	if err != nil || len(messages) != 2 || messages[0].ServedModel != "" || messages[1].ServedModel != "qwen3:8b" {
		t.Fatalf("Conversation() = %+v, %v", messages, err)
	}

	// Only a reply names the model that served it.
	err = withTenant(ctx, app, tenant.ID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE chat_messages SET served_model = 'qwen3:8b' WHERE id = $1`, messages[0].ID)
		return err
	})
	if err == nil {
		t.Error("a member message named a served model")
	}
}

func TestChatStoreKeepsTheChoiceOfEachMessage(t *testing.T) {
	f := newPlatformStoreFixture(t)
	ctx := t.Context()
	owner := journalPool(t, f, "chat")
	app := journalPool(t, f, "chat_app")
	store := NewChatStore(app)
	tenant, err := f.store.CreateTenant(ctx, platform.Actor{PrincipalID: f.actor.ID, PlatformRole: "admin:platform"}, platform.CreateTenant{Slug: "chat-choice", Name: "Chat choice", Domain: "chat-choice.test", OwnerEmail: f.actor.Email})
	if err != nil {
		t.Fatal(err)
	}
	alice := chat.Owner{TenantID: tenant.ID}
	if err := owner.QueryRow(ctx, `SELECT o.id, u.id FROM organizations o JOIN users u ON u.tenant_id = o.tenant_id WHERE o.tenant_id = $1`, tenant.ID).Scan(&alice.OrganizationID, &alice.UserID); err != nil {
		t.Fatal(err)
	}
	policies := &chat.Collection{ID: "31111111-2222-4333-8444-555555555555", Name: "Politiques"}
	finish := func(conversationID string, replyID int64) {
		t.Helper()
		_, _, token, err := store.ClaimReply(ctx, alice, conversationID, replyID, time.Hour)
		if err == nil {
			_, err = store.FinishReply(ctx, alice, conversationID, replyID, token, chat.Reply{Status: chat.StatusComplete, Content: "Lu"})
		}
		if err != nil {
			t.Fatal(err)
		}
	}

	// The first message takes the conversation's choice; a later one brings
	// its own, which becomes the conversation's.
	conversation, reply, err := store.CreateConversation(ctx, alice, chat.NewConversation{Title: "Choix", Model: "acme/a"}, chat.MemberMessage{Content: "Bonjour"})
	if err != nil {
		t.Fatal(err)
	}
	finish(conversation.ID, reply.ID)
	reply, err = store.SubmitMessage(ctx, alice, conversation.ID, chat.MemberMessage{Content: "Avec sources", Model: "acme/b", Collection: policies})
	if err != nil {
		t.Fatal(err)
	}
	finish(conversation.ID, reply.ID)
	read, messages, err := store.Conversation(ctx, alice, conversation.ID)
	if err != nil || read.Model != "acme/b" || !reflect.DeepEqual(read.Collection, policies) || len(messages) != 4 {
		t.Fatalf("Conversation() = %+v, %d messages, %v", read, len(messages), err)
	}
	for i, want := range []struct {
		model      string
		collection *chat.Collection
	}{{"acme/a", nil}, {"", nil}, {"acme/b", policies}, {"", nil}} {
		if messages[i].Model != want.model || !reflect.DeepEqual(messages[i].Collection, want.collection) {
			t.Errorf("message %d choice = %q %+v, want %q %+v", i, messages[i].Model, messages[i].Collection, want.model, want.collection)
		}
	}
	if listed, err := store.ListConversations(ctx, alice, 10); err != nil || len(listed) != 1 || listed[0].Model != "acme/b" || !reflect.DeepEqual(listed[0].Collection, policies) {
		t.Fatalf("ListConversations() = %+v, %v", listed, err)
	}

	// A held message switches the conversation until it is withdrawn.
	held, err := store.SubmitMessage(ctx, alice, conversation.ID, chat.MemberMessage{Content: "Jean", Preview: "⟦PERSON_1_a⟧", Replacements: []chat.Replacement{{Kind: chat.ReplacementPerson, Original: "Jean", Replacement: "⟦PERSON_1_a⟧"}}, Held: true, Model: "acme/c"})
	if err != nil || held.Model != "acme/c" || held.Collection != nil {
		t.Fatalf("held SubmitMessage() = %+v, %v", held, err)
	}
	if read, _, err := store.Conversation(ctx, alice, conversation.ID); err != nil || read.Model != "acme/c" || read.Collection != nil {
		t.Fatalf("Conversation() while held = %+v, %v", read, err)
	}
	draft, err := store.WithdrawMessage(ctx, alice, conversation.ID, held.ID)
	if err != nil || draft.Model != "acme/c" || draft.Collection != nil || draft.ConversationDeleted {
		t.Fatalf("WithdrawMessage() = %+v, %v", draft, err)
	}
	if read, _, err := store.Conversation(ctx, alice, conversation.ID); err != nil || read.Model != "acme/b" || !reflect.DeepEqual(read.Collection, policies) {
		t.Fatalf("Conversation() after withdrawal = %+v, %v", read, err)
	}

	// Only a member message has a model and a collection, and a collection
	// is whole.
	for _, tt := range []struct {
		name, statement string
		id              int64
	}{
		{"member message without a model", `UPDATE chat_messages SET model = NULL WHERE id = $1`, messages[0].ID},
		{"reply with a model", `UPDATE chat_messages SET model = 'acme/a' WHERE id = $1`, messages[1].ID},
		{"half a collection", `UPDATE chat_messages SET collection_name = NULL WHERE id = $1`, messages[2].ID},
		{"reply with a collection", `UPDATE chat_messages SET collection_id = 'c', collection_name = 'C' WHERE id = $1`, messages[1].ID},
	} {
		err := withTenant(ctx, app, tenant.ID, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, tt.statement, tt.id)
			return err
		})
		if err == nil {
			t.Errorf("%s was stored", tt.name)
		}
	}
}

func TestChatMessageChoiceMigrationBackfillsMemberMessages(t *testing.T) {
	f := newPlatformStoreFixture(t)
	ctx := t.Context()
	owner := journalPool(t, f, "chat")
	tenant, err := f.store.CreateTenant(ctx, platform.Actor{PrincipalID: f.actor.ID, PlatformRole: "admin:platform"}, platform.CreateTenant{Slug: "chat-backfill", Name: "Chat backfill", Domain: "chat-backfill.test", OwnerEmail: f.actor.Email})
	if err != nil {
		t.Fatal(err)
	}
	alice := chat.Owner{TenantID: tenant.ID}
	if err := owner.QueryRow(ctx, `SELECT o.id, u.id FROM organizations o JOIN users u ON u.tenant_id = o.tenant_id WHERE o.tenant_id = $1`, tenant.ID).Scan(&alice.OrganizationID, &alice.UserID); err != nil {
		t.Fatal(err)
	}
	engine, db, err := newMigrationEngine(ctx, f.databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = engine.Close()
		_ = db.Close()
	})
	if err := migrateTestTo(engine, 27); err != nil {
		t.Fatalf("roll back 000028: %v", err)
	}

	// Before 000028, the first message fixed the choice of the conversation.
	err = withTenant(ctx, owner, tenant.ID, func(tx pgx.Tx) error {
		for _, conversation := range []struct{ model, collectionID, collectionName any }{{"acme/a", "c-1", "Politiques"}, {"acme/b", nil, nil}} {
			var id string
			if err := tx.QueryRow(ctx, `
				INSERT INTO chat_conversations (tenant_id, organization_id, user_id, title, model, collection_id, collection_name)
				VALUES ($1, $2, $3, 'Avant', $4, $5, $6) RETURNING id`,
				alice.TenantID, alice.OrganizationID, alice.UserID, conversation.model, conversation.collectionID, conversation.collectionName).Scan(&id); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO chat_messages (tenant_id, conversation_id, role, status, content)
				VALUES ($1, $2, 'user', 'complete', 'Bonjour'), ($1, $2, 'assistant', 'complete', 'Salut')`,
				alice.TenantID, id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := migrateTestTo(engine, 28); err != nil {
		t.Fatalf("apply 000028: %v", err)
	}

	type choice struct {
		role                                string
		model, collectionID, collectionName *string
	}
	readChoices := func() []choice {
		t.Helper()
		var choices []choice
		err := withTenant(ctx, owner, tenant.ID, func(tx pgx.Tx) error {
			rows, err := tx.Query(ctx, `SELECT role, model, collection_id, collection_name FROM chat_messages ORDER BY id`)
			if err != nil {
				return err
			}
			choices, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (choice, error) {
				var c choice
				err := row.Scan(&c.role, &c.model, &c.collectionID, &c.collectionName)
				return c, err
			})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return choices
	}
	text := func(s string) *string { return &s }
	want := []choice{
		{"user", text("acme/a"), text("c-1"), text("Politiques")},
		{"assistant", nil, nil, nil},
		{"user", text("acme/b"), nil, nil},
		{"assistant", nil, nil, nil},
	}
	if got := readChoices(); !reflect.DeepEqual(got, want) {
		t.Fatalf("backfilled choices = %+v, want %+v", got, want)
	}
	var forced int
	if err := owner.QueryRow(ctx, `SELECT count(*) FROM pg_class WHERE relname IN ('chat_conversations', 'chat_messages') AND relforcerowsecurity`).Scan(&forced); err != nil || forced != 2 {
		t.Fatalf("tables with forced row security = %d, %v, want 2", forced, err)
	}

	// Rolling back keeps the messages without their choice.
	if err := migrateTestTo(engine, 27); err != nil {
		t.Fatalf("roll back 000028: %v", err)
	}
	var columns, messages int
	if err := owner.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_name = 'chat_messages' AND column_name IN ('model', 'collection_id', 'collection_name')`).Scan(&columns); err != nil || columns != 0 {
		t.Fatalf("choice columns after rollback = %d, %v", columns, err)
	}
	if err := withTenant(ctx, owner, tenant.ID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM chat_messages`).Scan(&messages)
	}); err != nil || messages != 4 {
		t.Fatalf("messages after rollback = %d, %v", messages, err)
	}
	if err := engine.Up(); err != nil {
		t.Fatalf("apply 000028 again: %v", err)
	}
}
