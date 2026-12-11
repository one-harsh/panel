// Package markdown is the surface for a review kept as one Markdown document,
// such as a file a workflow posts to a code host. It also lays out that
// document for any surface that shows a review as a single report.
package markdown

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/surface"
)

type Markdown struct {
	out io.Writer
}

func New(out io.Writer) *Markdown {
	return &Markdown{out: out}
}

func (m *Markdown) Capabilities() surface.Capabilities {
	return surface.Capabilities{}
}

func (m *Markdown) Publish(_ context.Context, publication surface.Publication) error {
	if _, err := io.WriteString(m.out, Document(publication)); err != nil {
		return fmt.Errorf("markdown: %w", err)
	}
	return nil
}

func Document(publication surface.Publication) string {
	var b strings.Builder
	b.WriteString(publication.Summary)
	// Laid out in one document, what blocks comes first under its own heading,
	// so it is never found among the advisories. Anything not blocking is
	// advisory, so no thread is left out of both.
	var blocking, advisory []surface.Thread
	for _, thread := range publication.Threads {
		if thread.Severity == review.SeverityBlocking {
			blocking = append(blocking, thread)
		} else {
			advisory = append(advisory, thread)
		}
	}
	for _, group := range []struct {
		title   string
		threads []surface.Thread
	}{{"Blocking", blocking}, {"Advisory", advisory}} {
		if len(group.threads) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n\n## %s (%d)\n", group.title, len(group.threads))
		for _, thread := range group.threads {
			fmt.Fprintf(&b, "\n### %s\n\n%s\n", surface.Code(surface.Place(thread.Anchor)), thread.Body)
		}
	}
	// Whatever reaches a reader, a review's text never carries a control
	// character to their screen.
	return surface.Literal(b.String()) + "\n"
}
