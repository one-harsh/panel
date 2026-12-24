package declare

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools"
)

type Reviewed struct {
	Findings []review.Finding
	Summary  string
	Finished bool
}

type Synthesis struct {
	findings []review.Finding
	earlier  map[review.FindingID]bool
	logger   *logging.Logger

	mu       sync.Mutex
	reviewed Reviewed
}

// Earlier findings come first, so a merged one keeps its place in the review.
func NewSynthesis(earlier, findings []review.Finding, logger *logging.Logger) *Synthesis {
	s := &Synthesis{findings: slices.Concat(earlier, findings), earlier: map[review.FindingID]bool{}, logger: logger}
	for _, finding := range earlier {
		s.earlier[finding.ID] = true
	}
	return s
}

func (s *Synthesis) Reviewed() Reviewed {
	s.mu.Lock()
	defer s.mu.Unlock()
	reviewed := s.reviewed
	reviewed.Findings = slices.Clone(reviewed.Findings)
	return reviewed
}

func (s *Synthesis) Finished() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reviewed.Finished
}

type submittedMerge struct {
	Findings []review.FindingID `json:"findings"`
	Lead     review.FindingID   `json:"lead"`
}

type submittedReview struct {
	Merges  []submittedMerge `json:"merges"`
	Summary string           `json:"summary"`
}

func (s *Synthesis) SubmitReview() tools.Tool {
	return tools.Tool{
		Kind: tools.KindDeclare,
		Definition: inference.Tool{
			Name: "submit_review",
			Description: "Submit the review. Call it once, last: it ends your work, and a review that cannot be accepted is " +
				"answered with every reason, for you to submit again. Merge findings only when they are the same issue in the " +
				"same file, or all about the change as a whole, naming the one whose wording leads. Findings you do not merge " +
				"stay as they are.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{` +
				`"merges":{"type":"array","items":{"type":"object","properties":{` +
				`"findings":{"type":"array","items":{"type":"string"},"description":"IDs of the findings that are one issue."},` +
				`"lead":{"type":"string","description":"The one among them whose wording states the issue best."}},` +
				`"required":["findings","lead"],"additionalProperties":false}},` +
				`"summary":{"type":"string","description":"What matters most among the findings, and how they relate, in three or four sentences; a finding is referred to by what it is about, never by its identifier."}},` +
				`"required":["summary"],"additionalProperties":false}`),
		},
		Run: func(ctx context.Context, input json.RawMessage) (string, error) {
			var submitted submittedReview
			if err := tools.Decode(input, &submitted); err != nil {
				return "", fmt.Errorf("the input is not what submit_review takes: %w", err)
			}
			if s.Finished() {
				return "", errFinished
			}
			findings, problems := s.merge(submitted)
			if len(problems) > 0 {
				// A Synthesizer that cannot get a review accepted spends its
				// budget resubmitting, so each refusal is visible to an operator.
				log := s.logger.WithContext(ctx)
				log.Warn("review refused", logging.Problems(len(problems)))
				// Each problem is Panel's own wording, so what the Synthesizer
				// keeps getting wrong can be read from the log.
				for _, problem := range problems {
					log.Warn("review refused for", logging.Reason(problem))
				}
				return "", fmt.Errorf("the review is not accepted:\n- %s\nSubmit it again with these put right", strings.Join(problems, "\n- "))
			}

			s.mu.Lock()
			defer s.mu.Unlock()
			if s.reviewed.Finished {
				return "", errFinished
			}
			s.reviewed = Reviewed{Findings: findings, Summary: submitted.Summary, Finished: true}
			s.logger.WithContext(ctx).Info("review accepted")
			return "Accepted: " + describeMerges(findings) + ".", nil
		},
	}
}

