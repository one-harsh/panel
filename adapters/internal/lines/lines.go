package lines

import surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"

// Lines of the head, both ends included.
type Range struct {
	Start, End int
}

// GitHub takes a comment only within one block of the diff, and GitLab does not
// say, so both keep to one. A finding sits on what the first block it touches
// holds of it, or else on the shown line nearest to it.
func Nearest(anchor surfacev1.Anchor, blocks []Range) Range {
	start, end := *anchor.StartLine, *anchor.EndLine
	var closest, distance = 0, -1
	for _, block := range blocks {
		if start <= block.End && block.Start <= end {
			return Range{Start: max(start, block.Start), End: min(end, block.End)}
		}
		line, away := block.Start, block.Start-end
		if block.End < start {
			line, away = block.End, start-block.End
		}
		if distance < 0 || away < distance {
			closest, distance = line, away
		}
	}
	return Range{Start: closest, End: closest}
}
