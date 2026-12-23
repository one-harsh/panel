package adapter

import (
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/one-harsh/panel/adapters/github/internal/github"
	"github.com/one-harsh/panel/adapters/internal/layout"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// GitHub takes a comment only within one block of the diff, so a finding sits
// on what the first block it touches holds of it, or else on the shown line
// nearest to it.
func spot(anchor surfacev1.Anchor, blocks []github.Lines) (github.Lines, bool) {
	if anchor.Kind != surfacev1.AnchorKindLines || len(blocks) == 0 {
		return github.Lines{}, false
	}
	start, end := *anchor.StartLine, *anchor.EndLine
	var nearest, distance = 0, -1
	for _, block := range blocks {
		if start <= block.End && block.Start <= end {
			return github.Lines{Start: max(start, block.Start), End: min(end, block.End)}, true
		}
		line, away := block.Start, block.Start-end
		if block.End < start {
			line, away = block.End, start-block.End
		}
		if distance < 0 || away < distance {
			nearest, distance = line, away
		}
	}
	return github.Lines{Start: nearest, End: nearest}, true
}

func commentOn(finding surfacev1.Finding, on github.Lines, link string) github.LineComment {
	return github.LineComment{
		Path: *finding.Anchor.Path, Lines: on,
		Body: whereabouts(finding.Anchor, on, link) + layout.Thread(finding, layout.GitHub) + "\n\n" + threadMarkerOf(finding.ID),
	}
}

// A comment that is not on all of what its finding is about says so first.
// The address stands alone on its line, where GitHub shows the code it names.
func whereabouts(anchor surfacev1.Anchor, on github.Lines, link string) string {
	start, end := *anchor.StartLine, *anchor.EndLine
	if on.Start == start && on.End == end {
		return ""
	}
	about := fmt.Sprintf("lines %d–%d", start, end)
	if start == end {
		about = fmt.Sprintf("line %d", start)
	}
	why := "only partly in this block of the diff"
	if on.End < start || end < on.Start {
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
