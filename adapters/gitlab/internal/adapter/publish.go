package adapter

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/url"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/one-harsh/panel/adapters/gitlab/internal/gitlab"
	"github.com/one-harsh/panel/adapters/internal/layout"
	"github.com/one-harsh/panel/adapters/internal/transport"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// TODO: give each finding a thread, and keep Panel's record.
func (a *Adapter) Publish(ctx context.Context, params surfacev1.PublishParams) (surfacev1.PublishResult, error) {
	if params.Change.Repository != a.repository {
		return surfacev1.PublishResult{}, &surfacev1.CouldNotPublish{
			Message: fmt.Sprintf("the review is of %s, and this session is for %s", params.Change.Repository, a.repository)}
	}
	marker := markerOf(params.Key)
	now, err := a.visible(ctx, marker)
	if err != nil {
		return surfacev1.PublishResult{}, transport.NotPublished(err)
	}
	// An attempt whose answer was lost may still have published the review.
	if now.summary.Body != "" {
		fmt.Fprintln(a.log, "panel-gitlab: an earlier attempt published this review, so it is not published again")
	} else if now, err = a.send(ctx, params, now, marker); err != nil {
		return surfacev1.PublishResult{}, now.failed(err)
	}
	return surfacev1.PublishResult{Threads: []surfacev1.Placement{}}, nil
}

// What Panel has on the merge request.
type visible struct {
	// Of this review, and empty until it is published.
	summary gitlab.Discussion
	// Whether anything of this review is there.
	published bool
}

func (a *Adapter) visible(ctx context.Context, marker string) (visible, error) {
	own, err := a.host.DiscussionsBy(ctx, a.project, a.iid, a.user)
	if err != nil {
		return visible{}, err
	}
	found := visible{}
	for _, each := range own {
		if strings.Contains(each.Body, marker) {
			found.summary, found.published = each, true
		}
	}
	return found, nil
}

func (v visible) failed(err error) error {
	if !v.published {
		return transport.NotPublished(err)
	}
	return &surfacev1.CouldNotPublish{Published: true, Retryable: surfacev1.Retryable(err), Message: transport.Said(err)}
}

// Publishes the review, and returns what GitLab then shows, also when it fails.
func (a *Adapter) send(ctx context.Context, params surfacev1.PublishParams, before visible, marker string) (visible, error) {
	summary, err := a.summaryOf(params, marker)
	if err != nil {
		return before, err
	}
	// Publishing names no commit, so the head is checked just before it.
	mr, err := a.host.MergeRequest(ctx, a.project, a.iid)
	if err != nil {
		return before, err
	}
	if mr.Head != params.Change.Head {
		return before, &surfacev1.CouldNotPublish{Message: fmt.Sprintf("the review is of %s, and the merge request is now at %s", params.Change.Head, mr.Head)}
	}
	err = a.host.Comment(ctx, a.project, a.iid, summary)
	// A failure does not say whether GitLab posted it, so the merge request is
	// read again.
	after, unread := a.visible(ctx, marker)
	switch {
	case unread != nil && err != nil:
		return before, err
	case unread != nil:
		return visible{published: true}, unread
	case after.summary.Body == "" && err == nil:
		return after, &surfacev1.CouldNotRead{Retryable: true, Message: "GitLab does not show the summary it was sent"}
	case after.summary.Body == "":
		return after, err
	}
	return after, nil
}

// The key is any text, so it is hashed: nothing in it can end the comment that
// hides it.
func markerOf(key string) string {
	return fmt.Sprintf("<!-- panel:review:%x -->", sha256.Sum256([]byte(key)))
}

// https://docs.gitlab.com/api/notes/#create-a-merge-request-note
const maxBody = 1_000_000

// Nothing is silently lost: a review too long for GitLab is refused, never cut
// short.
func (a *Adapter) summaryOf(params surfacev1.PublishParams, marker string) (string, error) {
	head := params.Change.Head
	host := layout.Host{LinkTo: a.linkAt(head), Reviewed: head, ReviewedAt: a.web + "/-/commit/" + url.PathEscape(string(head))}
	body := layout.Markdown(params.Review, layout.GitLab.On(host), true) + "\n" + marker
	if length := utf8.RuneCountInString(body); length > maxBody {
		return "", &surfacev1.CouldNotPublish{
			Message: fmt.Sprintf("the review is %d characters long, and GitLab takes at most %d in one comment", length, maxBody)}
	}
	return body, nil
}

func (a *Adapter) linkAt(head surfacev1.Revision) func(surfacev1.Anchor) string {
	return func(anchor surfacev1.Anchor) string { return linkTo(a.web, string(head), anchor) }
}

func linkTo(web, head string, anchor surfacev1.Anchor) string {
	if anchor.Kind != surfacev1.AnchorKindLines {
		return ""
	}
	// The change's author chose the path, so it is escaped to stay inside the link.
	file := (&url.URL{Path: *anchor.Path}).EscapedPath()
	// GitLab renders Markdown, where lines have no numbers, unless asked not to.
	plain := ""
	if strings.EqualFold(path.Ext(*anchor.Path), ".md") {
		plain = "?plain=1"
	}
	lines := fmt.Sprintf("#L%d", *anchor.StartLine)
	if *anchor.EndLine != *anchor.StartLine {
		lines += fmt.Sprintf("-%d", *anchor.EndLine)
	}
	return web + "/-/blob/" + url.PathEscape(head) + "/" + file + plain + lines
}
