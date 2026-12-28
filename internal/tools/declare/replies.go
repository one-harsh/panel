package declare

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools"
)

type RiskAnswer struct {
	Result    review.RecheckResult
	Reason    string
	Citations []review.CodeRef
}

// The Scout's answers to the replies on risks it raised. It is finished once
// every risk has one.
type RiskAnswers struct {
	code   *Toolset
	hunks  []review.Hunk
	shown  map[review.RiskID]int
	logger *logging.Logger

	mu      sync.Mutex
	answers map[review.RiskID]RiskAnswer
}

// Shown is how many replies the Scout was shown on each risk it answers for.
func NewRiskAnswers(reader repository.Reader, trees tools.Trees, reads *tools.Reads, change review.Change, hunks []review.Hunk, shown map[review.RiskID]int, logger *logging.Logger) *RiskAnswers {
	return &RiskAnswers{code: New(reader, trees, reads, change, "", nil, logger), hunks: hunks, shown: shown, logger: logger, answers: map[review.RiskID]RiskAnswer{}}
}

func (a *RiskAnswers) Finished() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.answers) == len(a.shown)
}

func (a *RiskAnswers) Answered() map[review.RiskID]RiskAnswer {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.answers
}

func (a *RiskAnswers) AnswerRisk() tools.Tool {
	return tools.Tool{
		Kind: tools.KindDeclare,
		Definition: inference.Tool{
			Name: "answer_risk",
			Description: "Answer for one risk you were given: withdrawn when a reply is right and lines you have read show it, " +
				"citing those lines, and otherwise holds. A document is cited at the base revision.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{` +
				`"id":{"type":"string","description":"The risk's id, as the material gives it."},` +
				`"result":{"type":"string","enum":["holds","withdrawn"]},` +
				`"reason":{"type":"string","description":"What settles it, or what the replies leave unanswered, in a sentence or two."},` +
				`"citations":{"type":"array","description":"Needed with withdrawn: the lines that show it.","items":` + citationSchema + `}},` +
				`"required":["id","result","reason"],"additionalProperties":false}`),
		},
		Run: func(ctx context.Context, input json.RawMessage) (string, error) {
			var args struct {
				ID        review.RiskID        `json:"id"`
				Result    review.RecheckResult `json:"result"`
				Reason    string               `json:"reason"`
				Citations []review.CodeRef     `json:"citations"`
			}
			if err := tools.Decode(input, &args); err != nil {
				return "", fmt.Errorf("the input is not what answer_risk takes: %w", err)
			}
			a.mu.Lock()
			defer a.mu.Unlock()
			normalize(args.Citations)
			answer := RiskAnswer{Result: args.Result, Reason: strings.TrimSpace(args.Reason), Citations: args.Citations}
			if err := a.acceptable(ctx, args.ID, answer); err != nil {
				a.logger.WithContext(ctx).Info("answer to a reply on a risk refused", logging.Reason(err.Error()))
				return "", fmt.Errorf("not recorded: %w", err)
			}
			a.answers[args.ID] = answer
			a.logger.WithContext(ctx).Info("reply on a risk answered", logging.Result(answer.Result), logging.Reason(answer.Reason))
			return fmt.Sprintf("Recorded: %s, %s.", args.ID, answer.Result), nil
		},
	}
}

func (a *RiskAnswers) acceptable(ctx context.Context, id review.RiskID, answer RiskAnswer) error {
	shown, given := a.shown[id]
	switch {
	case !given:
		return fmt.Errorf("%q is not a risk you were given to answer for", id)
	case answer.Result != review.RecheckHolds && answer.Result != review.RecheckWithdrawn:
		return fmt.Errorf("result must be holds or withdrawn, not %q", answer.Result)
	case answer.Reason == "":
		return errors.New("say in reason what settles the risk, or what the replies leave unanswered")
	}
	if over := overLimits(prose{"reason", answer.Reason, findingWords}); len(over) > 0 {
		return fmt.Errorf("%s. Say it more briefly, then answer again", over[0])
	}
	if err := validCitations(answer.Citations); err != nil {
		return err
	}
	if answer.Result == review.RecheckWithdrawn {
		if shown == 0 {
			return errors.New("you were shown no reply that can withdraw it: answer that it holds")
		}
		if len(answer.Citations) == 0 {
			return errors.New("cite the lines that show the reply is right, or answer that it holds")
		}
		for _, cited := range answer.Citations {
			if !a.counts(cited) {
				return fmt.Errorf("%s does not count: a document settles a risk only as it stands at the base revision, and only when this change leaves it alone. Cite it there, with at base, or cite other lines; otherwise answer that it holds", describe([]review.CodeRef{cited}))
			}
		}
	}
	_, err := a.code.grounded(ctx, answer.Citations)
	return err
}

// A change cannot rewrite the rules it is reviewed under, so no document it
// wrote settles its risk.
func (a *RiskAnswers) counts(ref review.CodeRef) bool {
	if !slices.Contains(documents, strings.ToLower(filepath.Ext(ref.Path))) {
		return true
	}
	return ref.At == review.SideBase && !slices.ContainsFunc(a.hunks, func(h review.Hunk) bool { return h.Path == ref.Path || h.OldPath == ref.Path })
}
