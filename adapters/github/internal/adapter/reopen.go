package adapter

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/one-harsh/panel/adapters/github/internal/github"
	"github.com/one-harsh/panel/adapters/internal/layout"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func reopens(finding surfacev1.Finding) bool { return finding.Reopen != nil && *finding.Reopen }

func reopensRisk(risk surfacev1.Risk) bool {
	return risk.ID != nil && risk.Reopen != nil && *risk.Reopen
}

// Naming the head lets a retry of this review skip a thread it told, while a
// later review that finds the thread resolved again tells it again.
func reopenedMarker(head surfacev1.Revision) string {
	return "<!-- panel:reopened:" + string(head) + " -->"
}

type toReopen struct {
	id     string
	told   func(reopened bool) string
	marker string
}

// A thread that is already told at the head is not reopened there again.
func toldReopened(thread github.Thread, head surfacev1.Revision) bool {
	return slices.ContainsFunc(thread.Replies, func(reply string) bool { return strings.Contains(reply, reopenedMarker(head)) })
}

func (a *Adapter) reopenings(params surfacev1.PublishParams) []toReopen {
	head := params.Change.Head
	var asked []toReopen
	for _, finding := range params.Review.Findings {
		switch {
		case !reopens(finding):
		// A moved finding is told in one reply both why it holds and where it went.
		case codeMoved(finding):
			profile := a.profile(head)
			asked = append(asked, toReopen{finding.ID, func(reopened bool) string { return layout.Moved(finding, reopened, profile) }, "\n" + layout.MovedMarker(head)})
		default:
			asked = append(asked, toReopen{finding.ID, func(reopened bool) string { return layout.Reopened(finding, head, reopened, layout.GitHub) }, ""})
		}
	}
	for _, risk := range params.Review.Risks {
		if reopensRisk(risk) {
			marker := ""
			if risk.Answer != nil {
				marker = "\n" + layout.AnsweredMarker(risk.Answer.To)
			}
			asked = append(asked, toReopen{*risk.ID, func(reopened bool) string { return layout.ReopenedRisk(risk, head, reopened, layout.GitHub) }, marker})
		}
	}
	return asked
}

func (a *Adapter) reopenThreads(ctx context.Context, params surfacev1.PublishParams, threads map[string]github.Thread) []error {
	var due []toReopen
	for _, asked := range a.reopenings(params) {
		thread, found := threads[asked.id]
		if found && !toldReopened(thread, params.Change.Head) {
			due = append(due, asked)
		}
	}
	if len(due) == 0 {
		return nil
	}
	var pr github.PullRequest
	if a.access.Resolve {
		var err error
		if pr, err = a.host.PullRequest(ctx, a.number); err != nil {
			return []error{err}
		}
	}
	var failed []error
	for _, asked := range due {
		thread := threads[asked.id]
		if a.access.Resolve {
			open, err := a.host.Unresolve(ctx, pr, thread)
			if err != nil {
				failed = append(failed, err)
				continue
			}
			if !open {
				fmt.Fprintf(a.log, "panel-github: someone other than the change's author resolved the thread of %s since it was read, so it is left as it is\n", asked.id)
				continue
			}
		}
		// The reply is posted last, because a thread that has one is not tried again.
		body := asked.told(a.access.Resolve) + "\n\n" + reopenedMarker(params.Change.Head) + asked.marker
		if err := a.host.Reply(ctx, a.number, thread, body); err != nil {
			failed = append(failed, err)
		}
	}
	return failed
}

func notReopened(failed ...error) error {
	return notFinished("reopening a thread: ", failed...)
}
