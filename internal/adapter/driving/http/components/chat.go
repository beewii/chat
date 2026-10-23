package components

import (
	"strconv"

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
	// chat does not read them.
	Profiles map[string]chatdomain.ModelProfile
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
// each with whether it is the one selected.
func (c Composer) pseudonymizations() []pseudonymizationNotice {
	models := []string{c.Model}
	if len(c.Models) > 0 {
		models = models[:0]
		for _, model := range c.Models {
			models = append(models, model.ID)
		}
	}
	var notices []pseudonymizationNotice
	for _, model := range models {
		if notice, ok := Pseudonymization(c.Profiles, model); ok && model != "" {
			notices = append(notices, pseudonymizationNotice{ModelPseudonymization: notice, Model: model, Selected: len(c.Models) == 0 || model == c.Selected})
		}
	}
	return notices
}

type pseudonymizationNotice struct {
	ModelPseudonymization
	Model    string
	Selected bool
}

// MessageView is how a message renders in its conversation.
type MessageView struct {
	ModelLabel string
	// ReplyPath is the path of the reply's routes.
	ReplyPath string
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
		Rows:        3,
		Placeholder: placeholder,
		// While a reply generates, the draft stays read-only rather than
		// disabled, so Stop posts it.
		Disabled:   c.Disabled && c.StopPath == "",
		ReadOnly:   c.StopPath != "",
		Class:      "max-h-60 min-h-[76px] resize-y border-0 bg-transparent text-[15px] shadow-none focus-visible:ring-0 dark:bg-transparent",
		Attributes: attributes,
	}
}
