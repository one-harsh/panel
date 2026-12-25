package adapter

import (
	"context"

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
	threads := []surfacev1.Thread{}
	for _, each := range own {
		finding, marked := findingOf(each.Body)
		if !marked {
			continue
		}
		thread := surfacev1.Thread{Thread: each.ID, Finding: finding}
		if resolution, resolved := resolutions[each.ID]; resolved {
			thread.ResolvedBy = &resolution.By
			if resolution.Login != "" {
				thread.Resolver = &resolution.Login
			}
		}
		threads = append(threads, thread)
	}
	return surfacev1.ReadPreviousResult{Threads: threads}, nil
}
