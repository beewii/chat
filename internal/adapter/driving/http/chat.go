package httpadapter

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	appcomponents "github.com/beewii/chat/internal/adapter/driving/http/components"
	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
	tenantdomain "github.com/beewii/chat/internal/core/tenancy/domain"
)

// chatStreamWriteWindow is renewed before every event of a reply stream,
// whose response outlives the server-wide WriteTimeout.
const chatStreamWriteWindow = time.Minute

// chatStreamHeartbeat keeps proxies from closing a stream while the model
// thinks without writing.
const chatStreamHeartbeat = 15 * time.Second

type chatService interface {
	ModelChoice(ctx context.Context, owner chatdomain.Owner, gatewayToken string) (chatdomain.ModelChoice, error)
	Models(ctx context.Context, tenantID, gatewayToken string) ([]chatdomain.Model, error)
	Quota(ctx context.Context, owner chatdomain.Owner, gatewayToken string) (chatdomain.Quota, error)
	ListConversations(context.Context, chatdomain.Owner) ([]chatdomain.Conversation, error)
	SearchConversations(ctx context.Context, owner chatdomain.Owner, query string) ([]chatdomain.Conversation, error)
	RenameConversation(ctx context.Context, owner chatdomain.Owner, conversationID, title string) error
	DeleteConversation(ctx context.Context, owner chatdomain.Owner, conversationID string) error
	Conversation(context.Context, chatdomain.Owner, string) (chatdomain.Conversation, []chatdomain.Message, error)
	StartConversation(ctx context.Context, owner chatdomain.Owner, gatewayToken, model, content string, uploads []chatdomain.Upload) (chatdomain.Conversation, chatdomain.Message, error)
	ConfirmMessage(ctx context.Context, owner chatdomain.Owner, gatewayToken, conversationID string, messageID int64) (chatdomain.Message, error)
	WithdrawMessage(ctx context.Context, owner chatdomain.Owner, conversationID string, messageID int64) (chatdomain.Draft, error)
	SendMessage(ctx context.Context, owner chatdomain.Owner, gatewayToken, conversationID, content string, uploads []chatdomain.Upload) (chatdomain.Message, error)
	FollowReply(ctx context.Context, owner chatdomain.Owner, gatewayToken, conversationID string, replyID int64, onDelta func(string) error) (chatdomain.Message, error)
	ResumeReply(ctx context.Context, owner chatdomain.Owner, gatewayToken, conversationID string, replyID int64) error
	RegenerateReply(ctx context.Context, owner chatdomain.Owner, gatewayToken, conversationID string, replyID int64) (chatdomain.Message, error)
	Stop(ctx context.Context, owner chatdomain.Owner, conversationID string, replyID int64) error
}

// chatProblem explains why no model can answer.
type chatProblem string

const (
	chatProblemNone          chatProblem = ""
	chatProblemNotConfigured chatProblem = "not_configured"
	chatProblemUnavailable   chatProblem = "unavailable"
	chatProblemRejected      chatProblem = "rejected"
	chatProblemRateLimited   chatProblem = "rate_limited"
	chatProblemNoModels      chatProblem = "no_models"
	// In delegated mode: the control plane gave the tenant no active
	// binding, or the session's token was refused, which a new sign-in
	// renews.
	chatProblemTenantGateway chatProblem = "tenant_gateway"
	chatProblemExpired       chatProblem = "expired"
)

