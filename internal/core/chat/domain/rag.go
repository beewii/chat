package domain

import (
	"errors"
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
// identifier and name of valid UTF-8 within their bounds.
func IsValidCollection(c Collection) bool {
	return c.ID != "" && len(c.ID) <= MaxCollectionIDBytes && utf8.ValidString(c.ID) &&
		c.Name != "" && len(c.Name) <= MaxCollectionNameBytes && utf8.ValidString(c.Name)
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
