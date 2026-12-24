package declare

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools"
)

var errRaisesNothing = errors.New("not recorded: a re-check raises no findings; answer for the earlier ones with recheck_finding")

type Earlier struct {
	Finding   review.Finding
	Untouched []Untouched
}

// The finding was confirmed at Since, and none of its files changed after that.
// Changed lists the files that did.
type Untouched struct {
	Since   review.Revision
	Changed map[string]bool
}

func NewRecheck(reader repository.Reader, trees tools.Trees, reads *tools.Reads, change review.Change, earlier []Earlier, logger *logging.Logger) *Toolset {
	s := New(reader, trees, reads, change, nil, logger)
	s.earlier, s.answers = earlier, map[review.FindingID]review.Recheck{}
	return s
}

// Tool definitions are sent ahead of the opening every Specialist of a review
// shares, so a lens examining a partition beside a re-check is offered this
// too, with no finding it can answer for.
func (s *Toolset) RecheckFinding(lens review.Lens) tools.Tool {
	return tools.Tool{
		Kind: tools.KindDeclare,
		Definition: inference.Tool{
			Name: "recheck_finding",
			Description: "In a re-check, answer for one earlier finding you were given: holds when its issue is still there, or " +
				"fixed when the change as it now stands removes it, with what makes it so and at least one citation, at the " +
				"change's head, of lines you have read that show it. Answering again for a finding replaces your answer.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{` +
				`"id":{"type":"string","description":"The earlier finding's id, as the material gives it."},` +
				`"result":{"type":"string","enum":["holds","fixed"]},` +
				`"reason":{"type":"string","description":"What makes it so, in a sentence or two; needed when fixed."},` +
				`"citations":{"type":"array","items":` + citationSchema + `}},` +
				`"required":["id","result"],"additionalProperties":false}`),
		},
		Run: func(ctx context.Context, input json.RawMessage) (string, error) {
			var args struct {
				ID        review.FindingID     `json:"id"`
				Result    review.RecheckResult `json:"result"`
				Reason    string               `json:"reason"`
				Citations []review.CodeRef     `json:"citations"`
			}
			if err := tools.Decode(input, &args); err != nil {
				return "", fmt.Errorf("the input is not what recheck_finding takes: %w", err)
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.finished {
				return "", errFinished
			}
			normalize(args.Citations)
			answer := review.Recheck{Lens: lens, Result: args.Result, Reason: strings.TrimSpace(args.Reason), Citations: args.Citations, At: s.change.Standing.Head}
			if err := s.acceptable(ctx, args.ID, answer); err != nil {
				s.logger.WithContext(ctx).Info("re-check answer refused", logging.Reason(err.Error()))
				return "", fmt.Errorf("not recorded: %w", err)
			}
			s.answers[args.ID] = answer
			s.logger.WithContext(ctx).Info("earlier finding re-checked", logging.Finding(args.ID), logging.Result(answer.Result))
			return fmt.Sprintf("Recorded: %s, %s.", args.ID, answer.Result), nil
		},
	}
}

func (s *Toolset) acceptable(ctx context.Context, id review.FindingID, answer review.Recheck) error {
	given := slices.IndexFunc(s.earlier, func(e Earlier) bool { return e.Finding.ID == id })
	if given < 0 {
		return fmt.Errorf("%q is not an earlier finding you were given to re-check", id)
	}
	// TODO: a lens that finds, over unchanged code, that a finding was never
	// right says why with holds, citing the code that contradicts it. The
	// finding stays open and a reply on its thread shows the doubt to a person,
	// once replies are posted there; no later re-check is shown it.
	if answer.Result != review.RecheckHolds && answer.Result != review.RecheckFixed {
		return fmt.Errorf("result must be holds or fixed, not %q", answer.Result)
	}
	if err := validCitations(answer.Citations); err != nil {
		return err
	}
	if over := overLimits(prose{"reason", answer.Reason, findingWords}); len(over) > 0 {
		return fmt.Errorf("%s. Say it more briefly, then answer again", over[0])
	}
	if answer.Result == review.RecheckFixed {
		switch {
		case answer.Reason == "":
			return errors.New("say in reason what fixes it")
		case !slices.ContainsFunc(answer.Citations, func(c review.CodeRef) bool { return c.At == "" }):
			return errors.New("an issue is fixed only as the code now stands: cite lines at the change's head that show it")
		}
		for _, head := range s.earlier[given].Untouched {
			if !slices.ContainsFunc(answer.Citations, func(c review.CodeRef) bool { return head.Changed[c.Path] }) {
				return fmt.Errorf("nothing %s rests on, and nothing you cite, has changed since %s, where it was found. If something else that has changed fixes it, cite that; otherwise answer that it holds", id, head.Since)
			}
		}
	}
	unread, slips := s.existing(ctx, s.unread(answer.Citations))
	if len(slips) > 0 {
		return fmt.Errorf("%s. Correct the citation, then answer again", strings.Join(slips, "; "))
	}
	if len(unread) > 0 {
		return fmt.Errorf("you have not read %s. Read them, then answer again", describe(unread))
	}
	return nil
}

func (s *Toolset) unanswered() []review.Finding {
	var left []review.Finding
	for _, earlier := range s.earlier {
		if _, answered := s.answers[earlier.Finding.ID]; !answered {
			left = append(left, earlier.Finding)
		}
	}
	return left
}

func named(findings []review.Finding) string {
	names := make([]string, len(findings))
	for i, finding := range findings {
		names[i] = fmt.Sprintf("%s (%s)", finding.ID, finding.Severity)
	}
	return strings.Join(names, ", ")
}
