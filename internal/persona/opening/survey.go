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
	"github.com/one-harsh/panel/internal/tools"
)

// The most a Scout reads whole; it plans a larger change from a map.
const maxSurveyBytes = 256 << 10

// Up to this size, every lens examines the whole change at once. The first
// lens to run pays for the diff out of its own budget, so the limit leaves it
// room to read the code around the diff.
const maxWholeBytes = 128 << 10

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
	CarriedRisks     []review.RiskFlag
	RisksToJudge     []review.RiskFlag
	// Risks settled on their threads, and those of them whose code may have
	// changed since.
	SettledRisks, SettledToJudge []review.RiskFlag
}

type Surveyed struct {
	opening        []inference.Segment
	assignment     string
	hunks          map[string][]review.Hunk
	unchanged      []string
	mapped         tools.Blocks
	whole          bool
	diffBytes      int
	unplanned      string
	issuesNotWhole int
	shown          []review.CodeRef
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
	numbered := cutBlocks(s.Diff, numbers)
	shown := slices.DeleteFunc(slices.Clone(numbered), func(b tools.Block) bool { return marked[b.Path] })
	diff := strings.TrimSuffix(shown.Show(), "\n")

	// Files marked as generated count too, since the Scout may review them.
	whole := len(numbered.Show()) <= maxWholeBytes
	var mapped tools.Blocks
	var changed []string
	switch {
	case len(diff) > maxSurveyBytes:
		mapped = numbered
		changed = append(changed, wrap(kindMap, describeMap(shown, hunks, len(diff))))
	case strings.TrimSpace(diff) == "":
		changed = append(changed, "The diff shows no lines outside the files listed below.")
	default:
		changed = append(changed, wrap(kindDiff, diff))
	}
	if len(s.Excluded) > 0 {
		changed = append(changed, wrap(kindExcluded, describeExcluded(s.Excluded, len(mapped) > 0)))
	}
	if len(s.MarkedByChange) > 0 {
		changed = append(changed, wrap(kindMarked, describeMarked(s.MarkedByChange, s.Diff.Hunks, numbers, mapped)))
	}
	material := strings.Join(changed, "\n\n")
	if len(mapped) > 0 && len(material) > maxMapBytes {
		// Rounded up, so a size over the most never reads as equal to it.
		return Surveyed{hunks: hunks, mapped: mapped, unplanned: fmt.Sprintf(
			"the change is too large to plan: its map and the list of files left out of it come to %d KiB, and the most Panel takes is %d KiB",
			(len(material)+1023)>>10, maxMapBytes>>10)}, nil
	}

	parts, read, issuesNotWhole := contextMaterial(s.OperatorGuidance, s.Guidance, s.Notes, s.Listing, s.Readme, s.Change)
	if len(mapped) == 0 {
		read = append(read, linesShown(s.Diff, func(path string) bool { return !excluded[path] && !marked[path] })...)
	}
	return Surveyed{
		opening:        []inference.Segment{{Text: strings.Join(append(parts, material), "\n\n")}},
		assignment:     scoutAssignment(s, unchanged, mapped, whole),
		hunks:          hunks,
		unchanged:      unchanged,
		mapped:         mapped,
		whole:          whole,
		diffBytes:      len(diff),
		issuesNotWhole: issuesNotWhole,
		shown:          read,
	}, nil
}

func (s Surveyed) Opening() []inference.Segment {
	return slices.Clone(s.opening)
}

func (s Surveyed) Shown() []review.CodeRef {
	return slices.Clone(s.shown)
}

func (s Surveyed) Assignment() string {
	return s.assignment
}

func (s Surveyed) Unchanged() []string {
	return slices.Clone(s.unchanged)
}

// Mapped is every numbered block of a change planned from a map, and nothing
// for one its Scout is shown whole.
func (s Surveyed) Mapped() tools.Blocks {
	return slices.Clone(s.mapped)
}

// Whole says the change is examined as one partition.
func (s Surveyed) Whole() bool {
	return s.whole
}

func (s Surveyed) DiffBytes() int {
	return s.diffBytes
}

// Unplanned is why the change cannot be planned at all, and empty when it can.
func (s Surveyed) Unplanned() string {
	return s.unplanned
}

func (s Surveyed) IssuesNotWhole() int {
	return s.issuesNotWhole
}

const OnePartitionLine = "This change is examined as one partition. Submit one, without its blocks: Panel places them."

const UnchangedLine = "Unchanged since the last complete review, which examined them: "

