package scenarios

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/integration_test"
	"github.com/one-harsh/panel/internal/review"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// A review against an adapter declaring every action, published on the host;
// what the artifact records and what the adapter was told to do.
func actedOn(t *testing.T, onMain map[string]string, operator string, provider func(t *testing.T) inference.Provider) (review.Artifact, map[string]any) {
	t.Helper()
	_, settingsPath, change := onTheHostWith(t, onMain, operator)
	h := hostAnswering(t, map[string]answer{
		surfacev1.MethodInitialize:  result(declaringEverything),
		surfacev1.MethodReadChange:  readChange(change),
		surfacev1.MethodStillStands: stands(change),
		surfacev1.MethodPublish:     result(`{"threads":[]}`),
	})
	artifactPath := filepath.Join(t.TempDir(), "review.json")

	code, _, stderr := reviewOnHost(t, settingsPath, provider(t), h, "--artifact", artifactPath)

	require.Equal(t, 0, code, stderr)
	var artifact review.Artifact
	require.NoError(t, json.Unmarshal([]byte(read(t, filepath.Dir(artifactPath), "review.json")), &artifact))
	require.Len(t, h.sent("publish"), 1)
	return artifact, h.sent("publish")[0]
}

// The blocking finding the orders script raises.
func blocking(t *testing.T) inference.Provider { return answering(t) }

// Nothing found and nothing needing a person.
func clean(t *testing.T) inference.Provider {
	return integration_test.NewModel(t, integration_test.Script{}).Provider
}

func actions(requestChanges string, approve bool, check string) map[string]any {
	return map[string]any{"request_changes": requestChanges, "approve": approve, "check": check}
}

func publishedRulesNotApplied(publish map[string]any) []any {
	return publish["review"].(map[string]any)["rules_not_applied"].([]any)
}

// Where the operator turns acting on, Panel approves an approvable change and
// fails the check on a blocked one, and requests changes on it by default.
func TestActing_AConfiguredRepositoryActingOnApprovesWhatIsApprovableAndFailsWhatIsBlocked(t *testing.T) {
	const operator = "repositories:\n  acme/shop: {acting: on}\n"
	for name, tc := range map[string]struct {
		provider func(t *testing.T) inference.Provider
		outcome  review.Outcome
		want     map[string]any
	}{
		"approvable": {clean, review.OutcomeApprovableClean, actions("withdraw", true, "success")},
		"blocked":    {blocking, review.OutcomeBlocked, actions("set", false, "failure")},
	} {
		t.Run(name, func(t *testing.T) {
			artifact, publish := actedOn(t, nil, operator, tc.provider)

			assert.Equal(t, tc.outcome, artifact.Verdict.Outcome)
			assert.Equal(t, &review.EnabledActions{Acting: true, RequestChanges: true}, artifact.EnabledActions)
			assert.Equal(t, tc.want, publish["actions"])
		})
	}
}

// A code host does not tell repositories apart by case, so a repository the
// operator spelled another way is still the one configured, never a guest.
func TestActing_ARepositorySpelledInAnotherCaseIsTheOneConfigured(t *testing.T) {
	artifact, publish := actedOn(t, nil, "repositories:\n  Acme/Shop: {acting: off}\nguests: {acting: on}\n", clean)

	assert.Equal(t, review.OutcomeApprovableClean, artifact.Verdict.Outcome)
	assert.Equal(t, &review.EnabledActions{RequestChanges: true}, artifact.EnabledActions)
	assert.Equal(t, actions("withdraw", false, "none"), publish["actions"], "a guest would have been approved")
}

// A guest is acted on not at all by default, not even by requesting changes,
// and what its rules ask of that is said rather than dropped.
func TestActing_AGuestActsOnNothingAndItsAskIsListedAsNotApplied(t *testing.T) {
	onMain := map[string]string{".panel.yaml": "version: 1\nacting: on\nrequest_changes: true\n"}

	artifact, publish := actedOn(t, onMain, "repositories:\n  acme/docs: {acting: on}\n", blocking)

	assert.Equal(t, review.OutcomeBlocked, artifact.Verdict.Outcome)
	assert.Equal(t, &review.EnabledActions{}, artifact.EnabledActions)
	assert.Equal(t, actions("withdraw", false, "none"), publish["actions"], "the verdict is stated, and no request of Panel's is left standing")
	assert.Equal(t, []review.RuleNotApplied{
		{File: ".panel.yaml", Rule: "acting: on", Reason: "the operator has not let guests decide whether Panel acts on a review's verdict"},
		{File: ".panel.yaml", Rule: "request_changes: true", Reason: "the operator has not let guests decide whether Panel requests changes"},
	}, artifact.RulesNotApplied)
	assert.Equal(t, []any{
		map[string]any{"file": ".panel.yaml", "rule": "acting: on", "reason": "the operator has not let guests decide whether Panel acts on a review's verdict"},
		map[string]any{"file": ".panel.yaml", "rule": "request_changes: true", "reason": "the operator has not let guests decide whether Panel requests changes"},
	}, publishedRulesNotApplied(publish))
}

