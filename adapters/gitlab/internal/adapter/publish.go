package adapter

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/url"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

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
	own, err := a.host.CommentsBy(ctx, a.project, a.iid, a.user)
	if err != nil {
		return surfacev1.PublishResult{}, transport.NotPublished(err)
	}
	published := surfacev1.PublishResult{Threads: []surfacev1.Placement{}}
	// An attempt whose answer was lost may still have published the review.
	if slices.ContainsFunc(own, func(body string) bool { return strings.Contains(body, marker) }) {
		fmt.Fprintln(a.log, "panel-gitlab: an earlier attempt published this review, so it is not published again")
		return published, nil
	}
	// A comment belongs to no commit, so the head is checked just before posting.
	mr, err := a.host.MergeRequest(ctx, a.project, a.iid)
	if err != nil {
		return surfacev1.PublishResult{}, transport.NotPublished(err)
	}
	if mr.Head != params.Change.Head {
		return surfacev1.PublishResult{}, &surfacev1.CouldNotPublish{
			Message: fmt.Sprintf("the review is of %s, and the merge request is now at %s", params.Change.Head, mr.Head)}
	}
	body, err := bodyOf(params, mr.Web, marker)
	if err != nil {
		return surfacev1.PublishResult{}, err
	}
	if err := a.host.Comment(ctx, a.project, a.iid, body); err != nil {
		return surfacev1.PublishResult{}, transport.NotPublished(err)
	}
	return published, nil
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
func bodyOf(params surfacev1.PublishParams, web, marker string) (string, error) {
	head := string(params.Change.Head)
	host := layout.Host{
		LinkTo:   func(anchor surfacev1.Anchor) string { return linkTo(web, head, anchor) },
		Reviewed: params.Change.Head, ReviewedAt: web + "/-/commit/" + url.PathEscape(head),
	}
	body := layout.Markdown(params.Review, layout.GitLab.On(host), true) + "\n" + marker
	if length := utf8.RuneCountInString(body); length > maxBody {
		return "", &surfacev1.CouldNotPublish{
			Message: fmt.Sprintf("the review is %d characters long, and GitLab takes at most %d in one comment", length, maxBody)}
	}
	return body, nil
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
