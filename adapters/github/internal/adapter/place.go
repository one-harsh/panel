package adapter

import (
	"fmt"
	"maps"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/one-harsh/panel/adapters/github/internal/github"
	"github.com/one-harsh/panel/adapters/internal/layout"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

type spot struct {
	path  string
	lines github.Lines
}

// On GitHub, only a comment on a line of the diff can be answered and resolved.
// A blocking finding with no line of its own goes on the diff's first line, so
// that a person can still answer it. An advisory one stays in the summary.
func spotOf(finding surfacev1.Finding, diff map[string][]github.Lines) (spot, bool) {
	if advisoryRemains(finding) {
		return spot{}, false
	}
	own := pathOf(finding.Anchor)
	if blocks := diff[own]; len(blocks) > 0 {
		switch finding.Anchor.Kind {
		case surfacev1.AnchorKindLines:
			return spot{path: own, lines: nearest(finding.Anchor, blocks)}, true
		case surfacev1.AnchorKindFile:
			return spot{path: own, lines: firstOf(blocks)}, true
		}
	}
	if finding.Severity != surfacev1.FindingSeverityBlocking || len(diff) == 0 {
		return spot{}, false
	}
	first := slices.Min(slices.Collect(maps.Keys(diff)))
	return spot{path: first, lines: firstOf(diff[first])}, true
}

// What remains of a withdrawn finding is told on that finding's thread. Merged
// into a blocking finding, it needs a thread that a person can resolve.
func advisoryRemains(finding surfacev1.Finding) bool {
	return finding.RemainsOf != nil && finding.Severity == surfacev1.FindingSeverityAdvisory
}

func firstOf(blocks []github.Lines) github.Lines {
	return github.Lines{Start: blocks[0].Start, End: blocks[0].Start}
}

// GitHub takes a comment only within one block of the diff, so a finding sits
// on what the first block it touches holds of it, or else on the shown line
// nearest to it.
func nearest(anchor surfacev1.Anchor, blocks []github.Lines) github.Lines {
	start, end := *anchor.StartLine, *anchor.EndLine
	var closest, distance = 0, -1
	for _, block := range blocks {
		if start <= block.End && block.Start <= end {
			return github.Lines{Start: max(start, block.Start), End: min(end, block.End)}
		}
		line, away := block.Start, block.Start-end
		if block.End < start {
			line, away = block.End, start-block.End
		}
		if distance < 0 || away < distance {
			closest, distance = line, away
		}
	}
	return github.Lines{Start: closest, End: closest}
}

func commentOn(finding surfacev1.Finding, on spot, link func(surfacev1.Anchor) string) github.LineComment {
	thread := layout.Thread(finding, layout.GitHub.On(layout.Host{LinkTo: link}))
	return github.LineComment{
		Path: on.path, Lines: on.lines,
		Body: whereabouts(finding.Anchor, on, link(finding.Anchor)) + thread + "\n\n" + threadMarkerOf(finding.ID),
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

// Escaped as a query, an id holds no character that could end the comment
// that hides it.
func threadMarkerOf(finding string) string {
	return "<!-- panel:finding:" + url.QueryEscape(finding) + " -->"
}

// Only as a comment's last words, since a proposal above it can quote one.
var threadMarker = regexp.MustCompile(`<!-- panel:finding:(\S+) -->\s*$`)

func findingOf(body string) (string, bool) {
	held := threadMarker.FindStringSubmatch(body)
	if held == nil {
		return "", false
	}
	finding, err := url.QueryUnescape(held[1])
	return finding, err == nil
}
