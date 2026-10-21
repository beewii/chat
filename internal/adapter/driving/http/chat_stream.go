package httpadapter

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/a-h/templ"

	appcomponents "github.com/beewii/chat/internal/adapter/driving/http/components"
	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
)

// eventStream writes server-sent events. Writes are serialized: the
// heartbeat runs beside the reply's fragments.
type eventStream struct {
	mu         sync.Mutex
	w          http.ResponseWriter
	controller *http.ResponseController
	started    bool
}

func (s *eventStream) write(frame string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.started {
		header := s.w.Header()
		header.Set("Content-Type", "text/event-stream")
		header.Set("Cache-Control", "no-store")
		header.Set("X-Accel-Buffering", "no")
		s.started = true
	}
	if err := s.controller.SetWriteDeadline(time.Now().Add(chatStreamWriteWindow)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return err
	}
	if _, err := s.w.Write([]byte(frame)); err != nil {
		return err
	}
	return s.controller.Flush()
}

// send writes one event. Each line of data gets its own data field;
// EventSource also ends lines on a lone carriage return.
func (s *eventStream) send(event, data string) error {
	var frame strings.Builder
	frame.WriteString("event: " + event + "\n")
	data = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(data)
	for line := range strings.SplitSeq(data, "\n") {
		frame.WriteString("data: " + line + "\n")
	}
	frame.WriteString("\n")
	return s.write(frame.String())
}

// streamReply streams a reply as server-sent events: "delta" events carry
// escaped text fragments, and one "done" event carries the final message and
// the composer of the conversation as it now stands. The reply generates whether or not anyone follows it:
// closing the stream detaches the member, and a reconnection, such as a
// reload, follows it again from its start.
func (h *handler) streamReply(w http.ResponseWriter, r *http.Request) {
	replyID, ok := replyIDFrom(r)
	if !ok || h.chat == nil {
		h.notFound(w, r)
		return
	}
	owner, conversationID := chatOwner(r), r.PathValue("conversationID")
	conversation, messages, err := h.chat.Conversation(r.Context(), owner, conversationID)
	if err != nil {
		h.chatFailure(w, r, "read streamed conversation", err)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	// Shutdown waits for open requests: streams end at its start.
	defer context.AfterFunc(h.replies, cancel)()

	stream := &eventStream{w: w, controller: http.NewResponseController(w)}
	heartbeat := time.NewTicker(chatStreamHeartbeat)
	defer heartbeat.Stop()
	// The handler waits for the heartbeat: nothing writes once it returns.
	beating := make(chan struct{})
	defer func() { cancel(); <-beating }()
	go func() {
		defer close(beating)
		for {
			select {
			case <-ctx.Done():
				return
			case <-heartbeat.C:
				if stream.write(": keep-alive\n\n") != nil {
					cancel()
					return
				}
			}
		}
	}()

	access := organizationAccessFromRequest(r)
	state := conversationState{Organization: access.Organization, Conversation: conversation, Messages: messages}
	// A finished reply is sent as stored, without claiming it again.
	var reply chatdomain.Message
	switch i := slices.IndexFunc(messages, func(m chatdomain.Message) bool { return m.ID == replyID && m.Role == chatdomain.RoleAssistant }); {
	case i < 0:
		err = chatdomain.ErrNotFound
	case messages[i].Status != chatdomain.StatusPending:
		reply = messages[i]
	default:
		reply, err = h.chat.FollowReply(ctx, owner, conversationID, replyID, func(delta string) error {
			return stream.send("delta", "<span>"+templ.EscapeString(delta)+"</span>")
		})
		if err == nil {
			// The final rendering follows the conversation as it now stands,
			// as a reload would: another reply may be pending, or the model
			// gone.
			state.Conversation, state.Messages, err = h.chat.Conversation(r.Context(), owner, conversationID)
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			// The member left, or shutdown ends the stream.
			return
		}
		switch {
		case errors.Is(err, chatdomain.ErrNotFound), errors.Is(err, chatdomain.ErrReplyInProgress):
		case errors.Is(err, chatdomain.ErrTooManyFollows), errors.Is(err, chatdomain.ErrTooManyReplies):
			h.logger.WarnContext(r.Context(), "stream reply", "error", err)
		default:
			h.logger.ErrorContext(r.Context(), "stream reply", "error", err)
		}
		// Every failure ends with "done", even before the first event, or the
		// client would reconnect to it in a loop: a regenerated reply, for
		// one, is gone for good.
		var lost bytes.Buffer
		if appcomponents.StreamLost(chatdomain.Message{ID: replyID}, conversationPath(access.Organization.Slug, conversationID)).Render(r.Context(), &lost) == nil {
			_ = stream.send("done", lost.String())
		}
		return
	}

	state.Models = h.servedModels(r.Context())
	composer := state.composer()
	composer.SwapOOB = true
	latest := len(state.Messages) > 0 && state.Messages[len(state.Messages)-1].ID == reply.ID
	view := appcomponents.MessageView{ModelLabel: composer.ModelLabel, ReplyPath: replyPath(access.Organization.Slug, conversationID, reply.ID), Latest: latest}
	var final bytes.Buffer
	ctxWithBrand := appcomponents.WithBrand(r.Context(), h.brand)
	if err := appcomponents.ChatMessage(reply, view).Render(ctxWithBrand, &final); err != nil {
		h.logger.ErrorContext(r.Context(), "render streamed reply", "error", err)
		return
	}
	if err := appcomponents.ChatComposer(composer).Render(ctxWithBrand, &final); err != nil {
		h.logger.ErrorContext(r.Context(), "render composer", "error", err)
		return
	}
	_ = stream.send("done", final.String())
}
