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

// Returns the findings whose thread is still to be reopened and told at the
// head, and those whose thread someone other than the change's author resolved,
// a push included, which stand.
func (v visible) unreopened(findings []surfacev1.Finding, head surfacev1.Revision, author int64) (due []surfacev1.Finding, standing []string) {
	for _, finding := range findings {
		thread, threaded := v.threads[finding.ID]
		switch {
		case !reopens(finding) || !threaded || repliedWith(thread, reopenedMarker(head)):
		case thread.Resolved && thread.ResolvedBy.ID != author:
			standing = append(standing, finding.ID)
		default:
			due = append(due, finding)
		}
	}
	return due, standing
}

// Published, a reply that does not ask for its thread resolved reopens it. Its
// markers keep a retry from telling the reopening or the move again.
func (a *Adapter) reopeningReplies(due []surfacev1.Finding, moved map[string]bool, head surfacev1.Revision, marker string) []reply {
	var replies []reply
	for _, finding := range due {
		said, moveTold := layout.Reopened(finding, head, true, layout.GitLab), ""
		if moved[finding.ID] {
			said, moveTold = layout.Moved(finding, true, a.profile(head)), "\n"+layout.MovedMarker(head)
		}
		body := said + "\n\n" + reopenedMarker(head) + "\n" + marker + moveTold + "\n" + layout.ThreadMarker(finding.ID)
		replies = append(replies, reply{finding.ID, body, false})
	}
	return replies
}

// GitLab can drop a reply as it publishes it, or publish one and leave its
// thread resolved. Only this review's reply counts, so that the author can
// resolve the thread again once a review has told it.
func (a *Adapter) finishReopening(ctx context.Context, params surfacev1.PublishParams, now visible, marker string) error {
	for _, finding := range params.Review.Findings {
		thread, threaded := now.threads[finding.ID]
		told := repliedWith(thread, reopenedMarker(params.Change.Head)+"\n"+marker)
		if !reopens(finding) || !threaded || !told || !thread.Resolved || thread.ResolvedBy.ID != a.author {
			continue
		}
		if err := a.host.Unresolve(ctx, a.project, a.iid, thread.ID); err != nil {
			return err
		}
	}
	due, _ := now.unreopened(params.Review.Findings, params.Change.Head, a.author)
	var untold []string
	for _, finding := range due {
		untold = append(untold, finding.ID)
	}
	return notShown("reopened findings", untold, now.refused)
}
