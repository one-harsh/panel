package opening

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/rules"
	"github.com/one-harsh/panel/internal/tools"
)

const (
	// The allowance of one diff read, so orientation costs no more than one.
	maxOrientationBytes = 48 << 10
	// Every persona pays for the notes again on every turn, however many
	// tools' names a project keeps them under, so the cap is on all of them.
	// It and the README's cap measure only the text shown, never the headings
	// and pointers around it, so what counts as read is exactly what was
	// shown of the note.
	maxNotesBytes = 20 << 10
	// Every persona that examines pays for the linked issues on every turn too,
	// so they get what the notes get, all of them together. Titles count: they
	// are as much the issue's author's to lengthen as the body.
	maxIssuesBytes = 20 << 10
	// Of each list of files changed since the earlier review.
	maxSinceFiles = 100
	// The README is the Scout's alone.
	maxReadmeBytes = 16 << 10
)

// Panel numbers partitions itself, so nothing a Scout writes reaches the
// assignment, which stands outside every tag.
var partitionID = regexp.MustCompile(`^p[1-9][0-9]*$`)

var lenses = []review.Lens{review.LensCorrectness, review.LensSecurity, review.LensIntentAndScope, review.LensTests}

// Guidance and Notes come from the base revision, and Listing from the merge
// base, so a change cannot choose the context it is reviewed in.
type Review struct {
	OperatorGuidance string
	Guidance         []Note
	Notes            []Note
	Listing          []string
	Change           review.Change
	Plan             review.Plan
	// Whether the plan was made from a map: its change is then too large to
	// list by the hunk to every persona.
	Mapped bool
	// Left out where no complete review came before.
	Since *Since
}

type Since struct {
	InChange, FromTarget []string
	TargetUnknown        bool
}

type Note struct {
	Path string
	Text string
}

type Partition struct {
	Plan        review.Partition
	Diff        repository.Patch
	Orientation []Excerpt
	// Shown so that none is raised again, from every lens, never with the
	// reasoning that raised it.
	Earlier []review.Finding
}

type Excerpt struct {
	Ref    review.CodeRef
	Lines  []string
	Unread string
}

type Prepared struct {
	opening   []inference.Segment
	partition review.Partition
	shown     []review.CodeRef
}

func Prepare(r Review, p Partition) (Prepared, error) {
	if !partitionID.MatchString(string(p.Plan.ID)) {
		return Prepared{}, fmt.Errorf("opening: partition %q is not one Panel numbered", p.Plan.ID)
	}
	partition, shown, err := partitionMaterial(p)
	if err != nil {
		return Prepared{}, err
	}
	shared, notes := reviewMaterial(r)
	return Prepared{
		opening: []inference.Segment{
			{Text: shared, Shared: true},
			{Text: partition, Shared: true},
		},
		partition: p.Plan,
		shown:     append(notes, shown...),
	}, nil
}

func (p Prepared) Opening() []inference.Segment {
	return slices.Clone(p.opening)
}

// Material given in the opening counts as read, so a lens may cite it without
// reading it again.
func (p Prepared) Shown() []review.CodeRef {
	return slices.Clone(p.shown)
}

func (p Prepared) Assignment(lens review.Lens) (string, error) {
	if !slices.Contains(lenses, lens) || !slices.Contains(p.partition.Lenses, lens) {
		return "", fmt.Errorf("opening: lens %q is not assigned to partition %s", lens, p.partition.ID)
	}
	return `<assignment lens="` + string(lens) + `" partition="` + string(p.partition.ID) + `"/>`, nil
}

func reviewMaterial(r Review) (string, []review.CodeRef) {
	parts, shown, _ := contextMaterial(r.OperatorGuidance, r.Guidance, r.Notes, r.Listing, Note{}, r.Change)
	parts = append(parts, wrap(kindPlan, describePlan(r.Plan, r.Mapped)))
	if r.Since != nil {
		parts = append(parts, wrap(kindSince, describeSince(*r.Since)))
	}
	return strings.Join(parts, "\n\n"), shown
}

