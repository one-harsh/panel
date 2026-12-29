package adapter

import (
	"context"
	"slices"

	"github.com/one-harsh/panel/adapters/github/internal/github"
	"github.com/one-harsh/panel/adapters/internal/layout"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func answered(risk surfacev1.Risk) bool { return risk.ID != nil && risk.Answer != nil }

// Threads are as read before any was reopened. The reply that reopens one also
// holds its answer.
func (a *Adapter) answerThreads(ctx context.Context, params surfacev1.PublishParams, threads map[string]github.Thread) []error {
	head := params.Change.Head
	var failed []error
	for _, risk := range params.Review.Risks {
		if !answered(risk) {
			continue
		}
		thread, found := threads[*risk.ID]
		if !found || slices.Contains(layout.Answered(thread.Replies), risk.Answer.To) || reopensRisk(risk) && !toldReopened(thread, head) {
			continue
		}
		body := layout.AnsweredRisk(*risk.Answer, head, layout.GitHub) + "\n\n" + layout.AnsweredMarker(risk.Answer.To)
		if err := a.host.Reply(ctx, a.number, thread, body); err != nil {
			failed = append(failed, err)
		}
	}
	return failed
}

func notAnswered(failed ...error) error {
	return notFinished("answering a reply: ", failed...)
}
