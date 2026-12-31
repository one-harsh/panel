package adapter

import (
	"fmt"
	"maps"
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/one-harsh/panel/adapters/github/internal/github"
	"github.com/one-harsh/panel/adapters/internal/layout"
	"github.com/one-harsh/panel/adapters/internal/lines"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

type spot struct {
	path  string
	lines github.Lines
}

// On GitHub, only a comment on a line of the diff can be answered and resolved.
// A blocking finding with no line of its own goes on the diff's first line, so
// that a person can still answer it. An advisory one stays in the summary. One
// pinned to an earlier head has no line of its own in this diff.
func spotOf(finding surfacev1.Finding, diff map[string][]github.Lines, host layout.Host) (spot, bool) {
	if layout.AdvisoryRemains(finding) {
		return spot{}, false
	}
	if !host.Pinned(finding) {
		if on, ok := nearest(finding.Anchor, diff); ok {
			return on, true
		}
	}
	if finding.Severity != surfacev1.FindingSeverityBlocking {
		return spot{}, false
	}
	return firstLine(diff)
}

// Only a thread can settle a risk, so each one the Scout raised gets one.
func spotOfRisk(risk surfacev1.Risk, diff map[string][]github.Lines) (spot, bool) {
	if risk.ID == nil || risk.Anchor == nil {
		return spot{}, false
	}
	if on, ok := nearest(*risk.Anchor, diff); ok {
		return on, true
	}
	return firstLine(diff)
}

func nearest(anchor surfacev1.Anchor, diff map[string][]github.Lines) (spot, bool) {
	own := pathOf(anchor)
	if blocks := diff[own]; len(blocks) > 0 {
		switch anchor.Kind {
		case surfacev1.AnchorKindLines:
			return spot{path: own, lines: lines.Nearest(anchor, blocks)}, true
		case surfacev1.AnchorKindFile:
			return spot{path: own, lines: firstOf(blocks)}, true
		}
	}
	return spot{}, false
}

func firstLine(diff map[string][]github.Lines) (spot, bool) {
	if len(diff) == 0 {
		return spot{}, false
	}
	first := slices.Min(slices.Collect(maps.Keys(diff)))
	return spot{path: first, lines: firstOf(diff[first])}, true
}

func firstOf(blocks []github.Lines) github.Lines {
	return github.Lines{Start: blocks[0].Start, End: blocks[0].Start}
}

func commentOn(finding surfacev1.Finding, closed []surfacev1.ClosedFinding, on spot, host layout.Host) github.LineComment {
	thread := layout.Thread(finding, closed, layout.GitHub.On(host))
	return github.LineComment{
		Path: on.path, Lines: on.lines,
		Body: whereabouts(finding.Anchor, on, host.LinkTo(finding.Anchor, host.PlacedAt(finding))) + thread + "\n\n" + layout.ThreadMarker(finding.ID),
	}
}

func commentOnRisk(risk surfacev1.Risk, closed []surfacev1.ClosedRisk, on spot, host layout.Host) github.LineComment {
	anchor := *risk.Anchor
	about := whereabouts(anchor, on, host.LinkTo(anchor, host.Reviewed))
	if anchor.Kind == surfacev1.AnchorKindFile && pathOf(anchor) == on.path {
		about = "**About lines this change removes from the file.**\n\n"
	}
	return github.LineComment{
		Path: on.path, Lines: on.lines,
		Body: about + layout.RiskThread(risk, closed, layout.GitHub.On(host)) + "\n\n" + layout.RiskMarker(*risk.ID),
	}
}

// A comment that is not on all of what its finding is about says so first.
// The address stands alone on its line, where GitHub shows the code it names.
func whereabouts(anchor surfacev1.Anchor, on spot, link string) string {
	switch {
	case anchor.Kind == surfacev1.AnchorKindChange:
		return "**About the change as a whole.**\n\n"
	case pathOf(anchor) != on.path:
		said := "**About** " + layout.Place(anchor) + ", which has no line in this diff to comment on."
		if link != "" {
			said += "\n\n" + link
		}
		return said + "\n\n"
	case anchor.Kind == surfacev1.AnchorKindFile:
		return "**About the whole file.**\n\n"
	}
	start, end := *anchor.StartLine, *anchor.EndLine
	if on.lines.Start == start && on.lines.End == end {
		return ""
	}
	about := fmt.Sprintf("lines %d–%d", start, end)
	if start == end {
		about = fmt.Sprintf("line %d", start)
	}
	why := "only partly in this block of the diff"
	if on.lines.End < start || end < on.lines.Start {
		why = "which this diff does not show"
	}
	return fmt.Sprintf("**About %s**, %s:\n\n%s\n\n", about, why, link)
}

func (a *Adapter) link(anchor surfacev1.Anchor, at surfacev1.Revision) string {
	return linkTo(a.web, at, anchor)
}

// The adapter's own link, never the review's text: every part of the path is
// escaped, so a name its author chose stays inside the address.
func linkTo(web string, head surfacev1.Revision, anchor surfacev1.Anchor) string {
	if anchor.Kind != surfacev1.AnchorKindLines {
		return ""
	}
	parts := strings.Split(*anchor.Path, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	// GitHub renders Markdown, where lines have no numbers, unless asked not to.
	plain := ""
	if strings.EqualFold(path.Ext(*anchor.Path), ".md") {
		plain = "?plain=1"
	}
	lines := fmt.Sprintf("#L%d", *anchor.StartLine)
	if *anchor.EndLine != *anchor.StartLine {
		lines += fmt.Sprintf("-L%d", *anchor.EndLine)
	}
	return web + "/blob/" + url.PathEscape(string(head)) + "/" + strings.Join(parts, "/") + plain + lines
}