// The rules stand in the assignment rather than among what the Scout
// evaluates, since it must follow them; a review under the default rules that
// flag nothing is given exactly the assignment it always was. Which blocks
// are unchanged, and how to plan from a map, are Panel's own word, never the
// material's, so they stand there too. An earlier risk's words and paths come
// from the material, so they are quoted.
func scoutAssignment(s Survey, unchanged []string, mapped tools.Blocks, whole bool) string {
	applied, flagged := s.Rules, s.Flagged
	if applied.Default() && len(flagged) == 0 && len(unchanged) == 0 && len(mapped) == 0 && !whole && len(s.CarriedRisks)+len(s.RisksToJudge)+len(s.SettledRisks)+len(s.SettledToJudge) == 0 {
		return `<assignment role="scout"/>`
	}
	var sections []string
	if len(mapped) > 0 {
		sections = append(sections, mapLines(mapped))
	}
	if whole {
		sections = append(sections, OnePartitionLine)
	}
	if !applied.Default() {
		sections = append(sections, ruleLines(applied))
	}
	if len(flagged) > 0 {
		sections = append(sections, "The rules already flag this change for a person; raise none of these again:\n- "+strings.Join(flagged, "\n- "))
	}
	if len(s.CarriedRisks) > 0 {
		sections = append(sections, "These risks from the last review still stand; raise none of them again:\n"+riskLines(s.CarriedRisks))
	}
	if len(s.RisksToJudge) > 0 {
		sections = append(sections, "The code of these risks from the last review may have changed since; report each again only if the change still does it, with its id in earlier:\n"+riskLines(s.RisksToJudge))
	}
	if len(s.SettledRisks) > 0 {
		sections = append(sections, "These risks from earlier reviews were settled; raise none of them again:\n"+riskLines(s.SettledRisks))
	}
	if len(s.SettledToJudge) > 0 {
		sections = append(sections, "Of each of these risks, a person settled only what it says, on lines that may do more now. Leave out what it says, and report whatever those lines do beyond it, with its id in earlier:\n"+riskLines(s.SettledToJudge))
	}
	if len(unchanged) > 0 {
		leaveOut, widened := "Leave these out of the partitions and plan the rest", "give widen and place every block"
		if whole {
			leaveOut, widened = "Panel leaves these out of the partition: plan the rest", "give widen, and Panel places every block"
		}
		sections = append(sections, UnchangedLine+mapped.Spans(unchanged)+".\n"+
			leaveOut+", and raise new risks only from the rest. "+
			"Only if the rest changes what the change sets out to do, or how its parts connect, "+widened+"; risks may then come from any block.")
	}
	return `<assignment role="scout">` + "\n" + strings.Join(sections, "\n\n") + "\n</assignment>"
}

func riskLines(risks []review.RiskFlag) string {
	lines := make([]string, len(risks))
	for i, risk := range risks {
		at := make([]string, len(risk.Citations))
		for j, ref := range risk.Citations {
			ref.Path = rules.Quote(ref.Path)
			at[j] = describeRange(ref)
		}
		id := ""
		if risk.ID != "" {
			id = rules.Quote(string(risk.ID)) + ": "
		}
		lines[i] = "- " + id + rules.Quote(risk.Reason) + " (" + strings.Join(at, "; ") + ")"
	}
	return strings.Join(lines, "\n")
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

func cutBlocks(diff repository.Patch, numbers map[int]string) tools.Blocks {
	var (
		blocks       tools.Blocks
		header, text strings.Builder
	)
	next, current := 0, -1
	finish := func() {
		if number, numbered := numbers[current]; numbered {
			blocks = append(blocks, tools.Block{Number: number, Path: diff.Hunks[current].Path, Header: header.String(), Text: text.String()})
		}
		current = -1
		text.Reset()
	}
	for line := range strings.Lines(diff.Text) {
		opensFile := strings.HasPrefix(line, "diff --git ")
		if next < len(diff.Hunks) && (opensFile || strings.HasPrefix(line, "@@ ")) {
			finish()
			if opensFile {
				header.Reset()
			}
			if !opensFile || lineless(diff.Hunks[next]) {
				current = next
				next++
			}
		}
		if current < 0 {
			header.WriteString(line)
		} else {
			text.WriteString(line)
		}
	}
	finish()
	return blocks
}

func describeExcluded(excluded []review.Exclusion, mapped bool) string {
	if mapped {
		return strings.Join(excludedByDirectory(excluded), "\n")
	}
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

func describeMarked(marked []review.Exclusion, blocks []review.Hunk, numbers map[int]string, mapped tools.Blocks) string {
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
		lines[i] = fmt.Sprintf("%s: %s (%d lines added, %d removed): %s", path, mapped.Spans(held), added[path], removed[path], reason[path])
	}
	return strings.Join(lines, "\n")
}
