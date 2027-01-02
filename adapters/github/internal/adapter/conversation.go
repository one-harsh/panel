package adapter

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/one-harsh/panel/adapters/github/internal/github"
	"github.com/one-harsh/panel/adapters/internal/layout"
	"github.com/one-harsh/panel/adapters/internal/transport"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const askForReview = "comment `/panel`"

func (a *Adapter) ReadMessage(ctx context.Context, params surfacev1.ReadMessageParams) (surfacev1.ReadMessageResult, error) {
	asked, answered, err := a.asked(ctx, params.Message)
	if err != nil {
		return surfacev1.ReadMessageResult{}, err
	}
	pr, err := a.host.PullRequest(ctx, a.number)
	if err != nil {
		return surfacev1.ReadMessageResult{}, asRead(err)
	}
	role, err := a.host.Role(ctx, pr, asked.By)
	if err != nil {
		return surfacev1.ReadMessageResult{}, err
	}
	// The author of a pull request from a fork often cannot write.
	writes := role == surfacev1.RoleWriter
	if role == surfacev1.RoleAuthor {
		if writes, err = a.host.MayWrite(ctx, asked.By); err != nil {
			return surfacev1.ReadMessageResult{}, err
		}
	}
	message := asked.Comment()
	message.Role = role
	return surfacev1.ReadMessageResult{Message: message, CanWrite: writes, Answered: answered}, nil
}

func (a *Adapter) Answer(ctx context.Context, params surfacev1.AnswerParams) error {
	if params.Change.Repository != a.repository {
		return &surfacev1.CouldNotPublish{
			Message: fmt.Sprintf("the answer is about %s, and this session is for %s", params.Change.Repository, a.repository)}
	}
	asked, answered, err := a.asked(ctx, params.Message)
	var unknown *surfacev1.NotThisAdapters
	if errors.As(err, &unknown) {
		return unknown
	}
	if err != nil {
		return transport.NotPublished(err)
	}
	if answered {
		fmt.Fprintf(a.log, "panel-github: comment %d is already answered, so it is not answered again\n", asked.Number)
		return nil
	}
	quoted := asked.Body
	if asked.On != nil {
		quoted = ""
	}
	body := layout.MessageAnswer(params.Answer, quoted, params.Change, askForReview, layout.GitHub.On(layout.Host{LinkTo: a.link, Reviewed: params.Change.Head}))
	if params.Answer.Record != nil {
		body += "\n\n" + layout.KeptMarker(*params.Answer.Record)
	}
	if params.Answer.Failed == nil {
		body += "\n\n" + answerMarker(asked)
	}
	if err := fitting("the answer", body); err != nil {
		return err
	}
	if asked.On != nil {
		err = a.host.Reply(ctx, a.number, github.Thread{Comment: asked.On.Root}, body)
	} else {
		err = a.host.Comment(ctx, a.number, body)
	}
	if err != nil {
		return transport.NotPublished(err)
	}
	return nil
}

// Read from this pull request's own comments, so a comment on another one is
// never found.
func (a *Adapter) asked(ctx context.Context, name string) (github.Message, bool, error) {
	number, err := commentNumber(name)
	if err != nil {
		return github.Message{}, false, err
	}
	messages, err := a.host.Messages(ctx, a.number)
	if err != nil {
		return github.Message{}, false, asRead(err)
	}
	at := slices.IndexFunc(messages, func(each github.Message) bool { return each.Number == number && !each.Own })
	if at < 0 {
		return github.Message{}, false, &surfacev1.NotThisAdapters{Message: fmt.Sprintf("pull request %d has no comment %d by a person", a.number, number)}
	}
	answered := slices.ContainsFunc(messages, func(each github.Message) bool { return isAnswer(each, messages[at]) })
	return messages[at], answered, nil
}

func (a *Adapter) answersIn(messages []github.Message) []surfacev1.GivenAnswer {
	var given []surfacev1.GivenAnswer
	for _, said := range messages {
		to := slices.IndexFunc(messages, func(each github.Message) bool { return !each.Own && isAnswer(said, each) })
		switch {
		case to < 0:
		// Anyone who can write to the repository can edit Panel's comments.
		case said.Edited:
			fmt.Fprintf(a.log, "panel-github: Panel's answer in comment %d has been edited, so it is left out\n", said.Number)
		default:
			text, record := layout.Kept(strings.TrimSuffix(strings.TrimSpace(said.Body), answerMarker(messages[to])))
			answer := surfacev1.GivenAnswer{To: messages[to].ID, Text: strings.TrimSpace(text), At: said.At}
			if record != "" {
				answer.Record = &record
			}
			given = append(given, answer)
		}
	}
	return given
}

// Only at the end: a path in the answer above it can quote a marker.
func isAnswer(said, asked github.Message) bool {
	return said.Own && strings.HasSuffix(strings.TrimSpace(said.Body), answerMarker(asked))
}

func answerMarker(asked github.Message) string {
	return layout.AnsweredMarker(strconv.FormatInt(asked.Number, 10))
}