// Guidance is followed, never evaluated, so it stands apart from the material,
// ahead of it: every persona is given the same, so it leads what they share.
func contextMaterial(operatorGuidance string, guidance, notes []Note, listing []string, readme Note, change review.Change) ([]string, []review.CodeRef, int) {
	var parts []string
	var shown []review.CodeRef
	if strings.TrimSpace(operatorGuidance) != "" {
		parts = append(parts, element(guidanceTag, ` from="operator"`, operatorGuidance))
	}
	for _, file := range guidance {
		parts = append(parts, element(guidanceTag, ` from="repository"`, file.Path+", at the base revision, for "+covers(file.Path)+"\n\n"+file.Text))
		if lines := lineCount(file.Text); lines > 0 {
			shown = append(shown, review.CodeRef{Path: file.Path, StartLine: 1, EndLine: lines, At: review.SideBase})
		}
	}
	left := maxNotesBytes
	var unshown []string
	for _, note := range notes {
		if left == 0 {
			unshown = append(unshown, note.Path)
			continue
		}
		text, cut := cutNote(note.Text, left)
		if text == "" && cut {
			unshown = append(unshown, note.Path)
			left = 0
			continue
		}
		left -= len(text)
		parts = append(parts, wrap(kindNotes, note.Path+", at the base revision\n\n"+text))
		if lines := lineCount(text); lines > 0 {
			shown = append(shown, review.CodeRef{Path: note.Path, StartLine: 1, EndLine: lines, At: review.SideBase})
		}
		if cut {
			left = 0
			parts = append(parts, "Only the start of those notes is shown; read the rest with read_file at base.")
		}
	}
	if len(unshown) > 0 {
		parts = append(parts, wrap(kindNotesNotShown, strings.Join(unshown, "\n")), "Those notes are not shown; read them with read_file at base.")
	}
	if len(listing) > 0 {
		sorted := slices.Clone(listing)
		slices.Sort(sorted)
		parts = append(parts, wrap(kindListing, strings.Join(sorted, "\n")))
	}
	if readme.Path != "" {
		text, cut := cutNote(readme.Text, maxReadmeBytes)
		if text == "" && cut {
			parts = append(parts, wrap(kindReadme, readme.Path+", at the merge base"),
				fmt.Sprintf("The README is not shown, as no line of it ends within its first %d KiB; read it with read_file at merge_base.", maxReadmeBytes>>10))
		} else {
			parts = append(parts, wrap(kindReadme, readme.Path+", at the merge base\n\n"+text))
			if cut {
				parts = append(parts, fmt.Sprintf("Only the first %d KiB of the README are shown; read the rest with read_file at merge_base.", maxReadmeBytes>>10))
			}
		}
	}
	if strings.TrimSpace(change.Description) == "" {
		parts = append(parts, "The change has no description.")
	} else {
		parts = append(parts, wrap(kindDescription, change.Description))
	}
	issues, notWhole := issueMaterial(change.Issues)
	return append(parts, issues...), shown, notWhole
}

// No tool reads an issue, so what is left out is said to be out of reach
// rather than pointed to.
func issueMaterial(issues []review.Issue) ([]string, int) {
	var parts, unshown []string
	left, notWhole := maxIssuesBytes, 0
	for _, issue := range issues {
		text, cut := cutNote(issue.Title+"\n\n"+issue.Body, left)
		if cut {
			left = 0
			notWhole++
		}
		if text == "" {
			unshown = append(unshown, issue.Reference)
			continue
		}
		parts = append(parts, wrap(kindIssue, issue.Reference+": "+text))
		if cut {
			parts = append(parts, "Only the start of that issue is shown; the rest of it is not available in this review.")
			continue
		}
		left -= len(text)
	}
	if len(unshown) > 0 {
		parts = append(parts, wrap(kindIssuesNotShown, strings.Join(unshown, "\n")), "Those issues are linked to the change but not shown; their text is not available in this review.")
	}
	return parts, notWhole
}

// A repository's guidance file is for the files under its directory.
func covers(file string) string {
	if dir := path.Dir(file); dir != "." {
		return "files under " + dir + "/"
	}
	return "every file"
}

