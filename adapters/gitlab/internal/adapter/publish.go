package adapter

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/one-harsh/panel/adapters/gitlab/internal/gitlab"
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
	now, err := a.visible(ctx, marker)
	if err != nil {
		return surfacev1.PublishResult{}, transport.NotPublished(err)
	}
	// An attempt whose answer was lost may still have published the review.
	if now.summary.Body != "" {
		fmt.Fprintln(a.log, "panel-gitlab: an earlier attempt published this review, so it is not published again")
	}
	now, err = a.send(ctx, params, now, marker)
	if err == nil {
		err = a.correctSummary(ctx, params, now, marker)
	}
	if err == nil {
		err = a.finishClosing(ctx, params.Review, now, marker)
	}
	if err == nil {
		err = a.finishReopening(ctx, params, now, marker)
	}
	if err == nil {
		err = a.finishMoving(params, now, marker)
	}
	if err == nil {
		err = finishAnswering(params, now)
	}
	if err == nil {
		err = a.leaveEdited(ctx, now, marker)
	}
	if err == nil {
		err = a.act(ctx, params, now.summary.Note)
	}
	if err != nil {
		return surfacev1.PublishResult{}, now.failed(err)
	}
	a.clearRecords(ctx, now)
	placed := []surfacev1.Placement{}
	for _, finding := range params.Review.Findings {
		if thread, ok := now.threads[finding.ID]; ok {
			placed = append(placed, surfacev1.Placement{Finding: finding.ID, Thread: thread.ID})
		}
	}
	return surfacev1.PublishResult{Threads: placed}, nil
}

// What Panel has on the merge request.
type visible struct {
	// Of this review, and empty until it is published.
	summary gitlab.Discussion
	// By finding or risk, whichever review opened them.
	threads map[string]gitlab.Discussion
	// Threads whose comment someone else edited. It can name another finding
	// than Panel wrote there, so none of them is in threads.
	edited []gitlab.Discussion
	// Every summary that holds a record, whichever review it is of.
	recorded []gitlab.Discussion
	// Whether any of this review is there: GitLab can publish its threads and
	// replies and then fail on the summary.
	published bool
	// Findings and risks whose reply GitLab refused in this attempt.
	refused []string
}

