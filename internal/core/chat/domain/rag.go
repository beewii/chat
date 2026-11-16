package domain

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

var (
	// ErrRAGUnavailable means RAG could not answer: unreachable, timed out,
	// failing, or answering what the chat cannot read.
	ErrRAGUnavailable = errors.New("rag unavailable")
	// ErrUnknownCollection refuses a collection RAG does not list as
	// readable by the member, or one chosen while no collection is offered.
	ErrUnknownCollection = errors.New("rag collection is not readable by the member")
)

const (
	// MaxCollectionIDBytes bounds the collection identifier stored with a
	// conversation.
	MaxCollectionIDBytes = 200
	// MaxCollectionNameBytes bounds the collection name stored with a
	// conversation: RAG names hold at most 100 characters.
	MaxCollectionNameBytes = 400
)

// Collection is a RAG collection, named as RAG named it when it was read.
type Collection struct {
	ID, Name string
}

// IsValidCollection reports whether c fits what the chat stores: a non-empty
// identifier and name of valid UTF-8 without NUL, which the store cannot
// keep, within their bounds.
func IsValidCollection(c Collection) bool {
	return c.ID != "" && len(c.ID) <= MaxCollectionIDBytes && utf8.ValidString(c.ID) && !strings.Contains(c.ID, "\x00") &&
		c.Name != "" && len(c.Name) <= MaxCollectionNameBytes && utf8.ValidString(c.Name) && !strings.Contains(c.Name, "\x00")
}

// Passage is a piece of a document RAG returns for a retrieval query. It
// lives in memory for one request to the gateway and is never stored or
// logged.
type Passage struct {
	Text       string
	Score      float64
	Document   PassageDocument
	Source     PassageSource
	Collection Collection
}

type PassageDocument struct {
	ID, Name, Path string
}

type PassageSource struct {
	ID, Name string
}

// Retrieval asks RAG for at most Limit passages of one collection matching
// Query; a zero Limit takes RAG's default.
type Retrieval struct {
	OrganizationID, CollectionID, Query string
	Limit                               int
}

// ErrRetrievalRefused means RAG refused the retrieval query itself, such as
// a query with no letter or digit: the reply is then written without a
// source.
var ErrRetrievalRefused = errors.New("rag refused the retrieval query")

const (
	// RetrievalLimit is the number of passages asked for one reply.
	RetrievalLimit = 6
	// MaxRetrievalQueryRunes bounds the retrieval query, as RAG does: a
	// longer message is cut.
	MaxRetrievalQueryRunes = 2000
	// MaxCitationNameBytes and MaxCitationPathBytes bound the stored
	// references; a longer value is cut.
	MaxCitationNameBytes = 400
	MaxCitationPathBytes = 2048
)

// Citation is the reference of a passage a reply cites as [Number], never its
// text.
type Citation struct {
	Number                     int
	DocumentName, DocumentPath string
	SourceName, CollectionName string
}

// RetrievalQuery is the retrieval query of a member message: the message as
// typed, without its documents, trimmed and cut to MaxRetrievalQueryRunes.
func RetrievalQuery(content string) string {
	query := strings.TrimSpace(content)
	if utf8.RuneCountInString(query) > MaxRetrievalQueryRunes {
		query = strings.TrimSpace(string([]rune(query)[:MaxRetrievalQueryRunes]))
	}
	return query
}

// citationRules is the system turn of a reply written from RAG passages. It
// is a prompt to the model, not interface copy, so it is not translated: the
// model answers in the language of the question.
const citationRules = `You answer using only the numbered sources given with the user's last message.
Cite every statement you take from a source with its number in square brackets, such as [1] or [2][3], right after the statement.
Do not cite a number that is not among the sources, and do not invent sources.
If the sources do not hold the answer, say so plainly instead of answering from your own knowledge.
Answer in the language of the user's question.`

// AugmentedTurns are the turns of one request to the gateway in a conversation
// linked to a collection: the citation rules as a system turn, then history
// with the numbered passages after its last user turn, for this request
// only. With no passage, the model gets the rules and no source. history is
// left unchanged.
func AugmentedTurns(history []Turn, passages []Passage) []Turn {
	turns := make([]Turn, 0, len(history)+1)
	turns = append(turns, Turn{Role: RoleSystem, Content: citationRules})
	turns = append(turns, history...)
	if len(passages) == 0 {
		return turns
	}
	for i := len(turns) - 1; i > 0; i-- {
		if turns[i].Role == RoleUser {
			turns[i].Content += "\n\n" + sourcesBlock(passages)
			break
		}
	}
	return turns
}

func sourcesBlock(passages []Passage) string {
	var b strings.Builder
	b.WriteString("<sources>")
	for i, passage := range passages {
		b.WriteString("\n<source index=\"" + strconv.Itoa(i+1) + "\">\n")
		b.WriteString(sourceText(passage.Document.Name))
		if passage.Document.Path != "" && passage.Document.Path != passage.Document.Name {
			b.WriteString(" (" + sourceText(passage.Document.Path) + ")")
		}
		b.WriteString("\n" + sourceText(passage.Text) + "\n</source>")
	}
	b.WriteString("\n</sources>")
	return b.String()
}

// sourceTag matches a tag of the sources block, so a document cannot close
// its source early or open another.
var sourceTag = regexp.MustCompile(`(?i)</?\s*sources?\b`)

// sourceText is indexed text as the sources block carries it: without NUL,
// and with any tag of the block broken.
func sourceText(text string) string {
	text = strings.ReplaceAll(text, "\x00", "")
	return sourceTag.ReplaceAllStringFunc(text, func(tag string) string { return "&lt;" + tag[1:] })
}

var citationMarker = regexp.MustCompile(`\[(\d{1,3})\]`)

// Citations are the references of the passages content cites as [n], once
// each and in number order; a number outside the passages is ignored.
func Citations(content string, passages []Passage) []Citation {
	cited := map[int]bool{}
	for _, match := range citationMarker.FindAllStringSubmatch(content, -1) {
		if n, err := strconv.Atoi(match[1]); err == nil && n >= 1 && n <= len(passages) {
			cited[n] = true
		}
	}
	citations := make([]Citation, 0, len(cited))
	for n := 1; n <= len(passages); n++ {
		if !cited[n] {
			continue
		}
		p := passages[n-1]
		citations = append(citations, Citation{
			Number:         n,
			DocumentName:   cut(p.Document.Name, MaxCitationNameBytes),
			DocumentPath:   cut(p.Document.Path, MaxCitationPathBytes),
			SourceName:     cut(p.Source.Name, MaxCitationNameBytes),
			CollectionName: cut(p.Collection.Name, MaxCitationNameBytes),
		})
	}
	return citations
}

// cut keeps at most maxBytes bytes of valid UTF-8 of s, without NUL, which
// the store cannot keep.
func cut(s string, maxBytes int) string {
	s = strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\x00", "")
	if len(s) <= maxBytes {
		return s
	}
	s = s[:maxBytes]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}
