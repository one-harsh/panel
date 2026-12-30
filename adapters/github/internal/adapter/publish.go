package adapter

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/one-harsh/panel/adapters/github/internal/github"
	"github.com/one-harsh/panel/adapters/internal/layout"
	"github.com/one-harsh/panel/adapters/internal/transport"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func (a *Adapter) Publish(ctx context.Context, params surfacev1.PublishParams) (surfacev1.PublishResult, error) {
	if params.Change.Repository != a.repository {
		return surfacev1.PublishResult{}, &surfacev1.CouldNotPublish{
			Message: fmt.Sprintf("the review is of %s, and this session is for %s", params.Change.Repository, a.repository)}
	}
	marker := markerOf(params.Key)
	reviews, err := a.host.OwnReviews(ctx, a.number)
	if err != nil {
		return surfacev1.PublishResult{}, transport.NotPublished(err)
	}
	// An attempt whose answer was lost may still have published the review.
	earlier := slices.IndexFunc(reviews, func(review github.Review) bool { return strings.Contains(review.Body, marker) })
	if earlier >= 0 {
		fmt.Fprintln(a.log, "panel-github: an earlier attempt published this review, so it is not published again")
		return a.published(ctx, params, reviews[earlier], reviews[:earlier], true)
	}
	own, err := a.host.OwnThreads(ctx, a.number)
	if err != nil {
		return surfacev1.PublishResult{}, transport.NotPublished(err)
	}
	diff, err := a.host.Diff(ctx, a.number)
	if err != nil {
		return surfacev1.PublishResult{}, transport.NotPublished(err)
	}
	threads := byMarker(own)
	notice := a.noticeOf(params.Review.Verdict.Outcome, reviews)
	body, comments, err := a.laidOut(params, notice, threads, diff)
	if err != nil {
		return surfacev1.PublishResult{}, err
	}
	event := github.CommentReview
	switch {
	case params.Actions.Approve:
		event = github.ApproveReview
	case params.Actions.RequestChanges == surfacev1.ActionsRequestChangesSet:
		event = github.RequestChangesReview
	}
	review, err := a.host.Review(ctx, a.number, params.Change.Head, event, body, comments)
	var refused *github.Refused
	if errors.As(err, &refused) && len(comments) > 0 {
		// GitHub refuses a whole review for one line it will not take, and a
		// review is worth more than where its findings sit. One refused for
		// another reason is refused again.
		fmt.Fprintf(a.log, "panel-github: GitHub refused the review, so it is posted again with no new finding on its lines: %v\n", refused)
		if body, _, err = a.laidOut(params, notice, threads, nil); err != nil {
			return surfacev1.PublishResult{}, err
		}
		review, err = a.host.Review(ctx, a.number, params.Change.Head, event, body, nil)
	}
	if err != nil {
		return surfacev1.PublishResult{}, transport.NotPublished(err)
	}
	return a.published(ctx, params, github.Review{ID: review, Body: body}, reviews, false)
}

// Neither step stops the other: an approval or a request left standing keeps
// its hold on merging, and a record not kept makes the next review cover the
// whole change. Dismissing comes first, so that an approval outlives the new
// review as briefly as it can.
func (a *Adapter) published(ctx context.Context, params surfacev1.PublishParams, posted github.Review, before []github.Review, retry bool) (surfacev1.PublishResult, error) {
	var failed []error
	if err := a.withdraw(ctx, params.Actions, posted, before); err != nil {
		failed = append(failed, err)
	}
	result, err := a.followUp(ctx, params, posted.ID, retry)
	if err != nil {
		failed = append(failed, err)
	}
	if len(failed) > 0 {
		return surfacev1.PublishResult{}, notFinished("", failed...)
	}
	return result, nil
}

// The review is out, and only CouldNotPublish can say so, whatever failed.
func notFinished(doing string, failed ...error) error {
	messages := make([]string, len(failed))
	for i, err := range failed {
		messages[i] = transport.Said(err)
	}
	return &surfacev1.CouldNotPublish{Message: doing + strings.Join(messages, "; "), Published: true,
		Retryable: slices.ContainsFunc(failed, surfacev1.Retryable)}
}

