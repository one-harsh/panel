package github

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// GitHub shows two kinds of check on a commit, check runs and commit
// statuses, and a pull request's checks are both. Panel's own check run, the
// one its App wrote, is left out as its comments are: what Panel said earlier
// never comes back to it as material.
func (c *Client) Checks(ctx context.Context, head surfacev1.Revision) ([]surfacev1.Check, error) {
	commit := c.repository() + "/commits/" + url.PathEscape(string(head))
	var checks []surfacev1.Check
	err := c.pages(ctx, commit+"/check-runs", func(page []byte) error {
		var runs struct {
			CheckRuns []struct {
				Name string `json:"name"`
				App  struct {
					ID int64 `json:"id"`
				} `json:"app"`
				Status     string `json:"status"`
				Conclusion string `json:"conclusion"`
				Output     struct {
					Title   string `json:"title"`
					Summary string `json:"summary"`
				} `json:"output"`
			} `json:"check_runs"`
		}
		if err := json.Unmarshal(page, &runs); err != nil {
			return err
		}
		for _, run := range runs.CheckRuns {
			if run.App.ID == c.auth.appID {
				continue
			}
			checks = append(checks, surfacev1.Check{
				Name:    run.Name,
				State:   runState(run.Status, run.Conclusion),
				Summary: strings.TrimSpace(run.Output.Title + "\n\n" + run.Output.Summary),
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = c.pages(ctx, commit+"/status", func(page []byte) error {
		var combined struct {
			Statuses []struct {
				Context     string `json:"context"`
				State       string `json:"state"`
				Description string `json:"description"`
			} `json:"statuses"`
		}
		if err := json.Unmarshal(page, &combined); err != nil {
			return err
		}
		for _, status := range combined.Statuses {
			checks = append(checks, surfacev1.Check{Name: status.Context, State: statusState(status.State), Summary: status.Description})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return checks, nil
}

func runState(status, conclusion string) surfacev1.CheckState {
	if status != "completed" {
		return surfacev1.CheckStatePending
	}
	switch conclusion {
	case "success":
		return surfacev1.CheckStateSuccess
	case "neutral", "skipped", "stale":
		return surfacev1.CheckStateNeutral
	}
	return surfacev1.CheckStateFailure
}

func statusState(state string) surfacev1.CheckState {
	switch state {
	case "success":
		return surfacev1.CheckStateSuccess
	case "pending":
		return surfacev1.CheckStatePending
	}
	return surfacev1.CheckStateFailure
}
