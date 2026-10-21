package httpadapter

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"time"

	appcomponents "github.com/beewii/chat/internal/adapter/driving/http/components"
	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
)

// defaultMaxAttachmentBytes bounds the files of one message when the options
// leave it unset.
const defaultMaxAttachmentBytes = 10 << 20

// chatUploadWindow is how long an authorized composer post may take to send
// its files, past the server-wide read and write timeouts.
const chatUploadWindow = 2 * time.Minute

// errAttachmentsTooLarge refuses files over the bound of one message.
var errAttachmentsTooLarge = errors.New("attached documents are too large")

// composerForm is a composer post: its fields, the files to read and the
// names of every file chosen, which a refusal asks to attach again.
type composerForm struct {
	Model   string
	Message string
	Uploads []chatdomain.Upload
	Files   []string
}

// refused is the composer given back after a refusal: the message, and the
// documents chosen, to attach again.
func (f composerForm) refused(fieldError string) composerState {
	return composerState{Draft: f.Message, FieldError: fieldError, Reattach: f.Files}
}

// isAttachmentRefusal reports a form refused for its files, which keeps its
// fields readable.
func isAttachmentRefusal(err error) bool {
	return errors.Is(err, errAttachmentsTooLarge) || errors.Is(err, chatdomain.ErrTooManyDocuments)
}

// uploadRoutes are the composer routes, the only ones whose multipart posts
// may carry files past maxRequestBody.
func uploadRoutes() *http.ServeMux {
	mux := http.NewServeMux()
	marker := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	mux.Handle("POST /o/{organizationSlug}/chat", marker)
	mux.Handle("POST /o/{organizationSlug}/chat/{conversationID}/messages", marker)
	return mux
}

// bodyLimit is the largest body a request may send: maxRequestBody, plus
// the files of one message for a multipart composer post.
func (h *handler) bodyLimit(r *http.Request) int64 {
	if !isMultipart(r) {
		return maxRequestBody
	}
	if _, pattern := h.uploads.Handler(r); pattern == "" {
		return maxRequestBody
	}
	return h.maxAttachmentBytes + maxRequestBody
}

func isMultipart(r *http.Request) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && mediaType == "multipart/form-data"
}

// readComposerForm reads a composer post. Files are read in memory, never
// written to disk, and the reading goes on past a refusal so that the
// message and the names of the files chosen are given back.
func (h *handler) readComposerForm(w http.ResponseWriter, r *http.Request) (composerForm, error) {
	var form composerForm
	if !isMultipart(r) {
		if err := r.ParseForm(); err != nil {
			return form, err
		}
		form.Model, form.Message = r.PostFormValue("model"), r.PostFormValue("message")
		return form, nil
	}
	// The member is authorized: give the files time to arrive.
	controller := http.NewResponseController(w)
	deadline := time.Now().Add(chatUploadWindow)
	for _, extend := range []func(time.Time) error{controller.SetReadDeadline, controller.SetWriteDeadline} {
		if err := extend(deadline); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return form, fmt.Errorf("extend upload deadline: %w", err)
		}
	}
	reader, err := r.MultipartReader()
	if err != nil {
		return form, err
	}
	var refused error
	remaining := h.maxAttachmentBytes
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return form, uploadError(refused, err)
		}
		switch name := part.FormName(); {
		case name == "message" || name == "model":
			value, err := io.ReadAll(io.LimitReader(part, maxRequestBody))
			if err != nil {
				return form, uploadError(refused, err)
			}
			if name == "message" {
				form.Message = string(value)
			} else {
				form.Model = string(value)
			}
		case name == "documents" && part.FileName() != "":
			// An empty file input still sends a part without a file name.
			form.Files = append(form.Files, chatdomain.DocumentName(part.FileName()))
			if refused != nil {
				break
			}
			if len(form.Files) > chatdomain.MaxDocuments {
				refused = chatdomain.ErrTooManyDocuments
				break
			}
			data, err := io.ReadAll(io.LimitReader(part, remaining+1))
			if err != nil {
				return form, uploadError(refused, err)
			}
			if int64(len(data)) > remaining {
				refused = errAttachmentsTooLarge
				break
			}
			remaining -= int64(len(data))
			form.Uploads = append(form.Uploads, chatdomain.Upload{Name: part.FileName(), Data: data})
		}
		if err := part.Close(); err != nil {
			return form, uploadError(refused, err)
		}
	}
	return form, refused
}

// uploadError is the refusal a failed read reports: the first refusal met,
// or a body over its limit as files too large.
func uploadError(refused, err error) error {
	var tooLarge *http.MaxBytesError
	switch {
	case refused != nil:
		return refused
	case errors.As(err, &tooLarge):
		return errAttachmentsTooLarge
	default:
		return err
	}
}

// composerRefusal explains why the composer was refused, with its status;
// ok is false for a failure that is no refusal.
func (h *handler) composerRefusal(err error) (status int, message string, ok bool) {
	var validation *chatdomain.ValidationError
	var document *chatdomain.DocumentError
	switch {
	case errors.Is(err, errAttachmentsTooLarge):
		return http.StatusRequestEntityTooLarge, "Les documents joints dépassent " + appcomponents.FileSize(h.maxAttachmentBytes) + " au total. Retirez-en, puis réessayez.", true
	case errors.Is(err, chatdomain.ErrTooManyDocuments):
		return http.StatusUnprocessableEntity, "Vous pouvez joindre " + strconv.Itoa(chatdomain.MaxDocuments) + " documents au plus. Retirez-en, puis réessayez.", true
	case errors.As(err, &validation):
		return http.StatusUnprocessableEntity, messageError(validation), true
	case errors.As(err, &document):
		return http.StatusUnprocessableEntity, documentError(document), true
	case errors.Is(err, chatdomain.ErrTooManyReplies):
		return http.StatusTooManyRequests, tooManyReplies, true
	}
	return 0, "", false
}

func documentError(err *chatdomain.DocumentError) string {
	name := "« " + err.Name + " »"
	switch {
	case errors.Is(err, chatdomain.ErrUnsupportedDocument):
		return "Le document " + name + " n'est pas pris en charge : joignez un fichier texte, Markdown, CSV, Word, OpenDocument ou PDF."
	case errors.Is(err, chatdomain.ErrScannedDocument):
		return "Le document " + name + " est un document numérisé : la reconnaissance de caractères n'est pas disponible."
	case errors.Is(err, chatdomain.ErrEmptyDocument):
		return "Le document " + name + " est vide."
	case errors.Is(err, chatdomain.ErrDocumentTooLarge):
		return "Le texte du document " + name + " est trop long. Raccourcissez-le ou découpez-le, puis réessayez."
	default:
		return "Le document " + name + " n'a pas pu être lu : il est peut-être endommagé, protégé par un mot de passe ou enregistré dans un autre encodage que UTF-8."
	}
}
