package components

import (
	"context"

	"github.com/beewii/chat/internal/i18n"
)

type returnToKey struct{}

// WithReturnTo records the local page a language switch returns to.
func WithReturnTo(ctx context.Context, path string) context.Context {
	return context.WithValue(ctx, returnToKey{}, path)
}

// ReturnTo is the page recorded by WithReturnTo, or the home page.
func ReturnTo(ctx context.Context) string {
	if path, ok := ctx.Value(returnToKey{}).(string); ok {
		return path
	}
	return "/"
}

// t translates a message key in the request language.
func t(ctx context.Context, key string, args ...any) string { return i18n.T(ctx, key, args...) }
