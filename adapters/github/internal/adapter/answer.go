package adapter

import (
	"context"
	"slices"
	"strings"

	"github.com/one-harsh/panel/adapters/github/internal/github"
	"github.com/one-harsh/panel/adapters/internal/layout"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

type toAnswer struct {
	id, to, told string
	// The marker of the reply that also holds the answer: the one that reopens
	// the thread or tells where the code moved.
	within string
}

func answers(params surfacev1.PublishParams) []toAnswer {
	head := params.Change.Head
	var asked []toAnswer
	for _, finding := range params.Review.Findings {
		if finding.Answer == nil {
			continue
		}
		within := ""
		if reopens(finding) {
			within = reopenedMarker(head)
		} else if codeMoved(finding) {
			within = layout.MovedMarker(head)
		}
		asked = append(asked, toAnswer{finding.ID, finding.Answer.To, layout.AnsweredFinding(*finding.Answer, head, layout.GitHub), within})
	}
	for _, risk := range params.Review.Risks {
		if risk.ID == nil || risk.Answer == nil {
			continue
		}
		within := ""
		if reopensRisk(risk) {
			within = reopenedMarker(head)
		}
		asked = append(asked, toAnswer{*risk.ID, risk.Answer.To, layout.AnsweredRisk(*risk.Answer, head, layout.GitHub), within})
	}
	return asked
}

func answeredWith(answer *surfacev1.Answer) string {
	if answer == nil {
		return ""
	}
	return "\n" + layout.AnsweredMarker(answer.To)
}

// Threads are as read before any was reopened.
func (a *Adapter) answerThreads(ctx context.Context, params surfacev1.PublishParams, threads map[string]github.Thread) []error {
	var failed []error
	for _, asked := range answers(params) {
		thread, found := threads[asked.id]
		if !found || slices.Contains(layout.Answered(thread.Replies), asked.to) || asked.within != "" && !toldWith(thread, asked.within) {
			continue
		}
		if err := a.host.Reply(ctx, a.number, thread, asked.told+"\n\n"+layout.AnsweredMarker(asked.to)); err != nil {
			failed = append(failed, err)
		}
	}
	return failed
}

func toldWith(thread github.Thread, marker string) bool {
	return slices.ContainsFunc(thread.Replies, func(reply string) bool { return strings.Contains(reply, marker) })
}

func notAnswered(failed ...error) error {
	return notFinished("answering a reply: ", failed...)
}
