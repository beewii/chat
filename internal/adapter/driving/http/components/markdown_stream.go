package components

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// RenderStreamedMarkdown renders the text of a reply cut mid-stream. The
// stored reply is rendered as written by RenderMarkdown.
func RenderStreamedMarkdown(ctx context.Context, text string) string {
	return RenderMarkdown(ctx, completeStreamedMarkdown(text))
}

var (
	// A last line that only opens a block: a fence, whole or partial, a
	// heading, list or quote marker without its content yet, or a table row.
	openingLine = regexp.MustCompile("^ {0,3}(?:`{3,}[^`]*|~{3,}[^~]*|`{1,2}|~{1,2}|#{1,6}|[-*+]|\\d{1,9}[.)]?|>|\\|.*)\\s*$")
	fenceLine   = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})")
	// The closing fence of an open block, still arriving.
	closingFence = regexp.MustCompile("^ {0,3}(?:`+|~+)\\s*$")
	tableRow     = regexp.MustCompile(`^ {0,3}\|`)
	delimiterRow = regexp.MustCompile(`^ {0,3}\|?\s*:?-+:?\s*(?:\|\s*:?-+:?\s*)*\|?\s*$`)
	// An image or link whose text or target is still arriving.
	partialImage = regexp.MustCompile(`!\[[^\]]*(?:\](?:\([^)]*)?)?$`)
	partialLink  = regexp.MustCompile(`\[([^\][]*)(?:\]\([^)\s]*)?$`)
)

// completeStreamedMarkdown makes text, a reply cut mid-stream, render without
// syntax waiting for its end: it holds back a last line that only opens a
// block and a table whose delimiter row has not arrived, shows the text of a
// link whose target is incomplete and drops an incomplete image, and closes
// the code spans and emphasis the last paragraph left open. Text inside an
// open code fence renders as code already: only its closing fence, while it
// arrives, is held back.
func completeStreamedMarkdown(text string) string {
	cut := strings.LastIndexByte(text, '\n') + 1
	body, last := text[:cut], text[cut:]
	if fenceOpen(body) {
		if closingFence.MatchString(last) {
			return body
		}
		return text
	}
	if openingLine.MatchString(last) {
		last = ""
	}
	text = dropHeaderOnlyTable(body + last)
	paragraph := strings.LastIndex(text, "\n\n") + 1
	// A fenced block closed in the last paragraph is code: only the text
	// after it is completed.
	paragraph = max(paragraph, afterLastFence(text))
	head, tail := text[:paragraph], text[paragraph:]
	// A bracket inside a code span is code, never a link.
	if loc := partialImage.FindStringIndex(tail); loc != nil && !inCodeSpan(tail, loc[0]) {
		tail = tail[:loc[0]]
	} else if loc := partialLink.FindStringSubmatchIndex(tail); loc != nil && !inCodeSpan(tail, loc[0]) {
		tail = tail[:loc[0]] + tail[loc[2]:loc[3]]
	}
	return head + closeInlineSpans(tail)
}

// fenceOpen reports whether the complete lines of text leave a code fence
// open.
func fenceOpen(text string) bool {
	var opener string
	for line := range strings.SplitSeq(text, "\n") {
		marker := fenceLine.FindStringSubmatch(line)
		switch {
		case marker == nil:
		case opener == "":
			opener = marker[1]
		case marker[1][0] == opener[0] && len(marker[1]) >= len(opener) && strings.TrimSpace(strings.TrimLeft(line, " "+marker[1][:1])) == "":
			opener = ""
		}
	}
	return opener != ""
}

// afterLastFence returns the offset just after the last fence line of text,
// or 0 without one.
func afterLastFence(text string) int {
	after, offset := 0, 0
	for line := range strings.SplitAfterSeq(text, "\n") {
		offset += len(line)
		if fenceLine.MatchString(line) {
			after = offset
		}
	}
	return after
}

