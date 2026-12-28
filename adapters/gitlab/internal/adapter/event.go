package adapter

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/one-harsh/panel/adapters/gitlab/internal/gitlab"
)

// The merge request the webhook's event asks Panel to review, or 0 with the
// reason logged. project is the one whose pipeline runs.
func (a *Adapter) AsksReview(ctx context.Context, payload []byte, project string) (int, error) {
	event, err := gitlab.ReadEvent(payload)
	if err != nil {
		return 0, err
	}
	if event.Kind != "merge_request" {
		return a.noReview("it is a %q event, not a merge request's", event.Kind)
	}
	// Another project's webhook, or anyone holding the trigger token, can send one.
	if !strings.EqualFold(event.ProjectPath, project) {
		return a.noReview("the event is about project %q, and the pipeline runs for %q", event.ProjectPath, project)
	}
	iid := event.MergeRequest
	if !event.Open {
		return a.noReview("merge request !%d is not open", iid)
	}
	asked, err := a.asked(ctx, event)
	if err != nil {
		return 0, err
	}
	if asked == "" {
		return a.noReview("this %q event on merge request !%d is no opening, push or request for Panel's review", event.Action, iid)
	}
	// Reviews cost money, so only a person who may push to the project starts one.
	a.project = project
	who, err := a.lookUp(ctx, event.By)
	if err != nil {
		return 0, err
	}
	if !who.person || who.level < gitlab.Developer {
		return a.noReview("merge request !%d %s by %q, who is not a person with at least the Developer role", iid, asked, event.By.Username)
	}
	// The event comes from anyone holding the trigger token, so only what GitLab
	// itself confirms is trusted: a made-up event can at most start a review of
	// the merge request as it really stands.
	mr, err := a.host.MergeRequest(ctx, project, iid)
	if err != nil {
		return 0, err
	}
	if !mr.Open {
		return a.noReview("GitLab says merge request !%d is not open", iid)
	}
	if mr.Head != event.Head {
		return a.noReview("GitLab says merge request !%d's head is %s, not the event's %q", iid, mr.Head, event.Head)
	}
	if asked == panelRequested && !slices.ContainsFunc(mr.Reviewers, func(r gitlab.Account) bool { return r.ID == a.user }) {
		return a.noReview("GitLab does not list Panel's account among merge request !%d's reviewers", iid)
	}
	fmt.Fprintf(a.log, "panel-gitlab: merge request !%d %s by %q, so Panel reviews it\n", iid, asked, event.By.Username)
	return iid, nil
}

const panelRequested = "had Panel's review requested"

// What the event did that asks for a review, or empty.
func (a *Adapter) asked(ctx context.Context, event gitlab.Event) (string, error) {
	switch {
	// A draft is reviewed once it is marked ready, or when someone asks.
	case event.Action == "open" && !event.Draft:
		return "was opened", nil
	case event.Action == "reopen" && !event.Draft:
		return "was reopened", nil
	case event.Action != "update":
		return "", nil
	case event.Pushed && !event.Draft:
		return "was pushed to", nil
	case event.MarkedReady:
		return "was marked ready", nil
	case event.Reviewers == nil:
		return "", nil
	}
	user, err := a.host.User(ctx)
	if err != nil {
		return "", err
	}
	a.user = user
	if requested(event.Reviewers, user) {
		return panelRequested, nil
	}
	return "", nil
}

// Panel's account was added as a reviewer, or asked to review again.
func requested(change *gitlab.ReviewersChange, user int64) bool {
	is := func(r gitlab.Reviewer) bool { return r.ID == user }
	now := slices.IndexFunc(change.Current, is)
	if now < 0 {
		return false
	}
	before := slices.IndexFunc(change.Previous, is)
	return before < 0 || change.Current[now].ReRequested && !change.Previous[before].ReRequested
}

func (a *Adapter) noReview(format string, args ...any) (int, error) {
	fmt.Fprintf(a.log, "panel-gitlab: no review: "+format+"\n", args...)
	return 0, nil
}