func (h *handler) registerChatRoutes(mux *http.ServeMux) {
	chat := func(next http.HandlerFunc) http.HandlerFunc {
		return h.requireOrganizationPermission(tenantdomain.PermissionUseChat, next)
	}
	mux.HandleFunc("GET /o/{organizationSlug}/chat", chat(h.newChat))
	mux.HandleFunc("POST /o/{organizationSlug}/chat", chat(h.startChat))
	mux.HandleFunc("GET /o/{organizationSlug}/chat/search", chat(h.searchConversations))
	mux.HandleFunc("GET /o/{organizationSlug}/chat/usage", chat(h.chatUsage))
	mux.HandleFunc("GET /o/{organizationSlug}/chat/usage/today", chat(h.usageToday))
	mux.HandleFunc("GET /o/{organizationSlug}/chat/{conversationID}", chat(h.conversation))
	mux.HandleFunc("GET /o/{organizationSlug}/chat/{conversationID}/rename", chat(h.renameConversationForm))
	mux.HandleFunc("POST /o/{organizationSlug}/chat/{conversationID}/title", chat(h.renameConversation))
	mux.HandleFunc("GET /o/{organizationSlug}/chat/{conversationID}/delete", chat(h.deleteConversationForm))
	mux.HandleFunc("POST /o/{organizationSlug}/chat/{conversationID}/delete", chat(h.deleteConversation))
	mux.HandleFunc("GET /o/{organizationSlug}/chat/{conversationID}/export", chat(h.exportConversation))
	mux.HandleFunc("POST /o/{organizationSlug}/chat/{conversationID}/messages", chat(h.sendChatMessage))
	mux.HandleFunc("POST /o/{organizationSlug}/chat/{conversationID}/messages/{messageID}/confirm", chat(h.confirmMessage))
	mux.HandleFunc("POST /o/{organizationSlug}/chat/{conversationID}/messages/{messageID}/edit", chat(h.editMessage))
	mux.HandleFunc("GET /o/{organizationSlug}/chat/{conversationID}/replies/{replyID}/stream", chat(h.streamReply))
	mux.HandleFunc("POST /o/{organizationSlug}/chat/{conversationID}/replies/{replyID}/generate", chat(h.resumeReply))
	mux.HandleFunc("POST /o/{organizationSlug}/chat/{conversationID}/replies/{replyID}/regenerate", chat(h.regenerateReply))
	mux.HandleFunc("POST /o/{organizationSlug}/chat/{conversationID}/replies/{replyID}/stop", chat(h.stopReply))
}

// composerState is the composer of a page: a draft kept after a refusal,
// the reason it was refused and the documents to attach again, since files
// are never kept.
type composerState struct {
	Draft      string
	FieldError string
	Reattach   []string
}

type chatState struct {
	composerState
	// AttachLimit bounds the documents of one message.
	AttachLimit  int64
	Organization tenantdomain.Organization
	Shell        appcomponents.Shell
	Choice       chatdomain.ModelChoice
	Problem      chatProblem
	// Preview tells that a pseudonymized message is reviewed before sending.
	Preview bool
}

type conversationState struct {
	composerState
	AttachLimit  int64
	Mode         conversationMode
	Title        titleState
	Organization tenantdomain.Organization
	Shell        appcomponents.Shell
	Conversation chatdomain.Conversation
	Messages     []chatdomain.Message
	// Models are the models the gateway serves; nil when it could not be
	// asked. Profiles tell what the gateway applies to them; Preview that a
	// pseudonymized message is reviewed before sending.
	Models   []chatdomain.Model
	Profiles map[string]chatdomain.ModelProfile
	Preview  bool
}

// modelUnavailable reports that the gateway no longer serves the
// conversation's model. It is false while the served models are unknown.
func (s conversationState) modelUnavailable() bool {
	return s.Models != nil && !slices.ContainsFunc(s.Models, func(model chatdomain.Model) bool { return model.ID == s.Conversation.Model })
}

// pendingReply is the reply awaited by the conversation, if any.
func (s conversationState) pendingReply() (chatdomain.Message, bool) {
	if len(s.Messages) > 0 && s.Messages[len(s.Messages)-1].Status == chatdomain.StatusPending {
		return s.Messages[len(s.Messages)-1], true
	}
	return chatdomain.Message{}, false
}

// held reports whether the conversation's last message waits for its review.
func (s conversationState) held() bool {
	return len(s.Messages) > 0 && s.Messages[len(s.Messages)-1].Status == chatdomain.StatusReview
}