func lineCount(text string) int {
	if text == "" {
		return 0
	}
	return strings.Count(strings.TrimSuffix(text, "\n"), "\n") + 1
}

// Cut at a line's end, so a note is never shown with half a line: what is
// shown counts as read, and a finding could otherwise rest on the half no
// persona saw. A note whose first line does not fit is not shown at all.
func cutNote(text string, most int) (string, bool) {
	if len(text) <= most {
		return text, false
	}
	end := strings.LastIndexByte(text[:most], '\n')
	if end < 0 {
		return "", true
	}
	return text[:end], true
}

func describeSince(s Since) string {
	said := "An earlier review examined this change. Since then:\nFiles of the change that differ: " + listedPaths(s.InChange)
	if s.TargetUnknown {
		return said + "\nThe target moved too, and which files that changed is not known."
	}
	return said + "\nFiles the target changed, now under this change: " + listedPaths(s.FromTarget)
}

// What Panel reads is data: the author names the files, so each is quoted, and
// none can read as Panel's own words.
func listedPaths(paths []string) string {
	if len(paths) == 0 {
		return "none"
	}
	var quoted []string
	for _, path := range paths[:min(len(paths), maxSinceFiles)] {
		quoted = append(quoted, rules.Quote(path))
	}
	listed := strings.Join(quoted, ", ")
	if more := len(paths) - len(quoted); more > 0 {
		return fmt.Sprintf("%s and %d more", listed, more)
	}
	return listed
}

func describePlan(p review.Plan, mapped bool) string {
	var b strings.Builder
	if p.Product != "" {
		fmt.Fprintf(&b, "Product: %s\n", p.Product)
	}
	fmt.Fprintf(&b, "Intent: %s\nScope: %s", p.Intent, p.Scope)
	if p.ScopeReason != "" {
		fmt.Fprintf(&b, ", because %s", p.ScopeReason)
	}
	b.WriteString("\n\nPartitions:")
	for _, partition := range p.Partitions {
		fmt.Fprintf(&b, "\n%s, examined by %s", partition.ID, joinLenses(partition.Lenses))
		for i, hunk := range partition.Hunks {
			switch {
			case !mapped:
				fmt.Fprintf(&b, "\n  %s", describeHunk(hunk))
			case !slices.ContainsFunc(partition.Hunks[:i], func(h review.Hunk) bool { return h.Path == hunk.Path }):
				fmt.Fprintf(&b, "\n  %s", hunk.Path)
			}
		}
		for _, skip := range partition.Skips {
			fmt.Fprintf(&b, "\n  %s is not examined here: %s", skip.Lens, skip.Reason)
		}
	}
	if len(p.Excluded) > 0 {
		b.WriteString("\n\nExcluded:")
		if mapped {
			b.WriteString("\n  ")
			b.WriteString(strings.Join(excludedByDirectory(p.Excluded), "\n  "))
		} else {
			for _, excluded := range p.Excluded {
				fmt.Fprintf(&b, "\n  %s: %s", describeHunk(excluded.Hunk), excluded.Reason)
			}
		}
	}
	return b.String()
}

func joinLenses(of []review.Lens) string {
	names := make([]string, len(of))
	for i, lens := range of {
		names[i] = string(lens)
	}
	return strings.Join(names, ", ")
}

func describeHunk(h review.Hunk) string {
	return fmt.Sprintf("%s @@ -%d,%d +%d,%d @@", h.Path, h.OldStart, h.OldLines, h.NewStart, h.NewLines)
}

