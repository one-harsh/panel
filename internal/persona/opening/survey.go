package opening

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/rules"
)

// The most a Scout reads whole. A larger change is never planned from part of
// its diff, so no plan rests on code its Scout never saw.
const maxSurveyBytes = 256 << 10

// Guidance and Notes come from the base revision, and Listing and Readme from
// the merge base, so a change cannot choose the context it is planned in.
type Survey struct {
	OperatorGuidance string
	Guidance         []Note
	Notes            []Note
	Listing          []string
	Readme           Note
	Change           review.Change
	Diff             repository.Patch
	Hunks            []review.Hunk
	Excluded         []review.Exclusion
	MarkedByChange   []review.Exclusion
	Unchanged        []review.Hunk
	Rules            rules.Rules
	Flagged          []string
}

type Surveyed struct {
	opening        []inference.Segment
	assignment     string
	hunks          map[string][]review.Hunk
	unchanged      []string
	unplanned      string
	issuesNotWhole int
}

// The Scout places what it reads: each block of the diff it is shown gets a
// number, standing for every hunk inside it, so the Scout never has to split
// what it cannot see as split. The numbers are made here once, so the opening
// and what the Scout submits cannot disagree on what one means.
func PrepareSurvey(s Survey) (Surveyed, error) {
	// Rules naming no lens were never merged, since a review always examines
	// with one, and the Scout would be told every lens is off.
	if len(s.Rules.Lenses) == 0 {
		return Surveyed{}, errors.New("opening: the rules name no lens to examine with")
	}
	excluded := paths(s.Excluded)
	blocks, err := group(s.Diff.Hunks, s.Hunks, excluded)
	if err != nil {
		return Surveyed{}, err
	}
	numbers := map[int]string{}
	hunks := map[string][]review.Hunk{}
	var unchanged []string
	for i := range s.Diff.Hunks {
		if within, ok := blocks[i]; ok {
			number := "h" + strconv.Itoa(len(hunks)+1)
			numbers[i], hunks[number] = number, within
			// The Scout cannot split a block, so one holding any changed hunk
			// is examined anew whole.
			if !slices.ContainsFunc(within, func(h review.Hunk) bool { return !slices.Contains(s.Unchanged, h) }) {
				unchanged = append(unchanged, number)
			}
		}
	}

	marked := paths(s.MarkedByChange)
	diff := numberedDiff(s.Diff, numbers, func(path string) bool { return excluded[path] || marked[path] })
	if len(diff) > maxSurveyBytes {
		return Surveyed{hunks: hunks, unplanned: fmt.Sprintf(
			"the change is too large to read whole: %d KiB of diff, and the most is %d KiB", len(diff)>>10, maxSurveyBytes>>10)}, nil
	}

	parts, _, issuesNotWhole := contextMaterial(s.OperatorGuidance, s.Guidance, s.Notes, s.Listing, s.Readme, s.Change)
	if strings.TrimSpace(diff) == "" {
		parts = append(parts, "The diff shows no lines outside the files listed below.")
	} else {
		parts = append(parts, wrap(kindDiff, diff))
	}
	if len(s.Excluded) > 0 {
		parts = append(parts, wrap(kindExcluded, describeExcluded(s.Excluded)))
	}
	if len(s.MarkedByChange) > 0 {
		parts = append(parts, wrap(kindMarked, describeMarked(s.MarkedByChange, s.Diff.Hunks, numbers)))
	}
	return Surveyed{
		opening:        []inference.Segment{{Text: strings.Join(parts, "\n\n")}},
		assignment:     scoutAssignment(s.Rules, s.Flagged, unchanged),
		hunks:          hunks,
		unchanged:      unchanged,
		issuesNotWhole: issuesNotWhole,
	}, nil
}

func (s Surveyed) Opening() []inference.Segment {
	return slices.Clone(s.opening)
}

func (s Surveyed) Assignment() string {
	return s.assignment
}

func (s Surveyed) Unchanged() []string {
	return slices.Clone(s.unchanged)
}

