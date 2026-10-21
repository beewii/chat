package httpadapter

import (
	"bytes"
	"context"
	"errors"
	"net/http"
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
// the idle composer. The reply generates whether or not anyone follows it:
// closing the stream detaches the member, and a reconnection, such as a
// reload, follows it again from its start.
func (h *handler) streamReply(w http.ResponseWriter, r *http.Request) {
	replyID, ok := replyIDFrom(r)
	if !ok || h.chat == nil {
		h.notFound(w, r)
		return
	}
	owner, conversationID := chatOwner(r), r.PathValue("conversationID")
	conversation, _, err := h.chat.Conversation(r.Context(), owner, conversationID)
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

	reply, err := h.chat.FollowReply(ctx, owner, conversationID, replyID, func(delta string) error {
		return stream.send("delta", "<span>"+templ.EscapeString(delta)+"</span>")
	})
	slug := organizationAccessFromRequest(r).Organization.Slug
	if err != nil {
		if ctx.Err() != nil {
			// The member left, or shutdown ends the stream.
			return
		}
		switch {
		case errors.Is(err, chatdomain.ErrNotFound), errors.Is(err, chatdomain.ErrReplyInProgress):
		case errors.Is(err, chatdomain.ErrTooManyFollows):
			h.logger.WarnContext(r.Context(), "stream reply", "error", err)
		default:
			h.logger.ErrorContext(r.Context(), "stream reply", "error", err)
		}
		// Every failure ends with "done", even before the first event, or the
		// client would reconnect to it in a loop: a regenerated reply, for
		// one, is gone for good.
		var lost bytes.Buffer
		if appcomponents.StreamLost(chatdomain.Message{ID: replyID}, conversationPath(slug, conversationID)).Render(r.Context(), &lost) == nil {
			_ = stream.send("done", lost.String())
		}
		return
	}

	// The streamed reply is the latest message: its final rendering offers
	// to regenerate it, and the composer takes messages again.
	var models []chatdomain.Model
	if choice, err := h.chat.ModelChoice(r.Context()); err == nil {
		models = choice.Models
	}
	label := appcomponents.ModelLabel(conversation.Model, models)
	view := appcomponents.MessageView{ModelLabel: label, ReplyPath: replyPath(slug, conversationID, reply.ID), Latest: true}
	var final bytes.Buffer
	ctxWithBrand := appcomponents.WithBrand(r.Context(), h.brand)
	if err := appcomponents.ChatMessage(reply, view).Render(ctxWithBrand, &final); err != nil {
		h.logger.ErrorContext(r.Context(), "render streamed reply", "error", err)
		return
	}
	composer := appcomponents.Composer{Action: conversationPath(slug, conversationID) + "/messages", ModelLabel: label, SwapOOB: true}
	if err := appcomponents.ChatComposer(composer).Render(ctxWithBrand, &final); err != nil {
		h.logger.ErrorContext(r.Context(), "render composer", "error", err)
		return
	}
	_ = stream.send("done", final.String())
}