func partitionMaterial(p Partition) (string, []review.CodeRef, error) {
	var parts []string
	var shown []review.CodeRef
	if strings.TrimSpace(p.Diff.Text) == "" {
		parts = append(parts, "The partition's diff shows no lines.")
	} else {
		parts = append(parts, wrap(kindDiff, p.Diff.Text))
		shown = append(shown, linesShown(p.Diff, func(string) bool { return true })...)
	}

	orientation, read, err := excerptMaterial(kindOrientation, p.Orientation)
	if err != nil {
		return "", nil, err
	}
	parts, shown = append(parts, orientation...), append(shown, read...)

	assessment := "Connections: " + p.Plan.Assessment.Connections
	if len(p.Plan.Assessment.Questions) > 0 {
		assessment += "\n\nQuestions:\n- " + strings.Join(p.Plan.Assessment.Questions, "\n- ")
	}
	parts = append(parts, wrap(kindAssessment, assessment))
	// By id, so every lens of the partition is given the same bytes.
	earlier := slices.SortedFunc(slices.Values(p.Earlier), func(a, b review.Finding) int { return strings.Compare(string(a.ID), string(b.ID)) })
	for _, finding := range earlier {
		parts = append(parts, wrap(kindEarlierFinding, describeEarlier(finding)))
	}
	return strings.Join(parts, "\n\n"), shown, nil
}

func linesShown(diff repository.Patch, included func(path string) bool) []review.CodeRef {
	var shown []review.CodeRef
	for _, line := range diff.New {
		if included(line.Path) {
			shown = append(shown, line)
		}
	}
	for _, old := range diff.Old {
		if included(old.Path) {
			old.At = review.SideMergeBase
			shown = append(shown, old)
		}
	}
	return shown
}

func excerptMaterial(of kind, excerpts []Excerpt) (parts []string, shown []review.CodeRef, err error) {
	var notShown []string
	spent, full := 0, false
	for _, excerpt := range excerpts {
		where := describeRange(excerpt.Ref)
		if excerpt.Unread != "" {
			notShown = append(notShown, where+": "+excerpt.Unread)
			continue
		}
		if want := excerpt.Ref.EndLine - excerpt.Ref.StartLine + 1; len(excerpt.Lines) != want {
			return nil, nil, fmt.Errorf("opening: %s %s holds %d lines, not %d", of, where, len(excerpt.Lines), want)
		}
		body := where + "\n" + tools.Numbered(excerpt.Ref.StartLine, excerpt.Lines)
		// Past the first range that does not fit, none is shown, so which
		// ranges are shown follows the plan's order and nothing else.
		if full || spent+len(body) > maxOrientationBytes {
			full = true
			notShown = append(notShown, where+": past what the opening shows; read it with read_file")
			continue
		}
		spent += len(body)
		parts = append(parts, wrap(of, body))
		shown = append(shown, excerpt.Ref)
	}
	if len(notShown) > 0 {
		parts = append(parts, wrap(of+"_not_shown", strings.Join(notShown, "\n")))
	}
	return parts, shown, nil
}

func describeEarlier(f review.Finding) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s (%s, %s)\nAt: %s%s\nStatus: %s\nProblem: %s\nImpact: %s\nRemedy: %s",
		f.ID, f.Lens, f.Severity, describeAnchor(f.Anchor), alsoAt(f), describeStatus(f.Closure), f.Substance.Problem, f.Substance.Impact, f.Substance.Remedy)
	if f.Substance.Proposal != "" {
		fmt.Fprintf(&b, "\nProposal: %s", f.Substance.Proposal)
	}
	return b.String()
}

func alsoAt(f review.Finding) string {
	places := []string{describeAnchor(f.Anchor)}
	for _, origin := range f.MergedFrom {
		if place := describeAnchor(origin.Anchor); !slices.Contains(places, place) {
			places = append(places, place)
		}
	}
	if len(places) == 1 {
		return ""
	}
	return "\nAlso at: " + strings.Join(places[1:], "; ")
}

var closures = map[review.ClosureCause]string{
	review.ClosureFixed:            "fixed",
	review.ClosureWithdrawn:        "withdrawn",
	review.ClosureAccepted:         "accepted",
	review.ClosureResolvedByPerson: "resolved by a person",
}

func describeStatus(closure *review.Closure) string {
	if closure == nil {
		return "open"
	}
	said, known := closures[closure.Cause]
	if !known {
		said = string(closure.Cause)
	}
	status := "closed as " + said
	if closure.At != "" {
		status += " at " + string(closure.At)
	}
	return status
}

func describeRange(ref review.CodeRef) string {
	return fmt.Sprintf("%s, lines %d–%d, at %s", ref.Path, ref.StartLine, ref.EndLine, tools.Where(ref.At))
}