// Unplanned is why the change cannot be planned at all, and empty when it can.
func (s Surveyed) Unplanned() string {
	return s.unplanned
}

func (s Surveyed) IssuesNotWhole() int {
	return s.issuesNotWhole
}

const UnchangedLine = "Unchanged since the last complete review, which examined them: "

// The rules stand in the assignment rather than among what the Scout
// evaluates, since it must follow them; a review under the default rules that
// flag nothing is given exactly the assignment it always was. Which blocks
// are unchanged is Panel's own word, never the material's, so it stands there
// too.
func scoutAssignment(applied rules.Rules, flagged, unchanged []string) string {
	if applied.Default() && len(flagged) == 0 && len(unchanged) == 0 {
		return `<assignment role="scout"/>`
	}
	var sections []string
	if !applied.Default() {
		sections = append(sections, ruleLines(applied))
	}
	if len(flagged) > 0 {
		sections = append(sections, "The rules already flag this change for a person; raise none of these again:\n- "+strings.Join(flagged, "\n- "))
	}
	if len(unchanged) > 0 {
		sections = append(sections, UnchangedLine+strings.Join(unchanged, ", ")+".\n"+
			"Leave these out of the partitions and plan the rest, but work out risks over the whole change. "+
			"Only if the rest changes what the change sets out to do, or how its parts connect, give widen and place every block.")
	}
	return `<assignment role="scout">` + "\n" + strings.Join(sections, "\n\n") + "\n</assignment>"
}

func ruleLines(applied rules.Rules) string {
	lines := []string{"This review's rules:"}
	if off := applied.Off(); len(off) > 0 {
		verb, them := "is", "it"
		if len(off) > 1 {
			verb, them = "are", "them"
		}
		lines = append(lines, fmt.Sprintf("- It examines with %s; %s %s turned off, so neither assign nor skip %s.",
			listed(applied.Lenses, "and"), listed(off, "and"), verb, them))
	}
	for _, entry := range applied.NeverSkip {
		lines = append(lines, fmt.Sprintf("- Never skip %s on a partition holding a file matching %s: assign it there.",
			listed(entry.Lenses, "or"), quoted(entry.Paths)))
	}
	return strings.Join(lines, "\n")
}

func quoted(patterns []string) string {
	each := make([]string, len(patterns))
	for i, pattern := range patterns {
		each[i] = rules.Quote(pattern)
	}
	return strings.Join(each, " or ")
}

func listed(lenses []review.Lens, conjunction string) string {
	names := make([]string, len(lenses))
	for i, lens := range lenses {
		names[i] = string(lens)
	}
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " " + conjunction + " " + names[len(names)-1]
}

func (s Surveyed) Hunks() map[string][]review.Hunk {
	hunks := make(map[string][]review.Hunk, len(s.hunks))
	for number, within := range s.hunks {
		hunks[number] = slices.Clone(within)
	}
	return hunks
}

func paths(of []review.Exclusion) map[string]bool {
	set := map[string]bool{}
	for _, exclusion := range of {
		set[exclusion.Hunk.Path] = true
	}
	return set
}

// Every block the Scout is shown must hold a changed hunk, or it would be
// given a number that places nothing.
func group(blocks, hunks []review.Hunk, excluded map[string]bool) (map[int][]review.Hunk, error) {
	var kept []review.Hunk
	for _, hunk := range hunks {
		if !excluded[hunk.Path] {
			kept = append(kept, hunk)
		}
	}
	grouped, err := place(blocks, kept)
	if err != nil {
		return nil, err
	}
	for i, block := range blocks {
		if _, ok := grouped[i]; !ok && !excluded[block.Path] {
			return nil, fmt.Errorf("opening: the diff shows %s, which holds no changed hunk", describeHunk(block))
		}
	}
	return grouped, nil
}

