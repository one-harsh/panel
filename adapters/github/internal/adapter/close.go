package adapter

import (
	"context"
	"slices"
	"strings"

	"github.com/one-harsh/panel/adapters/github/internal/github"
	"github.com/one-harsh/panel/adapters/internal/layout"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const closedMarker = "<!-- panel:closed -->"

func (a *Adapter) closeThreads(ctx context.Context, review surfacev1.Publication, threads map[string]github.Thread) []error {
	var failed []error
	tell := func(id, said string, stays bool) {
		thread, found := threads[id]
		// Every review lists all that its change has closed, so a thread that
		// already has Panel's reply is skipped, even if a person reopened it.
		if !found || slices.ContainsFunc(thread.Replies, func(reply string) bool { return strings.Contains(reply, closedMarker) }) {
			return
		}
		if err := a.closeThread(ctx, thread, said, stays); err != nil {
			failed = append(failed, err)
		}
	}
	for _, finding := range review.Closed {
		if layout.NeedsReply(finding) {
			// An accepted finding's thread stays open, so the accepted issue stays in view.
			tell(finding.ID, layout.Closed(finding, review.Findings, layout.GitHub), finding.Cause == surfacev1.ClosedFindingCauseAccepted)
		}
	}
	for _, risk := range review.ClosedRisks {
		if layout.RiskNeedsReply(risk) {
			tell(risk.ID, layout.ClosedRisk(risk, layout.GitHub), false)
		}
	}
	return failed
}

func (a *Adapter) closeThread(ctx context.Context, thread github.Thread, said string, stays bool) error {
	var err error
	switch {
	case stays:
	case a.access.Resolve:
		err = a.host.Resolve(ctx, a.number, thread)
	default:
		err = a.host.Collapse(ctx, thread)
	}
	if err != nil {
		return err
	}
	// The reply is posted last, because a thread that has one is not tried again.
	return a.host.Reply(ctx, a.number, thread, said+"\n\n"+closedMarker)
}

func notClosed(failed ...error) error {
	return notFinished("closing a thread: ", failed...)
}
