package adapter

import (
	"maps"
	"slices"

	"github.com/one-harsh/panel/adapters/gitlab/internal/gitlab"
	"github.com/one-harsh/panel/adapters/internal/layout"
	"github.com/one-harsh/panel/adapters/internal/lines"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// A blocking finding with no changed file of its own goes on the first line the
// diff shows, or else on its first file, so that it still has a thread. An
// advisory one stays in the summary, as does an advisory that remains of a
// withdrawn finding. One pinned to an earlier head has no line of its own here.
func spotOf(finding surfacev1.Finding, files map[string]gitlab.File, host layout.Host) (gitlab.Spot, bool) {
	if layout.AdvisoryRemains(finding) {
		return gitlab.Spot{}, false
	}
	if !host.Pinned(finding) {
		if on, ok := nearest(finding.Anchor, files); ok {
			return on, true
		}
	}
	if finding.Severity != surfacev1.FindingSeverityBlocking {
		return gitlab.Spot{}, false
	}
	return anyLine(files)
}

// Only a thread can settle a risk, so each one the Scout raised gets one.
func spotOfRisk(anchor surfacev1.Anchor, files map[string]gitlab.File) (gitlab.Spot, bool) {
	if on, ok := nearest(anchor, files); ok {
		return on, true
	}
	return anyLine(files)
}

func nearest(anchor surfacev1.Anchor, files map[string]gitlab.File) (gitlab.Spot, bool) {
	if anchor.Path == nil {
		return gitlab.Spot{}, false
	}
	own, changed := files[*anchor.Path]
	if !changed {
		return gitlab.Spot{}, false
	}
	on := gitlab.Spot{File: own}
	if anchor.Kind == surfacev1.AnchorKindLines && len(own.Blocks) > 0 {
		on.Lines = lines.Nearest(anchor, own.Blocks)
	}
	return on, true
}

func anyLine(files map[string]gitlab.File) (gitlab.Spot, bool) {
	if len(files) == 0 {
		return gitlab.Spot{}, false
	}
	paths := slices.Sorted(maps.Keys(files))
	for _, path := range paths {
		if blocks := files[path].Blocks; len(blocks) > 0 {
			return gitlab.Spot{File: files[path], Lines: lines.Range{Start: blocks[0].Start, End: blocks[0].Start}}, true
		}
	}
	return gitlab.Spot{File: files[paths[0]]}, true
}

func threadOf(finding surfacev1.Finding, closed []surfacev1.ClosedFinding, on gitlab.Spot, host layout.Host) string {
	return whereabouts(finding.Anchor, on, host.LinkTo(finding.Anchor, host.PlacedAt(finding))) +
		layout.Thread(finding, closed, layout.GitLab.On(host))
}

func riskThreadOf(risk surfacev1.Risk, closed []surfacev1.ClosedRisk, on gitlab.Spot, host layout.Host) string {
	anchor := *risk.Anchor
	about := whereabouts(anchor, on, host.LinkTo(anchor, host.Reviewed))
	// A risk is on its file when the lines it cites are ones the change removed.
	if anchor.Kind == surfacev1.AnchorKindFile && *anchor.Path == on.File.Path {
		about = "**About lines this change removes from the file.**\n\n"
	}
	return about + layout.RiskThread(risk, closed, layout.GitLab.On(host))
}

// A thread that is not on exactly what its finding is about says so first.
func whereabouts(anchor surfacev1.Anchor, on gitlab.Spot, link string) string {
	if anchor.Kind == surfacev1.AnchorKindChange {
		return "**About the change as a whole.**\n\n"
	}
	if *anchor.Path == on.File.Path &&
		(anchor.Kind == surfacev1.AnchorKindFile || on.Lines == lines.Range{Start: *anchor.StartLine, End: *anchor.EndLine}) {
		return ""
	}
	place := layout.Place(anchor)
	if link != "" {
		place = "[" + place + "](" + link + ")"
	}
	return "**About** " + place + ".\n\n"
}