// Each hunk joins the block of the same file that starts at or before it, on
// the side where it has lines: a hunk that only adds has no old lines to
// place it by.
func place(blocks, hunks []review.Hunk) (map[int][]review.Hunk, error) {
	byPath := map[string][]int{}
	for i, block := range blocks {
		byPath[block.Path] = append(byPath[block.Path], i)
	}
	placed := map[int][]review.Hunk{}
	for _, hunk := range hunks {
		i, ok := blockOf(hunk, blocks, byPath[hunk.Path])
		if !ok {
			return nil, fmt.Errorf("opening: the diff shows no block holding %s", describeHunk(hunk))
		}
		placed[i] = append(placed[i], hunk)
	}
	return placed, nil
}

func lineless(hunk review.Hunk) bool {
	return hunk.OldStart == 0 && hunk.OldLines == 0 && hunk.NewStart == 0 && hunk.NewLines == 0
}

func blockOf(hunk review.Hunk, blocks []review.Hunk, candidates []int) (int, bool) {
	if lineless(hunk) {
		for _, i := range candidates {
			if lineless(blocks[i]) {
				return i, true
			}
		}
		return 0, false
	}
	side := func(h review.Hunk) (int, int) {
		if hunk.OldLines > 0 {
			return h.OldStart, h.OldLines
		}
		return h.NewStart, h.NewLines
	}
	start, lines := side(hunk)
	found := -1
	for _, i := range candidates {
		if blockStart, blockLines := side(blocks[i]); blockLines > 0 && blockStart <= start {
			found = i
		}
	}
	if found < 0 {
		return 0, false
	}
	blockStart, blockLines := side(blocks[found])
	return found, start+lines <= blockStart+blockLines
}

// A number stands on its own line above its block: no line of a diff starts
// with "[", so it cannot be read as part of the code. A file that changed
// without a changed line has no block header, so its number stands above the
// file's.
func numberedDiff(diff repository.Patch, numbers map[int]string, hidden func(string) bool) string {
	var b strings.Builder
	next, hide := 0, false
	for line := range strings.Lines(diff.Text) {
		switch {
		case strings.HasPrefix(line, "diff --git ") && next < len(diff.Hunks):
			block := diff.Hunks[next]
			hide = hidden(block.Path)
			if lineless(block) {
				if !hide {
					fmt.Fprintf(&b, "[%s]\n", numbers[next])
				}
				next++
			}
		case strings.HasPrefix(line, "@@ ") && next < len(diff.Hunks):
			if !hide {
				fmt.Fprintf(&b, "[%s]\n", numbers[next])
			}
			next++
		}
		if !hide {
			b.WriteString(line)
		}
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func describeExcluded(excluded []review.Exclusion) string {
	var order []string
	count := map[string]int{}
	reason := map[string]string{}
	for _, exclusion := range excluded {
		path := exclusion.Hunk.Path
		if count[path] == 0 {
			order = append(order, path)
			reason[path] = exclusion.Reason
		}
		count[path]++
	}
	lines := make([]string, len(order))
	for i, path := range order {
		hunks := "hunks"
		if count[path] == 1 {
			hunks = "hunk"
		}
		lines[i] = fmt.Sprintf("%s (%d %s): %s", path, count[path], hunks, reason[path])
	}
	return strings.Join(lines, "\n")
}

func describeMarked(marked []review.Exclusion, blocks []review.Hunk, numbers map[int]string) string {
	var order []string
	added, removed := map[string]int{}, map[string]int{}
	reason := map[string]string{}
	for _, exclusion := range marked {
		path := exclusion.Hunk.Path
		if _, seen := reason[path]; !seen {
			order = append(order, path)
			reason[path] = exclusion.Reason
		}
		added[path] += exclusion.Hunk.NewLines
		removed[path] += exclusion.Hunk.OldLines
	}
	lines := make([]string, len(order))
	for i, path := range order {
		var held []string
		for _, at := range slices.Sorted(maps.Keys(numbers)) {
			if blocks[at].Path == path {
				held = append(held, numbers[at])
			}
		}
		lines[i] = fmt.Sprintf("%s: %s (%d lines added, %d removed): %s", path, strings.Join(held, ", "), added[path], removed[path], reason[path])
	}
	return strings.Join(lines, "\n")
}
