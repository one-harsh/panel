package adapter

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/one-harsh/panel/adapters/gitlab/internal/gitlab"
	"github.com/one-harsh/panel/adapters/internal/layout"
	"github.com/one-harsh/panel/adapters/internal/transport"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// TODO: name the comment that asks for one, once a comment starts anything on GitLab.
const askForReview = "request a review from Panel's account"

func (a *Adapter) ReadMessage(ctx context.Context, params surfacev1.ReadMessageParams) (surfacev1.ReadMessageResult, error) {
	mr, err := a.host.MergeRequest(ctx, a.project, a.iid)
	if err != nil {
		return surfacev1.ReadMessageResult{}, asRead(err)
	}
	question, answered, err := a.question(ctx, params.Message, mr.Head)
	if err != nil {
		return surfacev1.ReadMessageResult{}, err
	}
	if question.Role, err = a.role(ctx, question.By); err != nil {
		return surfacev1.ReadMessageResult{}, asRead(err)
	}
	// The author of a merge request from a fork often cannot write.
	writes := question.Role == surfacev1.RoleWriter
	if question.Role == surfacev1.RoleAuthor {
		if writes, err = a.mayWrite(ctx, question.By); err != nil {
			return surfacev1.ReadMessageResult{}, asRead(err)
		}
	}
	return surfacev1.ReadMessageResult{Message: question.Comment, CanWrite: writes, Answered: answered}, nil
}

// Always a reply: GitLab makes a thread of a comment that had none. ReadRecord
// looks only at the last discussion Panel began, and an answer must not begin one.
func (a *Adapter) Answer(ctx context.Context, params surfacev1.AnswerParams) error {
	if params.Change.Repository != a.repository {
		return &surfacev1.CouldNotPublish{
			Message: fmt.Sprintf("the answer is about %s, and this session is for %s", params.Change.Repository, a.repository)}
	}
	question, answered, err := a.question(ctx, params.Message, params.Change.Head)
	var unknown *surfacev1.NotThisAdapters
	if errors.As(err, &unknown) {
		return unknown
	}
	if err != nil {
		return transport.NotPublished(err)
	}
	if answered {
		fmt.Fprintf(a.log, "panel-gitlab: comment %s is already answered, so it is not answered again\n", question.ID)
		return nil
	}
	body := layout.MessageAnswer(params.Answer, "", params.Change, askForReview, layout.GitLab.On(layout.Host{LinkTo: a.link, Reviewed: params.Change.Head}))
	if params.Answer.Record != nil {
		body += "\n\n" + layout.KeptMarker(*params.Answer.Record)
	}
	if params.Answer.Failed == nil {
		body += "\n\n" + layout.AnsweredMarker(question.ID)
	}
	if err := fitting("the answer", body); err != nil {
		return err
	}
	if err := a.host.Reply(ctx, a.project, a.iid, question.Discussion, body); err != nil {
		return transport.NotPublished(err)
	}
	return nil
}

// Read from this merge request's own comments, so one on another is never found.
func (a *Adapter) question(ctx context.Context, name string, head surfacev1.Revision) (gitlab.Comment, bool, error) {
	said, err := a.host.Comments(ctx, a.project, a.iid, head)
	if err != nil {
		return gitlab.Comment{}, false, asRead(err)
	}
	id := strings.TrimPrefix(name, commentPrefix)
	at := slices.IndexFunc(said, func(each gitlab.Comment) bool { return commentPrefix+each.ID == name && each.By.ID != a.user })
	if at < 0 {
		return gitlab.Comment{}, false, &surfacev1.NotThisAdapters{Message: fmt.Sprintf("merge request %d has no comment %q by anyone but Panel", a.iid, name)}
	}
	if !a.mayUse(said[at]) {
		return gitlab.Comment{}, false, &surfacev1.NotThisAdapters{Message: fmt.Sprintf(
			"%s is a comment that GitLab marks internal, or does not say is not; --include-confidential lets Panel answer it", name)}
	}
	answered := slices.ContainsFunc(said, func(each gitlab.Comment) bool { return a.isAnswer(each, id) })
	return said[at], answered, nil
}

func (a *Adapter) answersIn(ctx context.Context, said []gitlab.Comment) ([]surfacev1.GivenAnswer, error) {
	var answers []surfacev1.GivenAnswer
	var edited map[int64]bool
	for _, each := range said {
		to := slices.IndexFunc(said, func(asked gitlab.Comment) bool { return asked.By.ID != a.user && a.isAnswer(each, asked.ID) })
		if to < 0 || !a.mayUse(each) {
			continue
		}
		if edited == nil {
			var err error
			if edited, err = a.host.EditedByOthers(ctx, a.project, a.iid); err != nil {
				return nil, asRead(err)
			}
		}
		// A maintainer can edit Panel's comments.
		if byOther, listed := edited[each.Note]; byOther || !listed {
			fmt.Fprintf(a.log, "panel-gitlab: GitLab does not show that Panel's answer in comment %d is as Panel wrote it, so it is left out\n", each.Note)
			continue
		}
		text, record := layout.Kept(strings.TrimSuffix(strings.TrimSpace(each.Body), layout.AnsweredMarker(said[to].ID)))
		given := surfacev1.GivenAnswer{To: said[to].ID, Text: strings.TrimSpace(text), At: each.At}
		if record != "" {
			given.Record = &record
		}
		answers = append(answers, given)
	}
	return answers, nil
}

// Only at the end: a path in the answer above it can quote a marker.
func (a *Adapter) isAnswer(said gitlab.Comment, name string) bool {
	return said.By.ID == a.user && strings.HasSuffix(strings.TrimSpace(said.Body), layout.AnsweredMarker(name))
}
