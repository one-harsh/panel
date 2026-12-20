package report

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/glamour/styles"
	"github.com/muesli/termenv"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

type Layout struct{}

// Collapsed for a file a workflow posts to a code host, where a Markdown
// reader can fold the details away; not collapsed for a terminal, where
// nothing folds.
func (Layout) Markdown(publication surfacev1.Publication, collapsed bool) string {
	return document(compose(publication), valueOf(publication.Trailer), collapsed)
}

// Styled only when the report goes to a terminal: redirected to a file or a
// CI log, it is plain text with no escape codes in it.
func (l Layout) Terminal(publication surfacev1.Publication, styled bool, width int) (string, error) {
	style := glamour.WithStandardStyle(styles.NoTTYStyle)
	if styled {
		// Glamour's own choice turns plain whenever standard output is not a
		// terminal, which the caller has already decided: only the background
		// is left to choose.
		style = glamour.WithStandardStyle(styles.LightStyle)
		if termenv.HasDarkBackground() {
			style = glamour.WithStandardStyle(styles.DarkStyle)
		}
	}
	renderer, err := glamour.NewTermRenderer(style, glamour.WithWordWrap(width))
	if err != nil {
		return "", fmt.Errorf("report: %w", err)
	}
	// A terminal renderer decodes numeric references, even in code, so one
	// would otherwise hand the terminal a control character. Elsewhere a
	// proposal's code is shown as written.
	rendered, err := renderer.Render(strings.ReplaceAll(l.Markdown(publication, false), "&#", "&amp;#"))
	if err != nil {
		return "", fmt.Errorf("report: %w", err)
	}
	return rendered, nil
}

func document(report composed, trailer string, collapsed bool) string {
	var b strings.Builder
	b.WriteString(report.summary)
	if details := report.details; details.body != "" {
		if collapsed {
			fmt.Fprintf(&b, "\n\n<details>\n<summary>%s</summary>\n\n%s\n\n</details>", inline(details.title), details.body)
		} else {
			fmt.Fprintf(&b, "\n\n## %s\n\n%s", inline(details.title), details.body)
		}
	}
	// In one document, what blocks is never found among the advisories.
	// Nothing is silently lost: a thread that is not blocking is advisory.
	var blocking, advisory []thread
	for _, thread := range report.threads {
		if thread.severity == surfacev1.FindingSeverityBlocking {
			blocking = append(blocking, thread)
		} else {
			advisory = append(advisory, thread)
		}
	}
	for _, group := range []struct {
		title   string
		threads []thread
	}{{"Blocking", blocking}, {"Advisory", advisory}} {
		if len(group.threads) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n\n## %s (%d)\n", group.title, len(group.threads))
		for _, thread := range group.threads {
			fmt.Fprintf(&b, "\n### %s\n\n%s\n", code(place(thread.anchor)), thread.body)
		}
	}
	document := b.String()
	if trailer != "" {
		document = strings.TrimRight(document, "\n")
		if collapsed {
			document += "\n\n<sub>" + trailer + "</sub>"
		} else {
			document += "\n\n*" + trailer + "*"
		}
	}
	// Whatever reaches a reader, a review's text never carries a control
	// character to their screen.
	return literal(document) + "\n"
}
