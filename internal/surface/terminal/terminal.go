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
	"github.com/one-harsh/panel/internal/surface/markdown"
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
	style := glamour.WithStandardStyle("notty")
	if t.styled {
		style = glamour.WithAutoStyle()
	}
	renderer, err := glamour.NewTermRenderer(style, glamour.WithWordWrap(wrapAt))
	if err != nil {
		return fmt.Errorf("terminal: %w", err)
	}
	// A terminal renderer decodes numeric references, even in code, so one
	// would otherwise hand the terminal a control character. Elsewhere a
	// proposal's code is shown as written.
	rendered, err := renderer.Render(strings.ReplaceAll(markdown.Document(publication, false), "&#", "&amp;#"))
	if err != nil {
		return fmt.Errorf("terminal: %w", err)
	}
	if _, err := io.WriteString(t.out, rendered); err != nil {
		return fmt.Errorf("terminal: %w", err)
	}
	return nil
}
