// Package terminal is the surface for a review read in a terminal: the
// publication laid out as one report.
package terminal

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/charmbracelet/glamour"

	"github.com/one-harsh/panel/internal/surface"
)

const wrapAt = 100

type Terminal struct {
	out    io.Writer
	styled bool
}

// Styled only when the report goes to a terminal: redirected to a file or a
// CI log, it is plain text with no escape codes in it.
func New(out io.Writer, styled bool) *Terminal {
	return &Terminal{out: out, styled: styled}
}

func (t *Terminal) Capabilities() surface.Capabilities {
	return surface.Capabilities{}
}

func (t *Terminal) Publish(_ context.Context, publication surface.Publication) error {
	var b strings.Builder
	b.WriteString(publication.Summary)
	if len(publication.Threads) > 0 {
		b.WriteString("\n\n## Threads\n")
	}
	for _, thread := range publication.Threads {
		fmt.Fprintf(&b, "\n### %s\n\n%s\n", surface.Code(surface.Place(thread.Anchor)), thread.Body)
	}

	style := glamour.WithStandardStyle("notty")
	if t.styled {
		style = glamour.WithAutoStyle()
	}
	renderer, err := glamour.NewTermRenderer(style, glamour.WithWordWrap(wrapAt))
	if err != nil {
		return fmt.Errorf("terminal: %w", err)
	}
	// Whatever reaches it, a terminal is never driven by the text of a review:
	// no control character, and no numeric reference a renderer would decode
	// into one.
	rendered, err := renderer.Render(strings.ReplaceAll(surface.Literal(b.String()), "&#", "&amp;#"))
	if err != nil {
		return fmt.Errorf("terminal: %w", err)
	}
	if _, err := io.WriteString(t.out, rendered); err != nil {
		return fmt.Errorf("terminal: %w", err)
	}
	return nil
}
