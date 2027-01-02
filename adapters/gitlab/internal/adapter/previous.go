package adapter

import (
	"context"
	"errors"
	"fmt"

	"github.com/one-harsh/panel/adapters/gitlab/internal/gitlab"
	"github.com/one-harsh/panel/adapters/internal/layout"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func (a *Adapter) ReadPrevious(ctx context.Context) (surfacev1.ReadPreviousResult, error) {
	own, err := a.host.DiscussionsBy(ctx, a.project, a.iid, a.user)
	if err != nil {
		return surfacev1.ReadPreviousResult{}, asRead(err)
	}
	threads := []surfacev1.Thread{}
	unknown := 0
	refusedFor := map[int64]bool{}
	edited := 0
	for _, each := range own {
		if _, held := layout.HeldIn(each.Body); held && each.Edited {
			edited++
			continue
		}
		thread := surfacev1.Thread{Thread: each.ID, Answered: layout.Answered(each.Replies)}
		if finding, marked := layout.FindingOf(each.Body); marked {
			thread.Finding = &finding
		} else if risk, marked := layout.RiskOf(each.Body); marked {
			thread.Risk = &risk
		} else {
			continue
		}
		if each.Resolved {
			by, err := a.resolver(ctx, each.ResolvedBy)
			// A resolution closes nothing unless Panel knows who made it, so one
			// the token may not ask about leaves the finding or risk open.
			var refused *surfacev1.NotPermitted
			if errors.As(err, &refused) {
				by, err = surfacev1.ThreadResolvedByProgram, nil
			}
			if err != nil {
				return surfacev1.ReadPreviousResult{}, asRead(err)
			}
			thread.ResolvedBy = &by
			if each.ResolvedBy.Username != "" {
				thread.Resolver = &each.ResolvedBy.Username
			}
		}
		for _, answer := range each.Answers {
			if refusedFor[answer.By.ID] {
				unknown++
				continue
			}
			role, err := a.role(ctx, answer.By)
			// As with comments, only the replies of a writer the token may not
			// ask about are left out.
			var refused *surfacev1.NotPermitted
			if errors.As(err, &refused) {
				refusedFor[answer.By.ID] = true
				unknown++
				continue
			}
			if err != nil {
				return surfacev1.ReadPreviousResult{}, asRead(err)
			}
			thread.Replies = append(thread.Replies, surfacev1.Reply{ID: answer.ID, By: answer.By.Username, Role: role, Body: answer.Body})
		}
		threads = append(threads, thread)
	}
	if unknown > 0 {
		fmt.Fprintf(a.log, "panel-gitlab: left out %d repl(ies) on Panel's threads whose writers the token may not ask about\n", unknown)
	}
	if edited > 0 {
		fmt.Fprintf(a.log, "panel-gitlab: left out %d of Panel's threads, because someone edited the comment that opened each\n", edited)
	}
	return surfacev1.ReadPreviousResult{Threads: threads}, nil
}

func (a *Adapter) resolver(ctx context.Context, by gitlab.Account) (surfacev1.ThreadResolvedBy, error) {
	switch by.ID {
	case 0, a.user:
		return surfacev1.ThreadResolvedByProgram, nil
	case a.author:
		return surfacev1.ThreadResolvedByAuthor, nil
	}
	who, err := a.lookUp(ctx, by)
	if err != nil {
		return "", err
	}
	if !who.person {
		return surfacev1.ThreadResolvedByProgram, nil
	}
	return surfacev1.ThreadResolvedByPerson, nil
}

func (a *Adapter) role(ctx context.Context, by gitlab.Account) (surfacev1.Role, error) {
	switch by.ID {
	case 0:
		return surfacev1.RoleOther, nil
	case a.author:
		return surfacev1.RoleAuthor, nil
	}
	writes, err := a.mayWrite(ctx, by)
	if err != nil {
		return "", err
	}
	if writes {
		return surfacev1.RoleWriter, nil
	}
	return surfacev1.RoleOther, nil
}

func (a *Adapter) mayWrite(ctx context.Context, by gitlab.Account) (bool, error) {
	who, err := a.lookUp(ctx, by)
	return who.person && who.level >= gitlab.Developer, err
}

type account struct {
	person bool
	level  int
}

// GitLab gives neither with a comment, so each account is asked for once.
func (a *Adapter) lookUp(ctx context.Context, by gitlab.Account) (account, error) {
	if known, ok := a.accounts[by.ID]; ok {
		return known, nil
	}
	var found account
	var err error
	if found.person, err = a.host.IsPerson(ctx, by.ID); err != nil {
		return account{}, err
	}
	if found.person {
		if found.level, err = a.host.Role(ctx, a.project, by.ID); err != nil {
			return account{}, err
		}
	}
	a.accounts[by.ID] = found
	return found, nil
}