// composer refuses input while a reply is pending, offering to stop it,
// while a message waits for its review, and once the model is gone.
func (s conversationState) composer() appcomponents.Composer {
	reply, pending := s.pendingReply()
	help := chatComposerHelp(false, s.modelUnavailable(), pending)
	if s.held() && !s.modelUnavailable() {
		help = "Votre message attend votre vérification : envoyez-le ou modifiez-le pour écrire."
	}
	composer := appcomponents.Composer{
		Action:      conversationPath(s.Organization.Slug, s.Conversation.ID) + "/messages",
		Draft:       s.Draft,
		FieldError:  s.FieldError,
		ModelLabel:  appcomponents.ModelLabel(s.Conversation.Model, s.Models),
		Model:       s.Conversation.Model,
		Disabled:    s.modelUnavailable() || pending || s.held(),
		Help:        help,
		AttachLimit: s.AttachLimit,
		Reattach:    s.Reattach,
	}
	if pending {
		composer.StopPath = replyPath(s.Organization.Slug, s.Conversation.ID, reply.ID)
	}
	// A model the gateway no longer serves has no profile to tell.
	if !s.modelUnavailable() {
		composer.Profiles, composer.Preview = s.Profiles, s.Preview
	}
	return composer
}

// servedModels are the models the gateway serves, nil when it could not be
// asked, with their profiles. Serving none is an empty list, so the
// conversation's model is gone.
func (h *handler) servedModels(r *http.Request) ([]chatdomain.Model, map[string]chatdomain.ModelProfile) {
	ctx := r.Context()
	switch choice, err := h.chat.ModelChoice(ctx, chatOwner(r), gatewayToken(r)); {
	case err == nil:
		return choice.Models, choice.Profiles
	case errors.Is(err, chatdomain.ErrNoModels):
		return []chatdomain.Model{}, nil
	default:
		h.logger.WarnContext(ctx, "list chat models", "error", err)
		return nil, nil
	}
}

func (h *handler) newChat(w http.ResponseWriter, r *http.Request) {
	h.renderNewChat(w, r, http.StatusOK, chatState{})
}

// renderNewChat degrades the page on gateway trouble instead of failing it, so
// the member learns what is wrong and keeps the conversation history.
func (h *handler) renderNewChat(w http.ResponseWriter, r *http.Request, status int, state chatState) {
	access := organizationAccessFromRequest(r)
	state.Organization, state.Shell, state.AttachLimit, state.Preview = access.Organization, h.shell(r, access), h.maxAttachmentBytes, h.preview
	switch {
	case h.chat == nil:
		state.Problem = chatProblemNotConfigured
	case state.Problem != chatProblemNone:
		// The caller has just met the gateway trouble; asking again would
		// only double the wait.
	default:
		selected := state.Choice.Selected
		choice, err := h.chat.ModelChoice(r.Context(), chatOwner(r), gatewayToken(r))
		if err != nil {
			h.logger.WarnContext(r.Context(), "list chat models", "error", err)
		}
		state.Choice, state.Problem = choice, h.chatProblemFor(err)
		// A refused form keeps the model chosen when it is still listed.
		if slices.ContainsFunc(choice.Models, func(model chatdomain.Model) bool { return model.ID == selected }) {
			state.Choice.Selected = selected
		}
	}
	h.renderPageOrFragment(w, r, status, chatPage(state), chatMain(state))
}

func (h *handler) startChat(w http.ResponseWriter, r *http.Request) {
	if h.chat == nil {
		h.renderNewChat(w, r, http.StatusServiceUnavailable, chatState{})
		return
	}
	form, err := h.readComposerForm(w, r)
	refused := func(status int, fieldError string, problem chatProblem) {
		h.renderNewChat(w, r, status, chatState{composerState: form.refused(fieldError), Choice: chatdomain.ModelChoice{Selected: form.Model}, Problem: problem})
	}
	if err != nil && !isAttachmentRefusal(err) {
		refused(http.StatusBadRequest, formUnreadable, chatProblemNone)
		return
	}
	var conversation chatdomain.Conversation
	if err == nil {
		conversation, _, err = h.chat.StartConversation(r.Context(), chatOwner(r), gatewayToken(r), form.Model, form.Message, form.Uploads)
	}
	if status, message, ok := h.composerRefusal(err); ok {
		refused(status, message, chatProblemNone)
		return
	}
	switch {
	case err == nil:
		h.redirectToSentMessage(w, r, conversation.ID)
	case errors.Is(err, chatdomain.ErrUnknownModel):
		refused(http.StatusUnprocessableEntity, "Choisissez un modèle proposé par la passerelle.", chatProblemNone)
	case chatdomain.IsGatewayFailure(err):
		h.logger.WarnContext(r.Context(), "start conversation", "error", err)
		refused(http.StatusServiceUnavailable, "", h.chatProblemFor(err))
	default:
		h.chatFailure(w, r, "start conversation", err)
	}
}

