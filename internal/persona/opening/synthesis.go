package opening

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/review"
)

var errNothingToSynthesize = errors.New("opening: there are no findings to synthesize")

type Synthesis struct {
	Change   review.Change
	Plan     review.Plan
	Mapped   bool
	Findings []review.Finding
	// The earlier findings the Convener carries open, so a new finding of
	// the same issue joins one rather than standing beside it.
	Earlier []review.Finding
	Closed  []review.Finding
}

type Synthesized struct {
	opening []inference.Segment
}

// The plan is given without the Scout's assessment and orientation, which are
// its reasoning, and without its risk flags, which feed the verdict: either
// would draw the summary past what the findings say. Issues are left out too,
// since a finding resting on one quotes it.
func PrepareSynthesis(s Synthesis) (Synthesized, error) {
	if len(s.Findings) == 0 && len(s.Earlier) == 0 {
		return Synthesized{}, errNothingToSynthesize
	}
	var parts []string
	if strings.TrimSpace(s.Change.Description) == "" {
		parts = append(parts, "The change has no description.")
	} else {
		parts = append(parts, wrap(kindDescription, s.Change.Description))
	}
	parts = append(parts, wrap(kindPlan, describePlan(s.Plan, s.Mapped)))
	// Only a new finding can raise a closed one's issue again.
	if len(s.Findings) > 0 {
		for _, finding := range s.Closed {
			parts = append(parts, wrap(kindClosedFinding, describeClosed(finding)))
		}
	}
	for _, finding := range s.Earlier {
		parts = append(parts, wrap(kindEarlierFinding, describeFinding(finding)))
	}
	for _, finding := range s.Findings {
		parts = append(parts, wrap(kindFinding, describeFinding(finding)))
	}
	return Synthesized{opening: []inference.Segment{{Text: strings.Join(parts, "\n\n")}}}, nil
}

func (s Synthesized) Opening() []inference.Segment {
	return slices.Clone(s.opening)
}

func (s Synthesized) Assignment() string {
	return `<assignment role="synthesizer"/>`
}

func (s Synthesized) SummaryAgain(joined []review.FindingID) string {
	ids := make([]string, len(joined))
	for i, id := range joined {
		ids[i] = string(id)
	}
	return `<assignment role="synthesizer">` + "\nYou have already submitted this review, and Panel keeps your merges. These new findings raise again " +
		"issues that stay closed, so they are no longer part of it: " + strings.Join(ids, ", ") + ".\n\n" +
		"Submit the review again for its summary alone, leaving out merges and raised_again. Summarize the findings that are still part of it, " +
		"and neither describe nor mention the ones named here. If none is left, say in one sentence that no finding is open.\n</assignment>"
}

func describeFinding(f review.Finding) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s (%s, %s)\nAt: %s\nProblem: %s\nImpact: %s\nRemedy: %s",
		f.ID, f.Lens, f.Severity, describeAnchor(f.Anchor), f.Substance.Problem, f.Substance.Impact, f.Substance.Remedy)
	if f.Substance.Proposal != "" {
		fmt.Fprintf(&b, "\nProposal: %s", f.Substance.Proposal)
	}
	for _, citation := range f.Citations {
		fmt.Fprintf(&b, "\nCites: %s", describeRange(citation))
	}
	for _, quote := range f.Quotes {
		from := string(quote.Source)
		if quote.Reference != "" {
			from += " " + quote.Reference
		}
		fmt.Fprintf(&b, "\nQuotes the %s: %q", from, quote.Text)
	}
	return b.String()
}

func describeClosed(f review.Finding) string {
	return fmt.Sprintf("%s (%s, %s)\nAt: %s%s\nClosed as: %s\nProblem: %s",
		f.ID, f.Lens, f.Severity, describeAnchor(f.Anchor), alsoAt(f), closures[f.Closure.Cause], f.Substance.Problem)
}

func describeAnchor(a review.Anchor) string {
	switch a.Kind {
	case review.AnchorLines:
		return fmt.Sprintf("%s, lines %d–%d", a.Path, a.StartLine, a.EndLine)
	case review.AnchorFile:
		return a.Path
	default:
		return "the change as a whole"
	}
}