// Where the operator lets the repository decide, its rules at the target do.
func TestActing_ARepositoryTheOperatorLetsDecideActsAsItsRulesSay(t *testing.T) {
	const operator = "repositories:\n  acme/shop: {acting: repository}\n"
	for name, tc := range map[string]struct {
		rules    string
		provider func(t *testing.T) inference.Provider
		enabled  review.EnabledActions
		want     map[string]any
	}{
		"its rules say nothing": {"", clean, review.EnabledActions{RequestChanges: true}, actions("withdraw", false, "none")},
		"acting on, approvable": {"version: 1\nacting: on\n", clean, review.EnabledActions{Acting: true, RequestChanges: true},
			actions("withdraw", true, "success")},
		"acting off, approvable": {"version: 1\nacting: off\n", clean, review.EnabledActions{RequestChanges: true}, actions("withdraw", false, "none")},
		"acting on, requesting changes off, blocked": {"version: 1\nacting: on\nrequest_changes: false\n", blocking,
			review.EnabledActions{Acting: true}, actions("withdraw", false, "failure")},
	} {
		t.Run(name, func(t *testing.T) {
			var onMain map[string]string
			if tc.rules != "" {
				onMain = map[string]string{".panel.yaml": tc.rules}
			}

			artifact, publish := actedOn(t, onMain, operator, tc.provider)

			assert.Equal(t, &tc.enabled, artifact.EnabledActions)
			assert.Empty(t, artifact.RulesNotApplied)
			assert.Equal(t, tc.want, publish["actions"])
		})
	}
}

// Only a blocked verdict keeps Panel's request standing: once the blocker is
// fixed, a change left needing a person has it withdrawn.
func TestActing_ABlockedChangeThatNextNeedsAPersonHasItsRequestWithdrawn(t *testing.T) {
	fixture, settingsPath, _ := onTheHostWith(t, nil, "repositories:\n  acme/shop: {acting: off}\n")
	record := result(`{}`)
	reviewed := func(script integration_test.Script) (review.Artifact, map[string]any) {
		change := changeOn(fixture)
		h := hostAnswering(t, map[string]answer{
			surfacev1.MethodInitialize:  result(`{"version":"1.0-draft","capabilities":{"record":true,"actions":{"request_changes":true}}}`),
			surfacev1.MethodReadChange:  readChange(change),
			surfacev1.MethodReadRecord:  record,
			surfacev1.MethodStillStands: stands(change),
			surfacev1.MethodPublish:     result(`{"threads":[]}`),
		})
		path := filepath.Join(t.TempDir(), "review.json")
		code, _, stderr := reviewOnHost(t, settingsPath, integration_test.NewModel(t, script).Provider, h, "--artifact", path)
		require.Equal(t, 0, code, stderr)
		require.Len(t, h.sent("publish"), 1)
		publish := h.sent("publish")[0]
		record = kept(publish["record"].(string))
		return writtenArtifact(t, path), publish
	}

	first, publish := reviewed(integration_test.Script{Lens: func(lens review.Lens, _ review.PartitionID, _ integration_test.Turn) inference.Response {
		if lens == review.LensCorrectness {
			return found("blocking", "app/orders.py", 1, 3)
		}
		return integration_test.Call("finish", `{}`)
	}})
	require.Equal(t, review.OutcomeBlocked, first.Verdict.Outcome)
	assert.Equal(t, actions("set", false, "none"), publish["actions"])

	fixture.Write("app/orders.py", "def total(price, quantity):\n    amount = round(price * quantity, 2)\n    return amount\n")
	fixture.Commit("Round the amount")
	second, publish := reviewed(integration_test.Script{
		Recheck: func(_ review.Lens, turn integration_test.Turn) inference.Response {
			return findsFixed(first.Findings[0])(turn)
		},
		Risks: []integration_test.Risk{{Does: "Changes what buyers pay.", Kind: "allows", Citations: []review.CodeRef{{Path: "app/orders.py", StartLine: 2, EndLine: 2}}}},
	})
	assert.Equal(t, review.Verdict{Outcome: review.OutcomeNeedsPerson, Holds: []review.Outcome{review.OutcomeNeedsPerson}}, second.Verdict)
	assert.Equal(t, "needs_a_person", publish["review"].(map[string]any)["verdict"].(map[string]any)["outcome"])
	assert.Equal(t, actions("withdraw", false, "none"), publish["actions"])
}
