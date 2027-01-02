package adapter

import (
	"context"
	"fmt"

	"github.com/one-harsh/panel/adapters/github/internal/github"
	"github.com/one-harsh/panel/adapters/internal/layout"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func (a *Adapter) ReadPrevious(ctx context.Context) (surfacev1.ReadPreviousResult, error) {
	pr, err := a.host.PullRequest(ctx, a.number)
	if err != nil {
		return surfacev1.ReadPreviousResult{}, asRead(err)
	}
	own, err := a.host.OwnThreads(ctx, a.number)
	if err != nil {
		return surfacev1.ReadPreviousResult{}, asRead(err)
	}
	resolutions, err := a.host.Resolutions(ctx, pr)
	if err != nil {
		return surfacev1.ReadPreviousResult{}, asRead(err)
	}
	threads, roles := []surfacev1.Thread{}, map[github.Account]surfacev1.Role{}
	edited := 0
	for _, each := range own {
		if each.Edited {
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
		if resolution, resolved := resolutions[each.ID]; resolved {
			thread.ResolvedBy = &resolution.By
			if resolution.Login != "" {
				thread.Resolver = &resolution.Login
			}
		}
		for _, answer := range each.Answers {
			role, known := roles[answer.By]
			if !known {
				if role, err = a.host.Role(ctx, pr, answer.By); err != nil {
					return surfacev1.ReadPreviousResult{}, asRead(err)
				}
				roles[answer.By] = role
			}
			thread.Replies = append(thread.Replies, surfacev1.Reply{ID: answer.ID, By: answer.By.Login, Role: role, Body: answer.Body})
		}
		threads = append(threads, thread)
	}
	if edited > 0 {
		fmt.Fprintf(a.log, "panel-github: left out %d of Panel's threads, because someone edited the comment that opened each\n", edited)
	}
	return surfacev1.ReadPreviousResult{Threads: threads}, nil
}
