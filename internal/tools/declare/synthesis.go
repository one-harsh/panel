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
	closed   map[review.FindingID]bool
	logger   *logging.Logger

	mu       sync.Mutex
	reviewed Reviewed
}

// Earlier findings come first, so a merged one keeps its place in the review.
func NewSynthesis(earlier, findings, closed []review.Finding, logger *logging.Logger) *Synthesis {
	s := &Synthesis{findings: slices.Concat(earlier, findings), earlier: map[review.FindingID]bool{}, closed: map[review.FindingID]bool{}, logger: logger}
	for _, finding := range earlier {
		s.earlier[finding.ID] = true
	}
	for _, finding := range closed {
		s.closed[finding.ID] = true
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

type submittedAgain struct {
	Finding review.FindingID `json:"finding"`
	Closed  review.FindingID `json:"closed"`
}

type submittedReview struct {
	Merges      []submittedMerge `json:"merges"`
	RaisedAgain []submittedAgain `json:"raised_again"`
	Summary     string           `json:"summary"`
}

func (s *Synthesis) SubmitReview() tools.Tool {
	return tools.Tool{
		Kind: tools.KindDeclare,
		Definition: inference.Tool{
			Name: "submit_review",
			Description: "Submit the review. Call it once, last: it ends your work, and a review that cannot be accepted is " +
				"answered with every reason, for you to submit again. Merge findings only when they are the same issue, which a " +
				"single fix removes, wherever each points, naming the one that leads. Findings you do not merge stay as they are. " +
				"A new finding that is the same issue as a closed one is named with it in raised_again, never merged with it.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{` +
				`"merges":{"type":"array","items":{"type":"object","properties":{` +
				`"findings":{"type":"array","items":{"type":"string"},"description":"IDs of the findings that are one issue."},` +
				`"lead":{"type":"string","description":"The one among them that leads: one that points at lines or a file, when any does, and whose wording states the issue best."}},` +
				`"required":["findings","lead"],"additionalProperties":false}},` +
				`"raised_again":{"type":"array","items":{"type":"object","properties":{` +
				`"finding":{"type":"string","description":"The new finding, or the lead of a merge of new ones."},` +
				`"closed":{"type":"string","description":"The closed finding whose issue it is."}},` +
				`"required":["finding","closed"],"additionalProperties":false}},` +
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
			log := s.logger.WithContext(ctx)
			log.Info("review accepted")
			for _, again := range submitted.RaisedAgain {
				log.Info("finding linked to the closed one whose issue it raises again", logging.Finding(again.Finding), logging.RecursOf(again.Closed))
			}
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

	placed := func(id review.FindingID) bool { return byID[id].Anchor.Kind != review.AnchorChange }
	heldBy := map[review.FindingID]int{}
	leads := map[review.FindingID]int{}
	for i, merge := range submitted.Merges {
		where := fmt.Sprintf("merge %d", i+1)
		var members []review.FindingID
		for _, id := range merge.Findings {
			switch _, known := byID[id]; {
			case s.closed[id]:
				fail("%s names %s, which is closed: name it in raised_again instead", where, id)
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
		// A finding keeps one identity across the reviews of its change, so a
		// new finding merged with an earlier one joins it, never the reverse.
		if earlier := s.earlierAmong(members); len(earlier) > 1 {
			fail("%s joins the earlier findings %s; an earlier finding never merges with another", where, strings.Join(earlier, ", "))
		} else if len(earlier) == 1 && review.FindingID(earlier[0]) != merge.Lead {
			fail("%s's lead must be %s, the earlier finding it joins", where, earlier[0])
		} else if len(earlier) == 0 && slices.Contains(members, merge.Lead) && !placed(merge.Lead) && slices.ContainsFunc(members, placed) {
			// A finding about the whole change may get no thread of its own.
			fail("%s's lead %s is about the change as a whole: name one of its findings that points at lines or a file", where, merge.Lead)
		}
		if slices.Contains(members, merge.Lead) {
			leads[merge.Lead] = i + 1
		}
	}
	raisedAgain := map[review.FindingID]review.FindingID{}
	for i, again := range submitted.RaisedAgain {
		where := fmt.Sprintf("raised_again %d", i+1)
		switch _, known := byID[again.Finding]; {
		case !known:
			fail("%s names %q, which is not a finding of this review", where, again.Finding)
		case s.earlier[again.Finding]:
			fail("%s names %s, an earlier finding still open: only a new finding raises an issue again", where, again.Finding)
		case heldBy[again.Finding] != 0 && leads[again.Finding] == 0:
			fail("%s names %s, which merge %d holds: name that merge's lead", where, again.Finding, heldBy[again.Finding])
		case raisedAgain[again.Finding] != "":
			fail("%s names %s, which raised_again already names", where, again.Finding)
		case !s.closed[again.Closed]:
			fail("%s names %q as closed, which is not a closed finding", where, again.Closed)
		case slices.ContainsFunc(s.findings, func(f review.Finding) bool {
			held := f.ID == again.Finding || heldBy[f.ID] != 0 && heldBy[f.ID] == leads[again.Finding]
			return held && f.RemainsOf == again.Closed
		}):
			// What remains of a withdrawn finding is a different, smaller issue.
			fail("%s names %s, which holds what remains of %s, a different issue", where, again.Finding, again.Closed)
		default:
			raisedAgain[again.Finding] = again.Closed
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
		if closed, again := raisedAgain[finding.ID]; again {
			finding.RecursOf = closed
		}
		switch merge, lead := leads[finding.ID]; {
		case lead:
			findings = append(findings, Merged(finding, membersOf(merge)))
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

// The merge takes the lead's identity, place and wording, the highest
// severity among its members, and every piece of evidence any of them rested
// on; each member is kept whole as an origin, the lead among them. An earlier
// finding merged before brings its own members, each as it was raised.
func Merged(lead review.Finding, members []review.Finding) review.Finding {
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
			ID: finding.ID, Lens: finding.Lens, Severity: finding.Severity, Anchor: finding.Anchor, Substance: finding.Substance, RaisedAt: finding.RaisedAt, PlacedAt: finding.PlacedAt,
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
