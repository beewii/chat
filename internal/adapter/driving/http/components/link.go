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

// searchLinkAttributes announce Ctrl K on the search link, which chat.js
// follows on that shortcut.
func searchLinkAttributes(current bool) templ.Attributes {
	attributes := templ.Attributes{"aria-keyshortcuts": "Control+K", "data-open-search": true}
	maps.Copy(attributes, currentPage(current))
	return attributes
}

// mergeAttributes joins attribute sets, the later ones winning.
func mergeAttributes(sets ...templ.Attributes) templ.Attributes {
	merged := templ.Attributes{}
	for _, set := range sets {
		maps.Copy(merged, set)
	}
	return merged
}
