package scenarios

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/frontend/cli"
	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/integration_test"
	"github.com/one-harsh/panel/internal/review"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const (
	// The repository turns off two lenses and never skips security on its
	// application code; the operator released only one of the two.
	repositoryRules = "version: 1\n" +
		"lenses: {off: [tests, intent_and_scope]}\n" +
		"never_skip:\n  - {paths: [\"app/**\"], lenses: [security]}\n"
	operatorRules = "rules: {lenses: {released: [intent_and_scope]}}\n"

	ruledScoutTask = `<assignment role="scout">
This review's rules:
- It examines with correctness, security and tests; intent_and_scope is turned off, so neither assign nor skip it.
- Never skip security on a partition holding a file matching "app/**": assign it there.
</assignment>`

	// Git lists the branch's files by path: app/orders.py is h1, the marked
	// gen/x_pb2.py h2, proto/x.proto h3 and the test h4.
	skipsSecurityOnApp = `{"intent":"Name the amount, and add message Y.","partitions":[` +
		`{"hunks":["h1","h4"],"questions":["Does total still return the product?"],"lenses":["correctness","tests"],` +
		`"skips":[{"lens":"security","reason":"Arithmetic only."}]},` +
		`{"hunks":["h3"],"questions":["Is Y used?"],"lenses":["correctness"],` +
		`"skips":[{"lens":"security","reason":"A schema only."},{"lens":"tests","reason":"A schema only."}]}],` +
		`"generated":[{"path":"gen/x_pb2.py","decision":"exclude","source":"proto/x.proto"}]}`
	assignsSecurityOnApp = `{"intent":"Name the amount, and add message Y.","partitions":[` +
		`{"hunks":["h1","h4"],"questions":["Does total still return the product?"],"lenses":["correctness","security","tests"],"skips":[]},` +
		`{"hunks":["h3"],"questions":["Is Y used?"],"lenses":["correctness"],` +
		`"skips":[{"lens":"security","reason":"A schema only."},{"lens":"tests","reason":"A schema only."}]}],` +
		`"generated":[{"path":"gen/x_pb2.py","decision":"exclude","source":"proto/x.proto"}]}`
)

func lastToolResult(request inference.Request) string {
	last := request.Messages[len(request.Messages)-1]
	for _, block := range last.Content {
		if block.Kind == inference.BlockToolResult {
			return block.ToolResult.Content
		}
	}
	return ""
}

// The repository's rules, read from its target, change what the review
// examines; what the operator does not admit is kept out of the review and
// said in it, and the operator's own rules come from its settings.
func TestCommand_TheRepositorysRulesShapeTheReviewWithinWhatTheOperatorAdmits(t *testing.T) {
	fixture := featureBranchOff(t, map[string]string{".panel.yaml": repositoryRules})
	settingsPath, _ := operatorSettingsWith(t, operatorRules)
	artifactPath := filepath.Join(t.TempDir(), "review.json")
	s, publication := publishedTo(t)
	m := integration_test.NewModel(t, integration_test.Script{
		Scout: func(turn integration_test.Turn) inference.Response {
			if turn.Number == 1 {
				return integration_test.Call("submit_plan", skipsSecurityOnApp)
			}
			return integration_test.Call("submit_plan", assignsSecurityOnApp)
		},
	})
	t.Chdir(fixture.Dir)
	var stderr bytes.Buffer

	code := cli.RunWith("v1", []string{"review", "--settings", settingsPath, "--artifact", artifactPath}, &bytes.Buffer{}, &stderr,
		wired(m.Provider, s))

	require.Equal(t, 0, code, stderr.String())
	scout := m.Requests(ruledScoutTask)
	require.Len(t, scout, 2, "the Scout is told the rules, and its plan skipping a lens they never skip is refused once")
	assert.Contains(t, lastToolResult(scout[1]), "partition 1 skips security, which the rules never skip on app/orders.py (\"app/**\"): assign it")

	written, err := os.ReadFile(artifactPath)
	require.NoError(t, err)
	var artifact review.Artifact
	require.NoError(t, json.Unmarshal(written, &artifact))
	require.Len(t, artifact.Plan.Partitions, 2)
	assert.Equal(t, []review.Lens{review.LensCorrectness, review.LensSecurity, review.LensTests}, artifact.Plan.Partitions[0].Lenses)
	assert.Empty(t, m.Requests(integration_test.LensTask(review.LensIntentAndScope, "p1")), "a lens the rules turn off examines nothing")
	assert.NotEmpty(t, m.Requests(integration_test.LensTask(review.LensTests, "p1")), "a lens the operator did not release examines as ever")
	assert.Equal(t, []review.RuleNotApplied{{
		File: ".panel.yaml", Rule: "lenses.off: tests",
		Reason: "the operator has not released the tests lens, so it examines every change",
	}}, artifact.RulesNotApplied)
	assert.Equal(t, []surfacev1.RuleNotApplied{{
		File: ".panel.yaml", Rule: "lenses.off: tests",
		Reason: "the operator has not released the tests lens, so it examines every change",
	}}, publication.publication().RulesNotApplied, "what the repository did not get crosses to the terminal")
}

