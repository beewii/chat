package components

import (
	"strconv"
	"unicode"
	"unicode/utf8"

	"github.com/a-h/templ"

	"github.com/beewii/chat/internal/adapter/driving/http/ui/textarea"
	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
)

// failureNotice explains a failed reply and what the member can do.
type failureNotice struct {
	Title, Body string
}

func failureNoticeOf(failure chatdomain.Failure) failureNotice {
	switch failure {
	case chatdomain.FailureRejected:
		return failureNotice{"Demande refusée par la passerelle", "La passerelle de modèles a refusé l'accès, par exemple parce que votre session a expiré. Reconnectez-vous, puis régénérez la réponse. Si le refus persiste, contactez l'administrateur du déploiement."}
	case chatdomain.FailureRateLimited:
		return failureNotice{"Quota ou limite de débit atteint", "La passerelle refuse temporairement les demandes. Votre message est conservé : régénérez la réponse plus tard."}
	case chatdomain.FailureContextTooLong:
		return failureNotice{"Conversation trop longue", "La conversation dépasse ce que le modèle peut lire en une fois. Démarrez une nouvelle conversation pour continuer."}
	case chatdomain.FailureModelUnavailable:
		return failureNotice{"Modèle indisponible", "La passerelle ne sert plus le modèle de cette conversation. Démarrez une nouvelle conversation avec un autre modèle."}
	default:
		return failureNotice{"Réponse impossible", "La passerelle de modèles n'a pas pu répondre. Votre message est conservé : régénérez la réponse dans un instant."}
	}
}

// FailureTitle names why a reply failed, as its notice does.
func FailureTitle(failure chatdomain.Failure) string {
	return failureNoticeOf(failure).Title
}

// Composer is the message form of a new or open conversation.
type Composer struct {
	Action string
	Draft  string
	// FieldError explains why the server refused the message.
	FieldError string
	// ModelLabel names the model the message goes to.
	ModelLabel string
	// Models and Selected offer the model choice of a new conversation; an
	// open conversation keeps its model and sets neither, but Model.
	Models   []chatdomain.Model
	Selected string
	Model    string
	// Profiles tell what the gateway applies to each model; nil when the
	// chat does not read them. Preview tells that a message the gateway
	// would pseudonymize is shown for review before it is sent.
	Profiles map[string]chatdomain.ModelProfile
	Preview  bool
	// Disabled refuses input; Help then says why.
	Disabled bool
	Help     string
	// StopPath is the path of the reply being generated: the composer then
	// offers Stop instead of Send.
	StopPath string
	// SwapOOB renders the composer as an out-of-band swap, which a finished
	// stream carries.
	SwapOOB bool
	// AttachLimit bounds the documents of one message, all together;
	// Reattach names the documents to choose again after a refusal.
	AttachLimit int64
	Reattach    []string
}

// pseudonymizations are the notices of the models the composer may send to,
// each with whether it is the one selected. A notice names its model as the
// model select does (labels, from OfferedLabels), so the one shown stays true
// without JavaScript once the member picks another.
func (c Composer) pseudonymizations(labels map[string]string) []pseudonymizationNotice {
	if c.Profiles == nil {
		return nil
	}
	type named struct{ id, name string }
	models := []named{{c.Model, c.ModelLabel}}
	if len(c.Models) > 0 {
		models = models[:0]
		for _, model := range c.Models {
			models = append(models, named{model.ID, labels[model.ID]})
		}
	}
	var notices []pseudonymizationNotice
	for _, model := range models {
		notice, ok := Pseudonymization(c.Profiles, model.id)
		if !ok || model.id == "" {
			continue
		}
		notices = append(notices, pseudonymizationNotice{
			ModelPseudonymization: notice,
			Model:                 model.id,
			ModelName:             model.name,
			Text:                  model.name + " : " + lowerFirst(notice.Label),
			Note:                  previewNote(notice.Tone, c.Preview),
			Selected:              len(c.Models) == 0 || model.id == c.Selected,
		})
	}
	return notices
}

// lowerFirst lowers the first letter of s, which a notice continues after
// the model name.
func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	first, size := utf8.DecodeRuneInString(s)
	return string(unicode.ToLower(first)) + s[size:]
}

type pseudonymizationNotice struct {
	ModelPseudonymization
	Model     string
	ModelName string
	Text      string
	Note      string
	Selected  bool
}

// previewNote tells, in the detail of the status, whether a message is shown
// for review before it leaves, so a held message is never a surprise.
func previewNote(tone PseudonymizationTone, preview bool) string {
	switch {
	case !preview:
		return ""
	case tone == PseudonymizationActive || tone == PseudonymizationPossible:
		return "Si votre message contient des valeurs que la passerelle remplace, un aperçu vous les montre avant l'envoi."
	case tone == PseudonymizationUnavailable:
		return "Vos messages sont envoyés sans aperçu."
	}
	return ""
}

// MessageView is how a message renders in its conversation.
type MessageView struct {
	ModelLabel string
	// ReplyPath is the path of the reply's routes; MessagePath that of a
	// held message's.
	ReplyPath   string
	MessagePath string
	// Latest marks the last message, whose reply can be regenerated.
	Latest bool
}

func messageID(m chatdomain.Message) string {
	return "message-" + strconv.FormatInt(m.ID, 10)
}

func (c Composer) textarea() textarea.Props {
	attributes := templ.Attributes{"aria-describedby": "composer-help"}
	if c.FieldError != "" {
		attributes["aria-describedby"] = "composer-error composer-help"
		attributes["aria-invalid"] = "true"
	}
	placeholder := "Écrivez votre message"
	if c.Disabled {
		placeholder = ""
	}
	return textarea.Props{
		ID:          "composer",
		Name:        "message",
		Value:       c.Draft,
		Rows:        2,
		Placeholder: placeholder,
		// While a reply generates, the draft stays editable rather than
		// disabled, so Stop posts it; only sending waits for the end.
		Disabled:   c.Disabled && c.StopPath == "",
		Class:      "max-h-[260px] min-h-14 resize-none border-0 bg-transparent px-[18px] pt-3.5 pb-1 text-[16px] leading-[26px] shadow-none [field-sizing:content] focus-visible:ring-0 disabled:cursor-not-allowed dark:bg-transparent",
		Attributes: attributes,
	}
}