func (h *handler) conversation(w http.ResponseWriter, r *http.Request) {
	h.renderConversation(w, r, http.StatusOK, composerState{})
}

func (h *handler) renderConversation(w http.ResponseWriter, r *http.Request, status int, composer composerState) {
	h.renderConversationMode(w, r, status, composer, conversationRead, titleState{})
}

// renderConversationMode renders the conversation with its rename form or
// its deletion to confirm. The rename form starts from the current title.
func (h *handler) renderConversationMode(w http.ResponseWriter, r *http.Request, status int, composer composerState, mode conversationMode, title titleState) {
	if h.chat == nil {
		h.renderNewChat(w, r, http.StatusServiceUnavailable, chatState{})
		return
	}
	conversation, messages, err := h.chat.Conversation(r.Context(), chatOwner(r), r.PathValue("conversationID"))
	if err != nil {
		h.chatFailure(w, r, "read conversation", err)
		return
	}
	access := organizationAccessFromRequest(r)
	state := conversationState{composerState: composer, AttachLimit: h.maxAttachmentBytes, Preview: h.preview, Mode: mode, Title: title, Organization: access.Organization, Shell: h.shell(r, access), Conversation: conversation, Messages: messages}
	if mode == conversationRename && title.Error == "" {
		state.Title.Draft = conversation.Title
	}
	if mode == conversationDelete {
		state.Shell.DeleteTarget = &appcomponents.ConversationLink{ID: conversation.ID, Href: conversationPath(access.Organization.Slug, conversation.ID), Title: conversation.Title}
	}
	state.Shell.ActiveConversation = conversationPath(access.Organization.Slug, conversation.ID)
	// The served models only name the model and mark one that is gone; the
	// conversation stays readable when the gateway cannot list them.
	state.Models, state.Profiles = h.servedModels(r)
	h.renderPageOrFragment(w, r, status, conversationPage(state), conversationMain(state))
}

func (h *handler) sendChatMessage(w http.ResponseWriter, r *http.Request) {
	if h.chat == nil {
		h.renderNewChat(w, r, http.StatusServiceUnavailable, chatState{})
		return
	}
	form, err := h.readComposerForm(w, r)
	refused := func(status int, fieldError string) {
		h.renderConversation(w, r, status, form.refused(fieldError))
	}
	if err != nil && !isAttachmentRefusal(err) {
		refused(http.StatusBadRequest, formUnreadable)
		return
	}
	conversationID := r.PathValue("conversationID")
	if err == nil {
		_, err = h.chat.SendMessage(r.Context(), chatOwner(r), gatewayToken(r), conversationID, form.Message, form.Uploads)
	}
	if status, message, ok := h.composerRefusal(err); ok {
		refused(status, message)
		return
	}
	switch {
	case err == nil:
		h.redirectToSentMessage(w, r, conversationID)
	case errors.Is(err, chatdomain.ErrReplyInProgress):
		refused(http.StatusConflict, "Une réponse est en cours. Attendez sa fin avant d'envoyer un autre message.")
	case errors.Is(err, chatdomain.ErrReviewPending):
		refused(http.StatusConflict, "Un message attend votre vérification. Envoyez-le ou modifiez-le avant d'en écrire un autre.")
	default:
		h.chatFailure(w, r, "send chat message", err)
	}
}

// confirmMessage sends a held message as written. A page that is no longer
// current, whose message was already sent or withdrawn, comes back to the
// conversation.
func (h *handler) confirmMessage(w http.ResponseWriter, r *http.Request) {
	if h.chat == nil {
		h.notFound(w, r)
		return
	}
	conversationID := r.PathValue("conversationID")
	messageID, ok := messageIDFrom(r)
	if !ok {
		h.notFound(w, r)
		return
	}
	_, err := h.chat.ConfirmMessage(r.Context(), chatOwner(r), gatewayToken(r), conversationID, messageID)
	if status, message, ok := h.composerRefusal(err); ok {
		h.renderConversation(w, r, status, composerState{FieldError: message})
		return
	}
	switch {
	case err == nil, errors.Is(err, chatdomain.ErrNoReview):
		h.redirectToConversation(w, r, conversationID)
	default:
		h.chatFailure(w, r, "confirm chat message", err)
	}
}

