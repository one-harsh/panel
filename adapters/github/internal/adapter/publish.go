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
		return surfacev1.PublishResult{}, notPublished(err)
	}
	// An attempt whose answer was lost may still have published the review.
	earlier := slices.IndexFunc(reviews, func(review github.Review) bool { return strings.Contains(review.Body, marker) })
	if earlier >= 0 {
		fmt.Fprintln(a.log, "panel-github: an earlier attempt published this review, so it is not published again")
		return a.published(ctx, params, reviews[earlier].ID, true)
	}
	own, err := a.host.OwnThreads(ctx, a.number)
	if err != nil {
		return surfacev1.PublishResult{}, notPublished(err)
	}
	diff, err := a.host.Diff(ctx, a.number)
	if err != nil {
		return surfacev1.PublishResult{}, notPublished(err)
	}
	threads := byFinding(own)
	body, comments, err := a.laidOut(params, threads, diff)
	if err != nil {
		return surfacev1.PublishResult{}, err
	}
	review, err := a.host.Review(ctx, a.number, params.Change.Head, body, comments)
	var refused *github.Refused
	if errors.As(err, &refused) && len(comments) > 0 {
		// GitHub refuses a whole review for one line it will not take, and a
		// review is worth more than where its findings sit. One refused for
		// another reason is refused again.
		fmt.Fprintf(a.log, "panel-github: GitHub refused the review, so it is posted again with no new finding on its lines: %v\n", refused)
		if body, _, err = a.laidOut(params, threads, nil); err != nil {
			return surfacev1.PublishResult{}, err
		}
		review, err = a.host.Review(ctx, a.number, params.Change.Head, body, nil)
	}
	if err != nil {
		return surfacev1.PublishResult{}, notPublished(err)
	}
	return a.published(ctx, params, review, false)
}

func (a *Adapter) published(ctx context.Context, params surfacev1.PublishParams, review int64, retry bool) (surfacev1.PublishResult, error) {
	if err := a.keepRecord(ctx, params, review, retry); err != nil {
		return surfacev1.PublishResult{}, err
	}
	own, err := a.host.OwnThreads(ctx, a.number)
	if err != nil {
		if slices.ContainsFunc(params.Review.Closed, isFixed) {
			return surfacev1.PublishResult{}, notClosed(err)
		}
		fmt.Fprintf(a.log, "panel-github: the review is published, but which thread holds which finding could not be read: %v\n", err)
	}
	threads := byFinding(own)
	if failed := a.closeThreads(ctx, params.Review.Closed, threads); len(failed) > 0 {
		return surfacev1.PublishResult{}, notClosed(failed...)
	}
	placed := []surfacev1.Placement{}
	for _, finding := range params.Review.Findings {
		if thread, ok := threads[finding.ID]; ok {
			placed = append(placed, surfacev1.Placement{Finding: finding.ID, Thread: thread.ID})
		}
	}
	return surfacev1.PublishResult{Threads: placed}, nil
}

func (a *Adapter) laidOut(params surfacev1.PublishParams, earlier map[string]github.Thread, diff map[string][]github.Lines) (string, []github.LineComment, error) {
	link := func(anchor surfacev1.Anchor) string { return linkTo(a.web, params.Change.Head, anchor) }
	threaded, stillOpen := map[string]bool{}, map[string]string{}
	var comments []github.LineComment
	for _, finding := range params.Review.Findings {
		if thread, ok := earlier[finding.ID]; ok {
			threaded[finding.ID], stillOpen[finding.ID] = true, thread.URL
			continue
		}
		if on, ok := spot(finding.Anchor, diff[pathOf(finding.Anchor)]); ok {
			threaded[finding.ID] = true
			comments = append(comments, commentOn(finding, on, link(finding.Anchor)))
		}
	}
	body, err := bodyOf(params.Review, layout.Host{
		Threaded: threaded, StillOpen: stillOpen, LinkTo: link,
		Reviewed: params.Change.Head, ReviewedAt: a.web + "/commit/" + url.PathEscape(string(params.Change.Head)),
	}, markerOf(params.Key))
	return body, comments, err
}

func pathOf(anchor surfacev1.Anchor) string {
	if anchor.Path == nil {
		return ""
	}
	return *anchor.Path
}

// A finding keeps its first thread, where any conversation about it started.
func byFinding(own []github.Thread) map[string]github.Thread {
	threads := map[string]github.Thread{}
	for _, thread := range own {
		id, marked := findingOf(thread.Body)
		if !marked {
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

// Publishing is one request, so whatever failed, no review is known to be
// visible. When only the answer was lost, trying again finds the review by
// its key.
func notPublished(err error) error {
	var refused *surfacev1.NotPermitted
	if errors.As(err, &refused) {
		return refused
	}
	return &surfacev1.CouldNotPublish{Message: said(err), Retryable: surfacev1.Retryable(err)}
}

func said(err error) string {
	var failed surfacev1.WireError
	if errors.As(err, &failed) {
		return failed.WireMessage()
	}
	return err.Error()
}
