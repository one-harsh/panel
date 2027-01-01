package declare

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	logger *logging.Logger

	mu     sync.Mutex
	answer *review.MessageAnswer
}

func NewAnswering(reader repository.Reader, trees tools.Trees, reads *tools.Reads, change review.Change, logger *logging.Logger) *Answering {
	return &Answering{code: New(reader, trees, reads, change, "", nil, logger), logger: logger}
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
				`"may_change_verdict":{"type":"boolean","description":"Whether Panel should review the change again: the question asks for it, or disputes an open finding or a risk and may be right."}},` +
				`"required":["text","citations","may_change_verdict"],"additionalProperties":false}`),
		},
		Run: func(ctx context.Context, input json.RawMessage) (string, error) {
			var args struct {
				Text             string           `json:"text"`
				Citations        []review.CodeRef `json:"citations"`
				MayChangeVerdict bool             `json:"may_change_verdict"`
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
			a.answer = &answer
			return "Recorded.", nil
		},
	}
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