// editMessage withdraws a held message and gives it back in the composer,
// with the documents to attach again, since files are never kept. When it was
// the conversation's only message, the conversation went with it, and the
// new conversation page takes the draft with its model.
func (h *handler) editMessage(w http.ResponseWriter, r *http.Request) {
	if h.chat == nil {
		h.notFound(w, r)
		return
	}
	conversationID := r.PathValue("conversationID")
	messageID, ok := messageIDFrom(r)
	if !ok {
		h.notFound(w, r)
		return
	}
	draft, err := h.chat.WithdrawMessage(r.Context(), chatOwner(r), conversationID, messageID)
	switch {
	case errors.Is(err, chatdomain.ErrNoReview):
		h.redirectToConversation(w, r, conversationID)
	case err != nil:
		h.chatFailure(w, r, "withdraw chat message", err)
	case draft.ConversationDeleted:
		h.renderNewChat(w, r, http.StatusOK, chatState{composerState: composerState{Draft: draft.Content, Reattach: draft.Documents}, Choice: chatdomain.ModelChoice{Selected: draft.Model}})
	default:
		h.renderConversation(w, r, http.StatusOK, composerState{Draft: draft.Content, Reattach: draft.Documents})
	}
}

// resumeReply generates a pending reply whose generation vanished, such as
// after a restart. Browsers without JavaScript reach it from the pending
// reply; a stream resumes such a reply by itself.
func (h *handler) resumeReply(w http.ResponseWriter, r *http.Request) {
	h.replyAction(w, r, "resume reply", func(owner chatdomain.Owner, conversationID string, replyID int64) error {
		return h.chat.ResumeReply(r.Context(), owner, gatewayToken(r), conversationID, replyID)
	})
}

// regenerateReply makes the latest reply pending again. A stale page asking
// for an older or still running reply comes back to the conversation.
func (h *handler) regenerateReply(w http.ResponseWriter, r *http.Request) {
	h.replyAction(w, r, "regenerate reply", func(owner chatdomain.Owner, conversationID string, replyID int64) error {
		_, err := h.chat.RegenerateReply(r.Context(), owner, gatewayToken(r), conversationID, replyID)
		if errors.Is(err, chatdomain.ErrNotLatestReply) || errors.Is(err, chatdomain.ErrReplyInProgress) {
			return nil
		}
		return err
	})
}

// stopReply stops a reply. The composer posts the draft it kept while the
// reply generated: the conversation is rendered with it instead of losing it
// to a redirect.
func (h *handler) stopReply(w http.ResponseWriter, r *http.Request) {
	h.replyAction(w, r, "stop reply", func(owner chatdomain.Owner, conversationID string, replyID int64) error {
		return h.chat.Stop(r.Context(), owner, conversationID, replyID)
	})
}

// replyAction runs a form action on one reply, then returns to its
// conversation, rendered with the draft the form carries, if any.
func (h *handler) replyAction(w http.ResponseWriter, r *http.Request, operation string, action func(chatdomain.Owner, string, int64) error) {
	replyID, ok := replyIDFrom(r)
	if !ok || h.chat == nil {
		h.notFound(w, r)
		return
	}
	// Stop posts the composer's fields without its files (formenctype); a
	// multipart post, as from a page served before, still gives its draft.
	form, err := h.readComposerForm(w, r)
	if err != nil && !isAttachmentRefusal(err) {
		h.renderConversation(w, r, http.StatusBadRequest, composerState{FieldError: formUnreadable})
		return
	}
	conversationID := r.PathValue("conversationID")
	draft := form.Message
	switch err := action(chatOwner(r), conversationID, replyID); {
	case errors.Is(err, chatdomain.ErrTooManyReplies):
		h.renderConversation(w, r, http.StatusTooManyRequests, composerState{Draft: draft, FieldError: tooManyReplies})
	case err != nil:
		h.chatFailure(w, r, operation, err)
	case strings.TrimSpace(draft) != "":
		h.renderConversation(w, r, http.StatusOK, composerState{Draft: draft})
	default:
		h.redirectToConversation(w, r, conversationID)
	}
}

