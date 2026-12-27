package github

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const releaseRules = "/repos/acme/shop/rules/branches/release/v 1"

var toRelease = PullRequest{number: 42, Target: "release/v 1"}

func TestTargetRules_AreTheStrictestOfEveryRulesetAndClassicProtection(t *testing.T) {
	restricted := func(actors string) string {
		return `{"type":"pull_request","parameters":{"dismissal_restriction":{"enabled":true,"allowed_actors":[` + actors + `]}}}`
	}
	const (
		open      = `{"type":"pull_request","parameters":{"required_approving_review_count":0}}`
		one       = `{"type":"pull_request","parameters":{"required_approving_review_count":1}}`
		owners    = `{"type":"pull_request","parameters":{"required_approving_review_count":0,"require_code_owner_review":true}}`
		unlimited = `{"type":"pull_request","parameters":{"dismissal_restriction":{"enabled":false}}}`
		others    = `{"id":7,"type":"Team"},{"id":8,"type":"IntegrationInstallation"}`
	)
	for name, tc := range map[string]struct {
		rulesets, classic string
		want              TargetRules
	}{
		"nothing":                          {``, `null`, TargetRules{AllowDismissing: true}},
		"a ruleset about something else":   {`{"type":"deletion"}`, `null`, TargetRules{AllowDismissing: true}},
		"a ruleset":                        {open, `null`, TargetRules{RequirePullRequest: true, AllowDismissing: true}},
		"a ruleset asking for an approval": {open + "," + one, `null`, TargetRules{RequirePullRequest: true, RequireApproval: true, AllowDismissing: true}},
		"a ruleset asking for a code owner's review alone": {owners, `null`, TargetRules{RequirePullRequest: true, AllowDismissing: true}},
		"a ruleset, its restriction off":                   {unlimited, `null`, TargetRules{RequirePullRequest: true, AllowDismissing: true}},
		"a ruleset naming the installation":                {restricted(others + `,{"id":7,"type":"IntegrationInstallation"}`), `null`, TargetRules{RequirePullRequest: true, AllowDismissing: true}},
		"a ruleset naming the App":                         {restricted(`{"id":42,"type":"IntegrationInstallation"}`), `null`, TargetRules{RequirePullRequest: true, AllowDismissing: true}},
		"a ruleset naming others":                          {restricted(others), `null`, TargetRules{RequirePullRequest: true}},
		"one ruleset of two restricted":                    {restricted("") + "," + open, `null`, TargetRules{RequirePullRequest: true}},
		"classic protection": {``, `{"requiredApprovingReviewCount":0,"viewerAllowedToDismissReviews":true}`,
			TargetRules{RequirePullRequest: true, AllowDismissing: true}},
		"classic protection, restricted": {open, `{"requiredApprovingReviewCount":1,"viewerAllowedToDismissReviews":false}`,
			TargetRules{RequirePullRequest: true, RequireApproval: true}},
		"classic protection requiring no pull request": {open, `{"requiredApprovingReviewCount":null,"viewerAllowedToDismissReviews":false}`,
			TargetRules{RequirePullRequest: true, AllowDismissing: true}},
	} {
		t.Run(name, func(t *testing.T) {
			f := opened(t)
			f.client.installation = 7
			f.on(http.MethodGet, releaseRules, 200, `[`+tc.rulesets+`]`, nil)
			f.on(http.MethodPost, "/graphql", 200, `{"data":{"repository":{"pullRequest":{"baseRef":{"refUpdateRule":`+tc.classic+`}}}}}`, nil)

			got, err := f.client.TargetRules(context.Background(), toRelease)

			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestTargetRules_EitherReadThatFailsIsAnErrorNeverTakenAsNoRules(t *testing.T) {
	f := opened(t)
	f.on(http.MethodGet, releaseRules, 502, ``, nil)
	_, err := f.client.TargetRules(context.Background(), toRelease)
	assert.True(t, surfacev1.Retryable(err))

	f = opened(t)
	f.on(http.MethodGet, releaseRules, 200, `[]`, nil)
	f.on(http.MethodPost, "/graphql", 200, `{"data":null,"errors":[{"message":"Resource not accessible by integration"}]}`, nil)
	_, err = f.client.TargetRules(context.Background(), toRelease)
	assert.ErrorContains(t, err, "Resource not accessible by integration")
}

func TestTargetRules_ARepositoryWhosePlanHasNoRulesetsIsReadAllTheSame(t *testing.T) {
	f := opened(t)
	f.on(http.MethodGet, releaseRules, 403, `{"message":"Upgrade to GitHub Pro or make this repository public to enable this feature."}`, nil)
	f.on(http.MethodPost, "/graphql", 200, `{"data":{"repository":{"pullRequest":{"baseRef":{"refUpdateRule":null}}}}}`, nil)

	got, err := f.client.TargetRules(context.Background(), toRelease)

	require.NoError(t, err)
	assert.Contains(t, got.RulesetsRefused, "403 Forbidden: Upgrade to GitHub Pro")
	got.RulesetsRefused = ""
	assert.Equal(t, TargetRules{AllowDismissing: true}, got)
}
