package httpadapter

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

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

// streamedText is the text a stream has received. It is rendered as
// sanitized Markdown, the whole text each time, when it changed since the
// last rendering; it is closed right before the "done" event, so no
// rendering follows it.
type streamedText struct {
	mu     sync.Mutex
	text   strings.Builder
	dirty  bool
	closed bool
}

func (s *streamedText) add(delta string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.text.WriteString(delta)
	s.dirty = true
}

// close ends the renderings; one under way finishes first.
func (s *streamedText) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
}

// render sends the text as a "text" event when it changed, rendered in the
// context renderCtx gives, and returns its size.
func (s *streamedText) render(renderCtx func() context.Context, stream *eventStream) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || !s.dirty {
		return s.text.Len(), nil
	}
	s.dirty = false
	return s.text.Len(), stream.send("text", strings.TrimRight(appcomponents.RenderStreamedMarkdown(renderCtx(), s.text.String()), "\n"))
}

// streamReply streams a reply as server-sent events: "text" events carry the
// sanitized Markdown of the reply so far, at most every chatStreamRenderDelay,
// and one "done" event carries the conversation from the final message on and
// its composer, as they now stand. The reply generates whether or not anyone
// follows it: closing the stream detaches the member, and a reconnection, such
// as a reload, follows it again from its start.
func (h *handler) streamReply(w http.ResponseWriter, r *http.Request) {
	replyID, ok := replyIDFrom(r)
	owner, conversationID := chatOwner(r), r.PathValue("conversationID")
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	// Shutdown waits for open requests: streams end at its start.
	defer context.AfterFunc(h.replies, cancel)()

	stream := &eventStream{w: w, controller: http.NewResponseController(w)}
	// Every rendering reads the image origins again, from the tenant cache:
	// one removed while the reply generates no longer shows.
	renderCtx := func() context.Context {
		ctx, _ := h.imageOriginsContext(r)
		return appcomponents.WithBrand(ctx, h.brand)
	}
	text := &streamedText{}
	heartbeat := time.NewTicker(chatStreamHeartbeat)
	defer heartbeat.Stop()
	render := time.NewTimer(chatStreamRender)
	defer render.Stop()
	// The handler waits for the heartbeat and the renderings: nothing writes
	// once it returns.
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
			case <-render.C:
				size, err := text.render(renderCtx, stream)
				if err != nil {
					// The member is gone or too slow: the stream ends quietly.
					cancel()
					return
				}
				render.Reset(chatStreamRenderDelay(size))
			}
		}
	}()

	access := organizationAccessFromRequest(r)
	state := conversationState{Organization: access.Organization, AttachLimit: h.maxAttachmentBytes}
	// Failures answer with "done" as well: an HTTP error would make the
	// client reconnect.
	var err error
	if !ok || h.chat == nil {
		err = chatdomain.ErrNotFound
	} else if state.Conversation, state.Messages, err = h.chat.Conversation(r.Context(), owner, conversationID); err != nil {
		err = fmt.Errorf("read streamed conversation: %w", err)
	}
	loaded := err == nil
	// A finished reply is sent as stored, without claiming it again.
	messages := state.Messages
	switch i := slices.IndexFunc(messages, func(m chatdomain.Message) bool { return m.ID == replyID && m.Role == chatdomain.RoleAssistant }); {
	case err != nil:
	case i < 0:
		err = chatdomain.ErrNotFound
	case messages[i].Status != chatdomain.StatusPending:
	default:
		_, err = h.chat.FollowReply(ctx, owner, gatewayToken(r), conversationID, replyID, func(delta string) error {
			text.add(delta)
			return nil
		})
		if err == nil {
			// The final rendering follows the conversation as it now stands,
			// as a reload would: another reply may be pending, or the model
			// gone.
			state.Conversation, state.Messages, err = h.chat.Conversation(r.Context(), owner, conversationID)
		}
	}
	var done bytes.Buffer
	if err != nil {
		if ctx.Err() != nil {
			// The member left, or shutdown ends the stream.
			return
		}
		ctxWithBrand := renderCtx()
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
		if err := appcomponents.StreamLost(chatdomain.Message{ID: replyID}, conversationPath(access.Organization.Slug, conversationID)).Render(ctxWithBrand, &done); err != nil {
			h.logger.ErrorContext(r.Context(), "render lost stream", "error", err)
			return
		}
		// The composer of the page still offers to stop the reply: it is
		// swapped too when the conversation can be read.
		if loaded {
			if state.Conversation, state.Messages, err = h.chat.Conversation(r.Context(), owner, conversationID); err == nil {
				h.readChoice(r, &state)
				if err := h.renderStreamComposer(ctxWithBrand, state, &done); err != nil {
					return
				}
			}
		}
		text.close()
		_ = stream.send("done", done.String())
		return
	}

	h.readChoice(r, &state)
	// The renderings end before the origins are read for "done", after the
	// gateway call above, so "done" never shows an image a "text" event
	// already left out.
	text.close()
	ctxWithBrand := renderCtx()
	views := appcomponents.MessageViews(state.Messages, state.Models, func(id int64) string {
		return replyPath(access.Organization.Slug, conversationID, id)
	}, func(id int64) string {
		return messagePath(access.Organization.Slug, conversationID, id)
	})
	// The reply's article gives way to the conversation from the reply on:
	// another tab may have sent a newer message, whose pending reply then
	// streams here, or which waits for its review, or regenerated the reply
	// under a newer ID.
	for i, m := range state.Messages {
		if m.ID < replyID {
			continue
		}
		if err := appcomponents.ChatMessage(m, views[i]).Render(ctxWithBrand, &done); err != nil {
			h.logger.ErrorContext(r.Context(), "render streamed reply", "error", err)
			return
		}
	}
	if err := h.renderStreamComposer(ctxWithBrand, state, &done); err != nil {
		return
	}
	_ = stream.send("done", done.String())
}

// renderStreamComposer renders the composer of the conversation, swapped out
// of band by the "done" event of a stream.
func (h *handler) renderStreamComposer(ctx context.Context, state conversationState, w io.Writer) error {
	composer := state.composer(ctx)
	composer.SwapOOB = true
	if err := appcomponents.ChatComposer(composer).Render(ctx, w); err != nil {
		h.logger.ErrorContext(ctx, "render composer", "error", err)
		return err
	}
	return nil
}