// redirectToSentMessage shows the conversation of an accepted message. The
// #sent fragment tells chat.js that the server stored the posted draft.
func (h *handler) redirectToSentMessage(w http.ResponseWriter, r *http.Request, conversationID string) {
	http.Redirect(w, r, conversationPath(organizationAccessFromRequest(r).Organization.Slug, conversationID)+"#sent", http.StatusSeeOther)
}

func (h *handler) redirectToConversation(w http.ResponseWriter, r *http.Request, conversationID string) {
	http.Redirect(w, r, conversationPath(organizationAccessFromRequest(r).Organization.Slug, conversationID), http.StatusSeeOther)
}

func replyIDFrom(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("replyID"), 10, 64)
	return id, err == nil && id > 0
}

func messageIDFrom(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("messageID"), 10, 64)
	return id, err == nil && id > 0
}

func (h *handler) chatFailure(w http.ResponseWriter, r *http.Request, operation string, err error) {
	if errors.Is(err, chatdomain.ErrNotFound) {
		h.conversationNotFound(w, r)
		return
	}
	h.logger.ErrorContext(r.Context(), operation, "error", err)
	http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
}

func chatOwner(r *http.Request) chatdomain.Owner {
	return chatdomain.Owner{
		TenantID:       tenantFromRequest(r).ID,
		OrganizationID: organizationAccessFromRequest(r).Organization.ID,
		UserID:         identityFromRequest(r).ID,
	}
}

// gatewayToken is the member's access token the session keeps in delegated
// mode, empty otherwise.
func gatewayToken(r *http.Request) string {
	return identityFromRequest(r).GatewayToken
}

func (h *handler) chatProblemFor(err error) chatProblem {
	switch {
	case err == nil:
		return chatProblemNone
	case errors.Is(err, chatdomain.ErrGatewayNotConfigured):
		return chatProblemTenantGateway
	case errors.Is(err, chatdomain.ErrGatewayRejected) && h.gatewayDelegated:
		return chatProblemExpired
	case errors.Is(err, chatdomain.ErrGatewayRejected):
		return chatProblemRejected
	case errors.Is(err, chatdomain.ErrGatewayRateLimited):
		return chatProblemRateLimited
	case errors.Is(err, chatdomain.ErrNoModels):
		return chatProblemNoModels
	default:
		return chatProblemUnavailable
	}
}

func chatProblemMessage(problem chatProblem) string {
	switch problem {
	case chatProblemNotConfigured:
		return "Aucune passerelle de modèles n'est configurée pour ce déploiement. Contactez son administrateur."
	case chatProblemRejected:
		return "La passerelle de modèles a refusé les identifiants de l'application. Contactez l'administrateur du déploiement."
	case chatProblemRateLimited:
		return "La passerelle de modèles refuse temporairement les demandes : un quota ou une limite de débit est atteint. Réessayez plus tard."
	case chatProblemNoModels:
		return "La passerelle ne propose aucun modèle de conversation à cette application."
	case chatProblemTenantGateway:
		return "Aucune passerelle de modèles n'est active pour ce tenant. S'il vient d'être créé, rechargez la page dans un instant ; sinon, contactez son administrateur."
	case chatProblemExpired:
		return "La passerelle de modèles a refusé votre accès, qui a peut-être expiré. Déconnectez-vous, puis reconnectez-vous pour le renouveler. Vos conversations restent consultables."
	default:
		return "La passerelle de modèles est injoignable. Rechargez la page dans un instant. Vos conversations restent consultables."
	}
}

func chatPath(organizationSlug string) string {
	return "/o/" + organizationSlug + "/chat"
}

func conversationPath(organizationSlug, conversationID string) string {
	return chatPath(organizationSlug) + "/" + conversationID
}

func replyPath(organizationSlug, conversationID string, replyID int64) string {
	return conversationPath(organizationSlug, conversationID) + "/replies/" + strconv.FormatInt(replyID, 10)
}

func messagePath(organizationSlug, conversationID string, messageID int64) string {
	return conversationPath(organizationSlug, conversationID) + "/messages/" + strconv.FormatInt(messageID, 10)
}

// formUnreadable reports a form body the server could not parse.
const formUnreadable = "Le formulaire n'a pas pu être lu. Réessayez."