// What Panel cannot read is never taken as absent: rules that cannot be read
// review nothing, and nothing is published.
func TestCommand_RulesThatCannotBeReadReviewNothing(t *testing.T) {
	fixture := featureBranchOff(t, map[string]string{".panel.yaml": "version: 1\nlens: {off: [tests]}\n"})
	settingsPath, _ := operatorSettings(t)
	t.Chdir(fixture.Dir)
	var stderr bytes.Buffer
	launcher, terminal := publishedTo(t)

	code := cli.RunWith("v1", []string{"review", "--settings", settingsPath}, &bytes.Buffer{}, &stderr,
		wired(integration_test.NewModel(t, integration_test.Script{}).Provider, launcher))

	assert.Equal(t, 1, code)
	assert.Empty(t, terminal.published, "nothing is published")
	assert.Contains(t, stderr.String(), ".panel.yaml at the base revision")
	assert.Contains(t, stderr.String(), `field "lens" not found`)
}

// A change cannot rewrite the rules it is reviewed under, so one that leaves
// them unreadable is reviewed under the target's, and blocked, since once
// merged they would fail every review after it.
func TestCommand_AChangeThatLeavesTheRulesUnreadableIsReviewedUnderTheTargetsAndBlocked(t *testing.T) {
	fixture := featureBranchOff(t, map[string]string{".panel.yaml": "version: 1\nexclude: [{paths: [\"gen/**\"]}]\n"})
	fixture.Write(".panel.yaml", "version: 1\nlens: {off: [tests]}\n")
	fixture.Commit("Turn off the tests lens")
	settingsPath, _ := operatorSettings(t)
	artifactPath := filepath.Join(t.TempDir(), "review.json")
	s, publication := publishedTo(t)
	t.Chdir(fixture.Dir)
	var stderr bytes.Buffer

	code := cli.RunWith("v1", []string{"review", "--settings", settingsPath, "--artifact", artifactPath}, &bytes.Buffer{}, &stderr,
		wired(integration_test.NewModel(t, integration_test.Script{}).Provider, s))

	require.Equal(t, 0, code, stderr.String())
	written, err := os.ReadFile(artifactPath)
	require.NoError(t, err)
	var artifact review.Artifact
	require.NoError(t, json.Unmarshal(written, &artifact))
	assert.Equal(t, []review.RiskFlag{
		{Source: review.RiskFromRules, Category: "repository_rules_changed",
			Reason: "the change edits .panel.yaml, which hold this repository's rules; it was reviewed under the rules it replaces, and a person approves it"},
		{Source: review.RiskFromRules, Category: review.RulesUnreadable,
			Reason: ".panel.yaml does not parse at the change's head: line 2: field \"lens\" not found; merged, it would fail every later review of this repository"},
	}, artifact.Risks)
	assert.True(t, slices.ContainsFunc(artifact.Plan.Excluded, func(e review.Exclusion) bool { return e.Hunk.Path == "gen/x_pb2.py" }),
		"the target's rules govern the review")
	assert.Equal(t, review.Verdict{Outcome: review.OutcomeBlocked, Holds: []review.Outcome{review.OutcomeBlocked, review.OutcomeNeedsPerson}}, artifact.Verdict,
		"no blocking finding: the rules block it")
	assert.Empty(t, artifact.Findings, "the model found nothing")
	published := publication.publication()
	require.Len(t, published.Risks, 2)
	unreadable := published.Risks[1]
	assert.Equal(t, ".panel.yaml does not parse at the change's head: line 2: field \"lens\" not found; merged, it would fail every later review of this repository", unreadable.Reason)
	require.NotNil(t, unreadable.Blocks)
	assert.True(t, *unreadable.Blocks, "the terminal is told the rules block it")
}