func (a *Adapter) visible(ctx context.Context, marker string) (visible, error) {
	own, err := a.host.DiscussionsBy(ctx, a.project, a.iid, a.user)
	if err != nil {
		return visible{}, err
	}
	found := visible{threads: map[string]gitlab.Discussion{}}
	ofThis := func(body string) bool { return strings.Contains(body, marker) }
	for _, each := range own {
		found.published = found.published || ofThis(each.Body) || slices.ContainsFunc(each.Replies, ofThis)
		id, threaded := layout.HeldIn(each.Body)
		if recordIn.MatchString(each.Body) {
			found.recorded = append(found.recorded, each)
		}
		if threaded && each.Edited {
			found.edited = append(found.edited, each)
		} else if _, kept := found.threads[id]; threaded && !kept {
			// A finding or risk keeps its first thread, where any conversation about it started.
			found.threads[id] = each
		} else if !threaded && ofThis(each.Body) {
			found.summary = each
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

// Publishes what is missing of the review, and returns what GitLab then shows,
// also when it fails.
func (a *Adapter) send(ctx context.Context, params surfacev1.PublishParams, before visible, marker string) (visible, error) {
	staged, drafted, err := a.stage(ctx, params, before, marker)
	if err != nil {
		return before, err
	}
	before.refused = staged.refused
	summary := ""
	if before.summary.Body == "" {
		if summary, err = a.summaryOf(params, staged, marker); err != nil {
			return before, err
		}
	} else if !drafted {
		return before, nil
	}
	// Publishing names no commit, so the head is checked just before it.
	mr, err := a.host.MergeRequest(ctx, a.project, a.iid)
	if err != nil {
		return before, err
	}
	if mr.Head != params.Change.Head {
		return before, &surfacev1.CouldNotPublish{Message: fmt.Sprintf("the review is of %s, and the merge request is now at %s", params.Change.Head, mr.Head)}
	}
	if drafted {
		err = a.host.PublishDrafts(ctx, a.project, a.iid, summary)
	} else {
		err = a.host.Comment(ctx, a.project, a.iid, summary)
	}
	// GitLab publishes the drafts, then the summary. Any of them can fail alone,
	// and the answer does not say which did, so the merge request is read again.
	after, unread := a.visible(ctx, marker)
	after.refused = staged.refused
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
	if err != nil {
		fmt.Fprintf(a.log, "panel-gitlab: GitLab shows the review, though publishing it failed: %v\n", err)
	}
	for finding := range staged.threads {
		if _, kept := after.threads[finding]; !kept {
			fmt.Fprintf(a.log, "panel-gitlab: GitLab dropped the thread of finding %s, so the summary lays it out\n", finding)
		}
	}
	return after, nil
}

// Nothing is silently lost: GitLab can drop a thread as it publishes it, and the
// summary then lays out its finding instead.
func (a *Adapter) correctSummary(ctx context.Context, params surfacev1.PublishParams, now visible, marker string) error {
	summary, err := a.summaryOf(params, now, marker)
	if err != nil || summary == now.summary.Body {
		return err
	}
	// The comment is always replaced whole. ReadRecord trusts one Panel edited
	// last, so an edit must not keep any of what someone else wrote there.
	return a.host.EditComment(ctx, a.project, a.iid, now.summary.Note, summary)
}

// Only Panel sees the drafts until they are published together. Returns the
// threads that will be visible then, and whether there are any drafts.
func (a *Adapter) stage(ctx context.Context, params surfacev1.PublishParams, before visible, marker string) (visible, bool, error) {
	staged := visible{threads: maps.Clone(before.threads)}
	missing, untold := before.missing(params.Review.Findings), before.untold(params.Review.Closed)
	risks, untoldRisks := before.missingRisks(params.Review.Risks), before.untoldRisks(params.Review.ClosedRisks)
	reopening, standing := before.unreopened(reopenings(params.Review, params.Change.Head), marker, a.author)
	for _, id := range standing {
		fmt.Fprintf(a.log, "panel-gitlab: someone other than the change's author resolved the thread of %s since it was read, so it is left as it is\n", id)
	}
	unmoved, movedToo := before.unmoved(params.Review.Findings, reopening, params.Change.Head, marker)
	replies := slices.Concat(closingReplies(untold, params.Review.Findings, before, marker), closingRiskReplies(untoldRisks, marker),
		a.reopeningReplies(reopening, movedToo, params.Change.Head, marker), a.movingReplies(unmoved, params.Change.Head, before, marker),
		answeringReplies(before.unanswered(answers(params.Review, params.Change.Head)), before, marker))
	if len(missing)+len(risks)+len(replies) == 0 {
		return staged, false, nil
	}
	wanted := map[string]bool{}
	for _, finding := range missing {
		wanted[finding.ID] = true
	}
	for _, risk := range risks {
		wanted[*risk.ID] = true
	}
	for _, each := range replies {
		wanted[each.id] = true
	}
	drafted, err := a.keepDrafts(ctx, wanted, marker)
	if err != nil {
		return visible{}, false, err
	}
	if len(missing)+len(risks) > 0 {
		if err := a.draftThreads(ctx, params, missing, risks, before, drafted, marker); err != nil {
			return visible{}, false, err
		}
	}
	refused, err := a.draftReplies(ctx, replies, before, drafted)
	if err != nil {
		return visible{}, false, err
	}
	staged.refused = refused
	for _, finding := range missing {
		if body, ok := drafted[finding.ID]; ok {
			staged.threads[finding.ID] = gitlab.Discussion{Body: body}
		}
	}
	return staged, len(drafted) > 0, nil
}

// Once the summary is out, it lays out each finding that has no thread.
func (v visible) missing(findings []surfacev1.Finding) []surfacev1.Finding {
	if v.summary.Body != "" {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(findings), func(finding surfacev1.Finding) bool {
		_, threaded := v.threads[finding.ID]
		return threaded
	})
}

// Each risk with an id gets a thread once, as a finding does.
func (v visible) missingRisks(risks []surfacev1.Risk) []surfacev1.Risk {
	if v.summary.Body != "" {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(risks), func(risk surfacev1.Risk) bool {
		if risk.ID == nil || risk.Anchor == nil {
			return true
		}
		_, threaded := v.threads[*risk.ID]
		return threaded
	})
}

// Adds what it drafts to drafted, by finding or risk.
func (a *Adapter) draftThreads(ctx context.Context, params surfacev1.PublishParams, missing []surfacev1.Finding, risks []surfacev1.Risk, before visible, drafted map[string]string, marker string) error {
	diff, err := a.host.Diff(ctx, a.project, a.iid)
	if err != nil {
		return err
	}
	if diff.Head != params.Change.Head {
		return &surfacev1.CouldNotPublish{Retryable: true,
			Message: fmt.Sprintf("the review is of %s, and GitLab's latest diff of the merge request is of %s", params.Change.Head, diff.Head)}
	}
	host := a.hostOf(params.Change.Head, before, marker)
	for _, finding := range missing {
		if _, already := drafted[finding.ID]; already {
			continue
		}
		if on, found := spotOf(finding, diff.Files, host); found {
			body := threadOf(finding, params.Review.Closed, on, host) + "\n\n" + marker + "\n" + layout.ThreadMarker(finding.ID)
			if err := a.draft(ctx, "finding", finding.ID, body, on, drafted); err != nil {
				return err
			}
		}
	}
	for _, risk := range risks {
		if _, already := drafted[*risk.ID]; already {
			continue
		}
		if on, found := spotOfRisk(*risk.Anchor, diff.Files); found {
			body := riskThreadOf(risk, params.Review.ClosedRisks, on, host) + "\n\n" + marker + "\n" + layout.RiskMarker(*risk.ID)
			if err := a.draft(ctx, "risk", *risk.ID, body, on, drafted); err != nil {
				return err
			}
		}
	}
	return nil
}

func (a *Adapter) draft(ctx context.Context, kind, id, body string, on gitlab.Spot, drafted map[string]string) error {
	err := a.host.AddDraft(ctx, a.project, a.iid, body, on)
	if refused(err) {
		// A review is worth more than where its findings and risks sit.
		fmt.Fprintf(a.log, "panel-gitlab: GitLab refused the thread of %s %s, so the summary lays it out: %s\n", kind, id, transport.Said(err))
		return nil
	}
	if err == nil {
		drafted[id] = body
	}
	return err
}

// Whether GitLab would not take a draft, however often it is sent.
func refused(err error) bool {
	var said *surfacev1.CouldNotRead
	return errors.As(err, &said) && !said.Retryable
}

// Publishing sends every draft the token's user has on the merge request. An
// earlier attempt at this review leaves some, and those still wanted are kept, by
// finding or risk, so that a retry after a rate limit gets further. Those of another
// review are deleted, and those GitLab published before it failed, which it keeps
// as drafts too. One Panel did not write is a person's, who uses the same
// account, so nothing is published.
func (a *Adapter) keepDrafts(ctx context.Context, wanted map[string]bool, marker string) (map[string]string, error) {
	drafts, err := a.host.Drafts(ctx, a.project, a.iid)
	if err != nil {
		return nil, err
	}
	for _, draft := range drafts {
		if _, panels := layout.HeldIn(draft.Body); !panels {
			return nil, &surfacev1.CouldNotPublish{Message: "the token's user has a draft comment on the merge request that Panel did not write, " +
				"and publishing the review would publish it too; publish or delete it, and give Panel an account that nobody else uses"}
		}
	}
	kept := map[string]string{}
	for _, draft := range drafts {
		id, _ := layout.HeldIn(draft.Body)
		if _, twice := kept[id]; wanted[id] && !twice && strings.Contains(draft.Body, marker) {
			kept[id] = draft.Body
			continue
		}
		if err := a.host.DeleteDraft(ctx, a.project, a.iid, draft.ID); err != nil {
			return nil, err
		}
	}
	return kept, nil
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
func (a *Adapter) summaryOf(params surfacev1.PublishParams, shown visible, marker string) (string, error) {
	host := a.hostOf(params.Change.Head, shown, marker)
	body := layout.Markdown(params.Review, layout.GitLab.On(host), true) + "\n"
	if err := fitting("the review", body+marker); err != nil {
		return "", err
	}
	return body + a.hiddenRecord(params.Record, maxBody-len(body+marker)) + marker, nil
}

func fitting(what, body string) error {
	if length := utf8.RuneCountInString(body); length > maxBody {
		return &surfacev1.CouldNotPublish{
			Message: fmt.Sprintf("%s is %d characters long, and GitLab takes at most %d in one comment", what, length, maxBody)}
	}
	return nil
}

func (a *Adapter) hostOf(head surfacev1.Revision, shown visible, marker string) layout.Host {
	host := layout.Host{
		Threaded: map[string]bool{}, Threads: map[string]string{},
		LinkTo: a.link, Reviewed: head, ReviewedAt: a.web + "/-/commit/" + url.PathEscape(string(head)),
	}
	for id, thread := range shown.threads {
		host.Threaded[id] = true
		// A finding whose thread is linked reads as still open from an earlier
		// review, so this review's own threads are not.
		if !strings.Contains(thread.Body, marker) {
			host.Threads[id] = a.addressOf(thread)
		}
	}
	return host
}

func (a *Adapter) addressOf(thread gitlab.Discussion) string {
	return fmt.Sprintf("%s/-/merge_requests/%d#note_%d", a.web, a.iid, thread.Note)
}

func (a *Adapter) link(anchor surfacev1.Anchor, at surfacev1.Revision) string {
	return linkTo(a.web, string(at), anchor)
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
