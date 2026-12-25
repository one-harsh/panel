package report

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/glamour/styles"

	"github.com/one-harsh/panel/adapters/internal/layout"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

type Layout struct{}

// Collapsed for a file a workflow posts to a code host, where a Markdown
// reader can fold the details away; not collapsed for a terminal, where
// nothing folds.
func (Layout) Markdown(publication surfacev1.Publication, reviewed surfacev1.Revision, collapsed bool) string {
	return layout.Markdown(publication, layout.CommonMark.On(layout.Host{Reviewed: reviewed}), collapsed)
}

// Styled only when the report goes to a terminal: redirected to a file or a
// CI log, it is plain text with no escape codes in it. Whether the terminal
// is dark is the caller's to say, since only the caller can ask it.
func (l Layout) Terminal(publication surfacev1.Publication, reviewed surfacev1.Revision, styled, dark bool, width int) (string, error) {
	style := glamour.WithStandardStyle(styles.NoTTYStyle)
	switch {
	case styled && dark:
		style = glamour.WithStandardStyle(styles.DarkStyle)
	case styled:
		style = glamour.WithStandardStyle(styles.LightStyle)
	}
	renderer, err := glamour.NewTermRenderer(style, glamour.WithWordWrap(width))
	if err != nil {
		return "", fmt.Errorf("report: %w", err)
	}
	// A terminal renderer decodes numeric references, even in code, so one
	// would otherwise hand the terminal a control character. Elsewhere a
	// proposal's code is shown as written.
	rendered, err := renderer.Render(strings.ReplaceAll(l.Markdown(publication, reviewed, false), "&#", "&amp;#"))
	if err != nil {
		return "", fmt.Errorf("report: %w", err)
	}
	return rendered, nil
}
