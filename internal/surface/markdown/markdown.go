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
	if _, err := io.WriteString(m.out, Document(publication, true)); err != nil {
		return fmt.Errorf("markdown: %w", err)
	}
	return nil
}

func Document(publication surface.Publication, collapsed bool) string {
	var b strings.Builder
	b.WriteString(publication.Summary)
	if details := publication.Details; details.Body != "" {
		if collapsed {
			fmt.Fprintf(&b, "\n\n<details>\n<summary>%s</summary>\n\n%s\n\n</details>", surface.Inline(details.Title), details.Body)
		} else {
			fmt.Fprintf(&b, "\n\n## %s\n\n%s", surface.Inline(details.Title), details.Body)
		}
	}
	// In one document, what blocks is never found among the advisories.
	// Nothing is silently lost: a thread that is not blocking is advisory.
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
	document := b.String()
	if publication.Trailer != "" {
		document = strings.TrimRight(document, "\n")
		if collapsed {
			document += "\n\n<sub>" + publication.Trailer + "</sub>"
		} else {
			document += "\n\n*" + publication.Trailer + "*"
		}
	}
	// Whatever reaches a reader, a review's text never carries a control
	// character to their screen.
	return surface.Literal(document) + "\n"
}
