package adapter

import (
	"context"
	"slices"
	"strings"

	"github.com/one-harsh/panel/adapters/github/internal/github"
	"github.com/one-harsh/panel/adapters/internal/layout"
	"github.com/one-harsh/panel/adapters/internal/transport"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const closedMarker = "<!-- panel:closed -->"

// A thread a person resolved needs no reply: GitHub shows who resolved it.
func tellsThread(finding surfacev1.ClosedFinding) bool {
	return finding.Cause != surfacev1.ClosedFindingCauseResolvedByPerson
}

func (a *Adapter) closeThreads(ctx context.Context, closed []surfacev1.ClosedFinding, threads map[string]github.Thread) []error {
	var failed []error
	for _, finding := range closed {
		thread, found := threads[finding.ID]
		// Every review lists all the findings its change has closed, so a thread
		// that already has Panel's reply is skipped, even if a person reopened it.
		if !found || !tellsThread(finding) || slices.ContainsFunc(thread.Replies, func(reply string) bool { return strings.Contains(reply, closedMarker) }) {
			continue
		}
		if err := a.closeThread(ctx, finding, thread); err != nil {
			failed = append(failed, err)
		}
	}
	return failed
}

func (a *Adapter) closeThread(ctx context.Context, finding surfacev1.ClosedFinding, thread github.Thread) error {
	var err error
	switch {
	// An accepted finding's thread stays open, so the accepted issue stays in view.
	case finding.Cause == surfacev1.ClosedFindingCauseAccepted:
	case a.access.Resolve:
		err = a.host.Resolve(ctx, a.number, thread)
	default:
		err = a.host.Collapse(ctx, thread)
	}
	if err != nil {
		return err
	}
	// The reply is posted last, because a thread that has one is not tried again.
	return a.host.Reply(ctx, a.number, thread, layout.Closed(finding, layout.GitHub)+"\n\n"+closedMarker)
}

func notClosed(failed ...error) error {
	messages := make([]string, len(failed))
	for i, err := range failed {
		messages[i] = transport.Said(err)
	}
	return &surfacev1.CouldNotPublish{Message: "replying on a closed finding's thread: " + strings.Join(messages, "; "), Published: true,
		Retryable: slices.ContainsFunc(failed, surfacev1.Retryable)}
}