// tooManyReplies refuses one more reply to a member who has as many
// generating as the chat allows at once.
const tooManyReplies = "Trop de réponses sont en cours de génération. Attendez la fin de l'une d'elles, puis réessayez."

func messageError(err *chatdomain.ValidationError) string {
	switch {
	case err.Message == "must not be empty":
		return "Saisissez un message."
	case strings.HasPrefix(err.Message, "must be at most"):
		return "Le message est trop long. Raccourcissez-le, puis réessayez."
	default:
		return "Saisissez un message en texte valide."
	}
}

type usageState struct {
	Organization tenantdomain.Organization
	Shell        appcomponents.Shell
	// Budget is nil when the gateway cannot report it; Problem then says
	// why. Tariffs is empty when the model list cannot be read.
	Budget  *appcomponents.UsageBudget
	Tariffs []appcomponents.ModelTariff
	Problem string
}

func usagePath(organizationSlug string) string {
	return chatPath(organizationSlug) + "/usage"
}

// chatUsage shows the member's own budget, which only delegated mode can
// read: elsewhere the page does not exist.
func (h *handler) chatUsage(w http.ResponseWriter, r *http.Request) {
	if h.chat == nil || !h.gatewayDelegated {
		h.notFound(w, r)
		return
	}
	access := organizationAccessFromRequest(r)
	state := usageState{Organization: access.Organization, Shell: h.shell(r, access)}
	state.Shell.User.UsageCurrent = true
	switch quota, err := h.chat.Quota(r.Context(), chatOwner(r), gatewayToken(r)); {
	case err == nil:
		state.Budget = &appcomponents.UsageBudget{Quota: quota, Now: time.Now()}
		// The prices complete the page; it renders without them.
		if models, err := h.chat.Models(r.Context(), tenantFromRequest(r).ID, gatewayToken(r)); err == nil {
			state.Tariffs = appcomponents.ModelTariffs(models)
		} else {
			h.logger.WarnContext(r.Context(), "list models for the usage page", "error", err)
		}
	case errors.Is(err, chatdomain.ErrQuotaUnavailable):
		state.Problem = "Votre consommation n'est pas communiquée par la passerelle de modèles pour cette organisation."
	case chatdomain.IsGatewayFailure(err):
		h.logger.WarnContext(r.Context(), "read member quota", "error", err)
		state.Problem = chatProblemMessage(h.chatProblemFor(err))
	default:
		h.chatFailure(w, r, "read member quota", err)
		return
	}
	h.renderPageOrFragment(w, r, http.StatusOK, usagePage(state), usageMain(state))
}

// usageToday is the fragment of the day's budget the sidebar loads after the
// page, so a slow gateway never holds the page up. It answers an empty
// fragment when the budget cannot be read, and the preview disappears.
func (h *handler) usageToday(w http.ResponseWriter, r *http.Request) {
	if h.chat == nil || !h.gatewayDelegated {
		h.notFound(w, r)
		return
	}
	slug := organizationAccessFromRequest(r).Organization.Slug
	quota, err := h.chat.Quota(r.Context(), chatOwner(r), gatewayToken(r))
	if err != nil {
		if !errors.Is(err, chatdomain.ErrQuotaUnavailable) {
			h.logger.WarnContext(r.Context(), "read member quota for the sidebar", "error", err)
		}
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		return
	}
	budget := appcomponents.UsageBudget{Quota: quota, Now: time.Now()}
	h.render(w, r, http.StatusOK, appcomponents.UsageToday(budget.Today(), usagePath(slug), r.URL.Query().Has("current")))
}

// conversationNotFound keeps the navigation around a conversation that does
// not exist or is gone, with the way to start or find another.
func (h *handler) conversationNotFound(w http.ResponseWriter, r *http.Request) {
	access := organizationAccessFromRequest(r)
	state := notFoundState{Organization: access.Organization, Shell: h.shell(r, access)}
	h.renderPageOrFragment(w, r, http.StatusNotFound, conversationNotFoundPage(state), conversationNotFoundMain(state))
}

type notFoundState struct {
	Organization tenantdomain.Organization
	Shell        appcomponents.Shell
}

// greeting welcomes the member by first name, or plainly when the identity
// gives none.
func greeting(firstName string) string {
	if firstName == "" {
		return "Bonjour."
	}
	return "Bonjour " + firstName + "."
}