func (a *Adapter) followUp(ctx context.Context, params surfacev1.PublishParams, review int64, retry bool) (surfacev1.PublishResult, error) {
	if err := a.keepRecord(ctx, params, review, retry); err != nil {
		return surfacev1.PublishResult{}, err
	}
	own, err := a.host.OwnThreads(ctx, a.number)
	if err != nil {
		switch {
		case slices.ContainsFunc(params.Review.ClosedRisks, layout.RiskNeedsReply) || slices.ContainsFunc(params.Review.Closed, layout.NeedsReply):
			return surfacev1.PublishResult{}, notClosed(err)
		case len(a.reopenings(params)) > 0:
			return surfacev1.PublishResult{}, notReopened(err)
		case slices.ContainsFunc(params.Review.Findings, codeMoved):
			return surfacev1.PublishResult{}, notMoved(err)
		case slices.ContainsFunc(params.Review.Risks, answered):
			return surfacev1.PublishResult{}, notAnswered(err)
		}
		fmt.Fprintf(a.log, "panel-github: the review is published, but which thread holds which finding could not be read: %v\n", err)
	}
	threads := byMarker(own)
	var failed []error
	if closing := a.closeThreads(ctx, params.Review, threads); len(closing) > 0 {
		failed = append(failed, notClosed(closing...))
	}
	if reopening := a.reopenThreads(ctx, params, threads); len(reopening) > 0 {
		failed = append(failed, notReopened(reopening...))
	}
	if answering := a.answerThreads(ctx, params, threads); len(answering) > 0 {
		failed = append(failed, notAnswered(answering...))
	}
	if leaving := a.leaveEdited(ctx, own, threads, review); len(leaving) > 0 {
		failed = append(failed, notFinished("telling an edited thread where its finding continues: ", leaving...))
	}
	if len(failed) > 0 {
		return surfacev1.PublishResult{}, notFinished("", failed...)
	}
	if err := a.tellMoves(ctx, params, threads, review); err != nil {
		return surfacev1.PublishResult{}, err
	}
	placed := []surfacev1.Placement{}
	for _, finding := range params.Review.Findings {
		if thread, ok := threads[finding.ID]; ok {
			placed = append(placed, surfacev1.Placement{Finding: finding.ID, Thread: thread.ID})
		}
	}
	return surfacev1.PublishResult{Threads: placed}, nil
}

func (a *Adapter) laidOut(params surfacev1.PublishParams, notice string, earlier map[string]github.Thread, diff map[string][]github.Lines) (string, []github.LineComment, error) {
	link := func(anchor surfacev1.Anchor, at surfacev1.Revision) string { return linkTo(a.web, at, anchor) }
	reviewed := params.Change.Head
	threaded, threads := map[string]bool{}, map[string]string{}
	for id, thread := range earlier {
		threads[id] = thread.URL
	}
	var comments []github.LineComment
	for _, finding := range params.Review.Findings {
		if _, ok := earlier[finding.ID]; ok {
			threaded[finding.ID] = true
			continue
		}
		host := layout.Host{Threads: threads, LinkTo: link, Reviewed: reviewed}
		if on, ok := spotOf(finding, diff, host); ok {
			threaded[finding.ID] = true
			comments = append(comments, commentOn(finding, params.Review.Closed, on, host))
		}
	}
	for _, risk := range params.Review.Risks {
		on, ok := spotOfRisk(risk, diff)
		if !ok {
			continue
		}
		if _, opened := earlier[*risk.ID]; !opened {
			comments = append(comments, commentOnRisk(risk, params.Review.ClosedRisks, on, layout.Host{Threads: threads, LinkTo: link, Reviewed: reviewed}))
		}
	}
	body, err := bodyOf(params.Review, layout.Host{
		Notice:   notice,
		Threaded: threaded, Threads: threads, LinkTo: link,
		Reviewed: params.Change.Head, ReviewedAt: a.web + "/commit/" + url.PathEscape(string(params.Change.Head)),
	}, reviewedMarker(params.Change.Head)+"\n"+markerOf(params.Key))
	return body, comments, err
}

func pathOf(anchor surfacev1.Anchor) string {
	if anchor.Path == nil {
		return ""
	}
	return *anchor.Path
}

// By the id of the finding or risk each holds, which keeps its first thread,
// where any conversation about it started. An edited comment can name another
// finding than Panel wrote there, so its thread holds none.
func byMarker(own []github.Thread) map[string]github.Thread {
	threads := map[string]github.Thread{}
	for _, thread := range own {
		id, marked := layout.HeldIn(thread.Body)
		if !marked || thread.Edited {
			continue
		}
		if _, kept := threads[id]; !kept {
			threads[id] = thread
		}
	}
	return threads
}

// The key is any text, so it is hashed: nothing in it can end the comment
// that hides it.
func markerOf(key string) string {
	return fmt.Sprintf("%s%x -->", reviewMarker, sha256.Sum256([]byte(key)))
}

const reviewMarker = "<!-- panel:review:"

// TODO: a real App confirms GitHub counts characters, not bytes.
const maxBody = 65_536

// Nothing is silently lost: a review too long for GitHub is refused, never
// cut short.
// TODO: what does not fit moves to Panel's check run.
func bodyOf(review surfacev1.Publication, host layout.Host, marker string) (string, error) {
	body := layout.Markdown(review, layout.GitHub.On(host), true) + "\n" + marker
	if length := utf8.RuneCountInString(body); length > maxBody {
		return "", &surfacev1.CouldNotPublish{
			Message: fmt.Sprintf("the review is %d characters long, and GitHub takes at most %d in one post", length, maxBody)}
	}
	return body, nil
}
