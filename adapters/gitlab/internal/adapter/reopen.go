package adapter

import (
	"context"

	"github.com/one-harsh/panel/adapters/internal/layout"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func reopens(finding surfacev1.Finding) bool { return finding.Reopen != nil && *finding.Reopen }

// Naming the head lets a retry of this review skip a thread it told, while a
// later review that finds the thread resolved again tells it again.
func reopenedMarker(head surfacev1.Revision) string { return reopenedPrefix + string(head) + " -->" }

const reopenedPrefix = "<!-- panel:reopened:"

func reopensRisk(risk surfacev1.Risk) bool {
	return risk.ID != nil && risk.Reopen != nil && *risk.Reopen
}

type toReopen struct {
	id, told, idMarker string
}

func reopenings(review surfacev1.Publication, head surfacev1.Revision) []toReopen {
	var asked []toReopen
	for _, finding := range review.Findings {
		if reopens(finding) {
			asked = append(asked, toReopen{finding.ID, layout.Reopened(finding, head, true, layout.GitLab), layout.ThreadMarker(finding.ID)})
		}
	}
	for _, risk := range review.Risks {
		if reopensRisk(risk) {
			asked = append(asked, toReopen{*risk.ID, layout.ReopenedRisk(risk, head, true, layout.GitLab), layout.RiskMarker(*risk.ID)})
		}
	}
	return asked
}

// Returns the threads still to be reopened and told at the head, and the ids of
// those someone other than the change's author resolved, a push included, which
// stand.
func (v visible) unreopened(asked []toReopen, head surfacev1.Revision, author int64) (due []toReopen, standing []string) {
	for _, each := range asked {
		thread, threaded := v.threads[each.id]
		switch {
		case !threaded || repliedWith(thread, reopenedMarker(head)):
		case thread.Resolved && thread.ResolvedBy.ID != author:
			standing = append(standing, each.id)
		default:
			due = append(due, each)
		}
	}
	return due, standing
}

// Published, a reply that does not ask for its thread resolved reopens it. Its
// markers keep a retry from telling the reopening or the move again.
func (a *Adapter) reopeningReplies(due []toReopen, moved map[string]surfacev1.Finding, head surfacev1.Revision, marker string) []reply {
	var replies []reply
	for _, each := range due {
		said, moveTold := each.told, ""
		if finding, movedToo := moved[each.id]; movedToo {
			said, moveTold = layout.Moved(finding, true, a.profile(head)), "\n"+layout.MovedMarker(head)
		}
		body := said + "\n\n" + reopenedMarker(head) + "\n" + marker + moveTold + "\n" + each.idMarker
		replies = append(replies, reply{each.id, body, false})
	}
	return replies
}

// GitLab can drop a reply as it publishes it, or publish one and leave its
// thread resolved. Only this review's reply counts, so that the author can
// resolve the thread again once a review has told it.
func (a *Adapter) finishReopening(ctx context.Context, params surfacev1.PublishParams, now visible, marker string) error {
	asked := reopenings(params.Review, params.Change.Head)
	for _, each := range asked {
		thread, threaded := now.threads[each.id]
		told := repliedWith(thread, reopenedMarker(params.Change.Head)+"\n"+marker)
		if !threaded || !told || !thread.Resolved || thread.ResolvedBy.ID != a.author {
			continue
		}
		if err := a.host.Unresolve(ctx, a.project, a.iid, thread.ID); err != nil {
			return err
		}
	}
	due, _ := now.unreopened(asked, params.Change.Head, a.author)
	var untold, untoldRisks []string
	for _, each := range due {
		if _, risk := layout.RiskOf(each.idMarker); risk {
			untoldRisks = append(untoldRisks, each.id)
		} else {
			untold = append(untold, each.id)
		}
	}
	if err := notShown("reopened findings", untold, now.refused); err != nil {
		return err
	}
	return notShown("reopened risks", untoldRisks, now.refused)
}
