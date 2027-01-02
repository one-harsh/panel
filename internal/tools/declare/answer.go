package declare

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools"
)

// The Scout's answer to one question.
type Answering struct {
	code   *Toolset
	lenses []review.Lens
	logger *logging.Logger

	mu     sync.Mutex
	answer *review.MessageAnswer
}

func NewAnswering(reader repository.Reader, trees tools.Trees, reads *tools.Reads, change review.Change, answerID string, lenses []review.Lens, logger *logging.Logger) *Answering {
	return &Answering{code: New(reader, trees, reads, change, answerID, nil, logger), lenses: lenses, logger: logger}
}

func (a *Answering) Finished() bool {
	_, given := a.Answer()
	return given
}

func (a *Answering) Answer() (review.MessageAnswer, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.answer == nil {
		return review.MessageAnswer{}, false
	}
	return *a.answer, true
}

func (a *Answering) SubmitAnswer() tools.Tool {
	return tools.Tool{
		Kind: tools.KindDeclare,
		Definition: inference.Tool{
			Name:        "submit_answer",
			Description: "Give your answer to the question, once. Lines you cite must be ones you were shown or have read.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{` +
				`"text":{"type":"string","description":"The answer, as the people on the change will read it: paragraphs, and code between backticks."},` +
				`"citations":{"type":"array","description":"The lines the answer rests on; empty when it rests on none.","items":` + citationSchema + `},` +
				`"may_change_verdict":{"type":"boolean","description":"Whether Panel should review the change again: the question asks for it, or disputes an open finding, or an open risk the Scout raised, and may be right."},` +
				`"problems":{"type":"array","description":"Problems your answer describes that no review, and no earlier answer, has reported. The next review checks each one. Left out when there is none.","items":{"type":"object","properties":{` +
				`"lens":{"type":"string","enum":` + lensNames(a.lenses) + `,"description":"The lens that is to check it."},` +
				`"severity":{"type":"string","enum":["blocking","advisory"]},` +
				`"problem":{"type":"string","description":"What is wrong and where, in one sentence."},` +
				`"impact":{"type":"string","description":"Why it matters, in a sentence or two."},` +
				`"remedy":{"type":"string","description":"How to fix it, in a sentence or two."},` +
				`"citations":{"type":"array","description":"The lines it rests on, which you have read.","items":` + citationSchema + `}},` +
				`"required":["lens","severity","problem","impact","remedy","citations"],"additionalProperties":false}}},` +
				`"required":["text","citations","may_change_verdict"],"additionalProperties":false}`),
		},
		Run: func(ctx context.Context, input json.RawMessage) (string, error) {
			var args struct {
				Text             string           `json:"text"`
				Citations        []review.CodeRef `json:"citations"`
				MayChangeVerdict bool             `json:"may_change_verdict"`
				Problems         []reported       `json:"problems"`
			}
			if err := tools.Decode(input, &args); err != nil {
				return "", fmt.Errorf("the input is not what submit_answer takes: %w", err)
			}
			a.mu.Lock()
			defer a.mu.Unlock()
			normalize(args.Citations)
			answer := review.MessageAnswer{Text: strings.TrimSpace(args.Text), Citations: args.Citations, MayChangeVerdict: args.MayChangeVerdict}
			if err := a.acceptable(ctx, answer); err != nil {
				a.logger.WithContext(ctx).Info("answer to a question refused", logging.Reason(err.Error()))
				return "", fmt.Errorf("not recorded: %w", err)
			}
			for i, problem := range args.Problems {
				finding, err := a.finding(ctx, i+1, problem)
				if err != nil {
					a.logger.WithContext(ctx).Info("answer to a question refused: a problem it reports cannot stand", logging.Reason(err.Error()))
					return "", fmt.Errorf("not recorded, for problem %d: %w", i+1, err)
				}
				answer.Reported = append(answer.Reported, finding)
			}
			a.answer = &answer
			return "Recorded.", nil
		},
	}
}

type reported struct {
	Lens      review.Lens      `json:"lens"`
	Severity  review.Severity  `json:"severity"`
	Problem   string           `json:"problem"`
	Impact    string           `json:"impact"`
	Remedy    string           `json:"remedy"`
	Citations []review.CodeRef `json:"citations"`
}

func (a *Answering) finding(ctx context.Context, number int, problem reported) (review.Finding, error) {
	if !slices.Contains(a.lenses, problem.Lens) {
		return review.Finding{}, fmt.Errorf("no lens of this review is named %q", problem.Lens)
	}
	if len(problem.Citations) == 0 {
		return review.Finding{}, errors.New("cite the lines it rests on")
	}
	normalize(problem.Citations)
	if err := validCitations(problem.Citations); err != nil {
		return review.Finding{}, err
	}
	finding := review.Finding{
		ID: review.FindingID(a.code.mint(fmt.Sprintf("answer-%s-%d", problem.Lens, number))), Lens: problem.Lens, Severity: problem.Severity,
		Anchor: review.AnchorOn(problem.Citations), Substance: review.Substance{Problem: problem.Problem, Impact: problem.Impact, Remedy: problem.Remedy},
		Citations: problem.Citations, RaisedAt: a.code.change.Standing.Head,
	}
	if err := validFinding(finding.Severity, finding.Anchor, problem.Problem, problem.Impact, problem.Remedy, problem.Citations, nil); err != nil {
		return review.Finding{}, err
	}
	if over := overLimits(prose{"problem", problem.Problem, findingWords}, prose{"impact", problem.Impact, findingWords}, prose{"remedy", problem.Remedy, findingWords}); len(over) > 0 {
		return review.Finding{}, fmt.Errorf("%s. Say it more briefly, then answer again", strings.Join(over, "; "))
	}
	_, err := a.code.grounded(ctx, finding.Citations)
	return finding, err
}

func lensNames(lenses []review.Lens) string {
	names := make([]string, len(lenses))
	for i, lens := range lenses {
		names[i] = strconv.Quote(string(lens))
	}
	return "[" + strings.Join(names, ",") + "]"
}

func (a *Answering) acceptable(ctx context.Context, answer review.MessageAnswer) error {
	if answer.Text == "" {
		return errors.New("text is empty: answer the question there")
	}
	if over := overLimits(prose{"text", answer.Text, answerWords}); len(over) > 0 {
		return fmt.Errorf("%s. Say it more briefly, then answer again", over[0])
	}
	if err := validCitations(answer.Citations); err != nil {
		return err
	}
	_, err := a.code.grounded(ctx, answer.Citations)
	return err
}
