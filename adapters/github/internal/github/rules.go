package github

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

type TargetRules struct {
	// Only then does a request for changes hold up merging:
	// https://docs.github.com/en/pull-requests/how-tos/review-pull-requests/reviewing-proposed-changes-in-a-pull-request#submitting-your-review
	RequirePullRequest bool
	// Only then does an approval count towards merging. A code owner's review
	// asked for with no number of approvals is not one: GitHub lets only users
	// and teams own code.
	RequireApproval bool
	// Taken to cover the App's own reviews: GitHub names no exception for them.
	AllowDismissing bool
	// What GitHub answered where it does not tell the rulesets, as for a private
	// repository on a free plan. Only classic protection counts then.
	RulesetsRefused string
}

type branchRule struct {
	Type       string `json:"type"`
	Parameters struct {
		Approvals int `json:"required_approving_review_count"`
		Dismissal struct {
			Restricted bool `json:"enabled"`
			Allowed    []struct {
				ID   int64  `json:"id"`
				Type string `json:"type"`
			} `json:"allowed_actors"`
		} `json:"dismissal_restriction"`
	} `json:"parameters"`
}

// GraphQL, because REST shows classic branch protection only to an App that may
// read a repository's administration.
const classicProtection = `query($owner:String!,$name:String!,$number:Int!){repository(owner:$owner,name:$name){pullRequest(number:$number){` +
	`baseRef{refUpdateRule{requiredApprovingReviewCount viewerAllowedToDismissReviews}}}}}`

// Rulesets and classic protection apply together, and the strictest wins:
// https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-rulesets/about-rulesets#about-rule-layering
func (c *Client) TargetRules(ctx context.Context, pr PullRequest) (TargetRules, error) {
	var rules []branchRule
	err := c.pages(ctx, c.repository()+"/rules/branches/"+escapedBranch(pr.Target), collect(&rules))
	var refused *surfacev1.NotPermitted
	if err != nil && !errors.As(err, &refused) {
		return TargetRules{}, err
	}
	var data struct {
		Repository struct {
			PullRequest struct {
				Target struct {
					Classic struct {
						Approvals       *int `json:"requiredApprovingReviewCount"`
						AllowDismissing bool `json:"viewerAllowedToDismissReviews"`
					} `json:"refUpdateRule"`
				} `json:"baseRef"`
			} `json:"pullRequest"`
		} `json:"repository"`
	}
	if err := c.query(ctx, classicProtection, map[string]any{"owner": c.owner, "name": c.name, "number": pr.number}, &data); err != nil {
		return TargetRules{}, err
	}
	classic := data.Repository.PullRequest.Target.Classic
	// The count is 0 also when classic protection requires no pull request, and
	// GitHub tells only administrators which it is.
	target := TargetRules{RequirePullRequest: classic.Approvals != nil, RequireApproval: classic.Approvals != nil && *classic.Approvals > 0,
		AllowDismissing: classic.Approvals == nil || classic.AllowDismissing}
	if refused != nil {
		target.RulesetsRefused = refused.Message
	}
	for _, rule := range rules {
		if rule.Type == "pull_request" {
			target.RequirePullRequest = true
			target.RequireApproval = target.RequireApproval || rule.Parameters.Approvals > 0
			target.AllowDismissing = target.AllowDismissing && c.mayDismiss(rule)
		}
	}
	return target, nil
}

func (c *Client) mayDismiss(rule branchRule) bool {
	if !rule.Parameters.Dismissal.Restricted {
		return true
	}
	for _, actor := range rule.Parameters.Dismissal.Allowed {
		// GitHub does not say whether this id is the installation's or the App's.
		if actor.Type == "IntegrationInstallation" && slices.Contains([]int64{c.installation, c.auth.appID}, actor.ID) {
			return true
		}
	}
	return false
}

func escapedBranch(name string) string {
	segments := strings.Split(name, "/")
	for i, segment := range segments {
		segments[i] = url.PathEscape(segment)
	}
	return strings.Join(segments, "/")
}
