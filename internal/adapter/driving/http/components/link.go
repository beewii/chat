package components

import (
	"maps"

	"github.com/a-h/templ"

	"github.com/beewii/chat/internal/adapter/driving/http/ui/button"
)

// linkProps keeps the native link role of a Button rendered with Href, which
// the primitive would otherwise announce as a button.
func linkProps(props button.Props) button.Props {
	attributes := templ.Attributes{}
	maps.Copy(attributes, props.Attributes)
	attributes["role"] = "link"
	props.Attributes = attributes
	return props
}

// currentPage marks the link to the page being shown.
func currentPage(current bool) templ.Attributes {
	if current {
		return templ.Attributes{"aria-current": "page"}
	}
	return nil
}