// dropHeaderOnlyTable removes the rows text ends with while none of them is
// the delimiter row that makes them a table: until then they would render as
// a paragraph of pipes.
func dropHeaderOnlyTable(text string) string {
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	first := len(lines)
	for first > 0 && tableRow.MatchString(lines[first-1]) {
		first--
	}
	switch {
	case first == len(lines) || slices.ContainsFunc(lines[first:], delimiterRow.MatchString):
		return text
	case first == 0:
		return ""
	}
	return strings.Join(lines[:first], "\n") + "\n"
}

// inCodeSpan reports whether offset at of paragraph lies inside a code span,
// closed or not.
func inCodeSpan(paragraph string, at int) bool {
	code := ""
	for i := 0; i < at; {
		c := paragraph[i]
		if c == '\\' && code == "" {
			i += 2
			continue
		}
		end := i
		for end < len(paragraph) && paragraph[end] == c {
			end++
		}
		if c == '`' {
			switch run := paragraph[i:end]; {
			case code == "":
				code = run
			case run == code:
				code = ""
			}
		}
		i = max(end, i+1)
	}
	return code != ""
}

// opener is a code span or emphasis left open, at offset at of its
// paragraph.
type opener struct {
	marker string
	at     int
}

// closeInlineSpans closes the code spans and the emphasis (**, *, ~~) that
// paragraph leaves open, innermost first. An opener with nothing after it yet
// is dropped instead, since closing it would show both markers.
func closeInlineSpans(paragraph string) string {
	var open []opener
	// lineBlank holds until the line being scanned shows a non-space byte.
	lineBlank := true
	toggle := func(marker string, at, end int) {
		before, after := ' ', ' '
		if at > 0 {
			before = rune(paragraph[at-1])
		}
		if end < len(paragraph) {
			after = rune(paragraph[end])
		}
		if i := slices.IndexFunc(open, func(o opener) bool { return o.marker == marker }); i >= 0 {
			// Only a run that follows text closes.
			if !unicode.IsSpace(before) {
				open = slices.Delete(open, i, i+1)
			}
			return
		}
		// Only a run that precedes text opens, or ends the text, which may
		// be its text yet to come; a list item's bullet does not.
		if (end == len(paragraph) || !unicode.IsSpace(after)) && !(lineBlank && marker == "*" && after == ' ') {
			open = append(open, opener{marker: marker, at: at})
		}
	}
	code := ""
	for i := 0; i < len(paragraph); {
		c := paragraph[i]
		// A backslash escapes outside code spans only.
		if c == '\\' && code == "" {
			lineBlank = false
			i += 2
			continue
		}
		end := i
		for end < len(paragraph) && paragraph[end] == c {
			end++
		}
		run := paragraph[i:end]
		switch {
		case c == '\n':
		case c == '`' && code == "":
			code = run
			open = append(open, opener{marker: run, at: i})
		case c == '`' && run == code:
			code = ""
			open = open[:len(open)-1]
		case code != "":
		case c == '*' && len(run) == 3:
			toggle("**", i, end)
			toggle("*", i+2, end)
		case c == '*' && len(run) <= 2:
			toggle(run, i, end)
		case c == '~' && len(run) == 2:
			toggle(run, i, end)
		case c == '~' && end == len(paragraph):
			// Half of a strikethrough marker still arriving.
			open = append(open, opener{marker: run, at: i})
		}
		lineBlank = c == '\n' || (c == ' ' && lineBlank)
		i = max(end, i+1)
	}
	slices.SortFunc(open, func(a, b opener) int { return b.at - a.at })
	for _, o := range open {
		rest := paragraph[o.at+len(o.marker):]
		switch {
		case strings.TrimSpace(rest) == "":
			paragraph = strings.TrimRightFunc(paragraph[:o.at], unicode.IsSpace)
		case strings.HasPrefix(o.marker, "`"):
			paragraph += o.marker
		default:
			paragraph = strings.TrimRightFunc(paragraph, unicode.IsSpace) + o.marker
		}
	}
	return paragraph
}