// The Synthesizer only groups findings and picks a lead; Panel builds each
// merged finding, so none can be dropped or softened by what a model writes.
// Every reason a review cannot be accepted is answered at once.
func (s *Synthesis) merge(submitted submittedReview) ([]review.Finding, []string) {
	var problems []string
	fail := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }

	if strings.TrimSpace(submitted.Summary) == "" {
		fail("summary is empty")
	}
	problems = append(problems, overLimits(prose{"summary", submitted.Summary, summaryWords})...)
	byID := map[review.FindingID]review.Finding{}
	for _, finding := range s.findings {
		byID[finding.ID] = finding
	}

	heldBy := map[review.FindingID]int{}
	leads := map[review.FindingID]int{}
	for i, merge := range submitted.Merges {
		where := fmt.Sprintf("merge %d", i+1)
		var members []review.FindingID
		for _, id := range merge.Findings {
			switch _, known := byID[id]; {
			case !known:
				fail("%s names %q, which is not a finding", where, id)
			case heldBy[id] == i+1:
				fail("%s names %s twice", where, id)
			case heldBy[id] != 0:
				fail("%s names %s, which merge %d already holds", where, id, heldBy[id])
			default:
				heldBy[id] = i + 1
				members = append(members, id)
			}
		}
		if len(merge.Findings) < 2 {
			fail("%s holds fewer than two findings", where)
		}
		if !slices.Contains(merge.Findings, merge.Lead) {
			fail("%s's lead %q is not one of its findings", where, merge.Lead)
		}
		// A merged finding has one thread, at its lead's place, so a member in
		// another file would lose its place on the surface.
		if places := placesOf(members, byID); len(places) > 1 {
			fail("%s joins findings in different places (%s); only findings in one file, or all about the change as a whole, merge",
				where, strings.Join(places, ", "))
		}
		// A finding keeps one identity across the reviews of its change, so a
		// new finding merged with an earlier one joins it, never the reverse.
		if earlier := s.earlierAmong(members); len(earlier) > 1 {
			fail("%s joins the earlier findings %s; an earlier finding never merges with another", where, strings.Join(earlier, ", "))
		} else if len(earlier) == 1 && review.FindingID(earlier[0]) != merge.Lead {
			fail("%s's lead must be %s, the earlier finding it joins", where, earlier[0])
		}
		if slices.Contains(members, merge.Lead) {
			leads[merge.Lead] = i + 1
		}
	}
	if len(problems) > 0 {
		return nil, problems
	}

	membersOf := func(merge int) []review.Finding {
		var members []review.Finding
		for _, finding := range s.findings {
			if heldBy[finding.ID] == merge {
				members = append(members, finding)
			}
		}
		return members
	}
	var findings []review.Finding
	for _, finding := range s.findings {
		switch merge, lead := leads[finding.ID]; {
		case lead:
			findings = append(findings, merged(finding, membersOf(merge)))
		case heldBy[finding.ID] == 0:
			findings = append(findings, finding)
		}
	}
	return findings, nil
}

func (s *Synthesis) earlierAmong(members []review.FindingID) []string {
	var earlier []string
	for _, id := range members {
		if s.earlier[id] {
			earlier = append(earlier, string(id))
		}
	}
	return earlier
}

// A change-wide anchor has no file, so it is a place of its own.
func placesOf(members []review.FindingID, byID map[review.FindingID]review.Finding) []string {
	var places []string
	for _, id := range members {
		place := "the change as a whole"
		if anchor := byID[id].Anchor; anchor.Kind != review.AnchorChange {
			place = anchor.Path
		}
		if !slices.Contains(places, place) {
			places = append(places, place)
		}
	}
	return places
}

// The merge takes the lead's identity, place and wording, the highest
// severity among its members, and every piece of evidence any of them rested
// on; each member is kept whole as an origin, the lead among them. An earlier
// finding merged before brings its own members, each as it was raised.
func merged(lead review.Finding, members []review.Finding) review.Finding {
	result := lead
	result.Citations, result.Quotes, result.MergedFrom = nil, nil, nil
	for _, finding := range members {
		if finding.Severity == review.SeverityBlocking {
			result.Severity = review.SeverityBlocking
		}
		for _, citation := range finding.Citations {
			if !slices.Contains(result.Citations, citation) {
				result.Citations = append(result.Citations, citation)
			}
		}
		for _, quote := range finding.Quotes {
			if !slices.Contains(result.Quotes, quote) {
				result.Quotes = append(result.Quotes, quote)
			}
		}
		if len(finding.MergedFrom) > 0 {
			result.MergedFrom = append(result.MergedFrom, finding.MergedFrom...)
			continue
		}
		result.MergedFrom = append(result.MergedFrom, review.Origin{
			ID: finding.ID, Lens: finding.Lens, Severity: finding.Severity, Anchor: finding.Anchor, Substance: finding.Substance, RaisedAt: finding.RaisedAt,
		})
	}
	return result
}

func describeMerges(findings []review.Finding) string {
	var parts []string
	for _, finding := range findings {
		if len(finding.MergedFrom) == 0 {
			continue
		}
		var others []string
		for _, origin := range finding.MergedFrom {
			if origin.ID != finding.ID {
				others = append(others, string(origin.ID))
			}
		}
		parts = append(parts, fmt.Sprintf("%s also holds %s", finding.ID, strings.Join(others, ", ")))
	}
	if len(parts) == 0 {
		return "no findings merged"
	}
	return strings.Join(parts, "; ")
}
