package review

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStanding_AnyOfTheThreeMovingIsADifferentStanding(t *testing.T) {
	reviewed := Standing{Head: "h1", MergeBase: "m1", Target: "main"}

	assert.Equal(t, reviewed, Standing{Head: "h1", MergeBase: "m1", Target: "main"})
	assert.NotEqual(t, reviewed, Standing{Head: "h2", MergeBase: "m1", Target: "main"})
	assert.NotEqual(t, reviewed, Standing{Head: "h1", MergeBase: "m2", Target: "main"})
	assert.NotEqual(t, reviewed, Standing{Head: "h1", MergeBase: "m1", Target: "release"})
}

func TestArtifact_FindingStatusOnTheWire(t *testing.T) {
	artifact := Artifact{
		Version: ArtifactVersion,
		Findings: []Finding{
			{ID: "open", Lens: LensSecurity, Severity: SeverityBlocking, Anchor: Anchor{Kind: AnchorChange}},
			{ID: "closed", Lens: LensTests, Severity: SeverityAdvisory, Anchor: Anchor{Kind: AnchorChange}, Closure: &Closure{Cause: ClosureFixed}},
			{ID: "waived", Lens: LensSecurity, Severity: SeverityBlocking, Anchor: Anchor{Kind: AnchorChange}, Closure: &Closure{Cause: ClosureAccepted, By: "author"}},
			{ID: "agreed", Lens: LensSecurity, Severity: SeverityBlocking, Anchor: Anchor{Kind: AnchorChange}, Closure: &Closure{Cause: ClosureAccepted, By: "author", Concurs: true}},
			{ID: "resolved", Lens: LensTests, Severity: SeverityAdvisory, Anchor: Anchor{Kind: AnchorChange},
				Closure: &Closure{Cause: ClosureResolvedByPerson, By: "reviewer", At: "3f9a2c1e5b7d9f0a1c3e5b7d9f0a1c3e5b7d9f0a"}},
		},
		Lost: []FindingID{"gone"},
	}

	encoded, err := json.Marshal(artifact)
	require.NoError(t, err)

	var decoded struct {
		Version  int `json:"version"`
		Findings []struct {
			ID      string          `json:"id"`
			Closure json.RawMessage `json:"closure"`
		} `json:"findings"`
		Lost []string `json:"lost"`
	}
	require.NoError(t, json.Unmarshal(encoded, &decoded))

	assert.Equal(t, ArtifactVersion, decoded.Version)
	require.Len(t, decoded.Findings, 5)
	assert.Empty(t, decoded.Findings[0].Closure)
	assert.JSONEq(t, `{"cause":"fixed"}`, string(decoded.Findings[1].Closure))
	assert.JSONEq(t, `{"cause":"accepted","by":"author"}`, string(decoded.Findings[2].Closure))
	assert.JSONEq(t, `{"cause":"accepted","by":"author","concurs":true}`, string(decoded.Findings[3].Closure))
	assert.JSONEq(t, `{"cause":"resolved_by_person","by":"reviewer","at":"3f9a2c1e5b7d9f0a1c3e5b7d9f0a1c3e5b7d9f0a"}`, string(decoded.Findings[4].Closure))
	assert.Equal(t, []string{"gone"}, decoded.Lost)

	var read Artifact
	require.NoError(t, json.Unmarshal(encoded, &read))
	assert.Equal(t, artifact.Findings, read.Findings, "every finding and its closure read back as written")
}

// A finding its Specialist took back stays in the artifact whole, with what
// became of it, apart from the findings that stand (DL-005).
func TestArtifact_ARetractedFindingKeepsItsWholeFindingAndWhatBecameOfIt(t *testing.T) {
	artifact := Artifact{Version: ArtifactVersion, Retracted: []Retracted{
		{Finding: Finding{ID: "p1-correctness-1", Lens: LensCorrectness, Severity: SeverityBlocking, Anchor: Anchor{Kind: AnchorChange}}, ReplacedBy: "p1-correctness-2"},
		{Finding: Finding{ID: "p1-tests-1", Lens: LensTests, Severity: SeverityAdvisory, Anchor: Anchor{Kind: AnchorChange}}, Reason: "the scenario pins it"},
	}}

	encoded, err := json.Marshal(artifact)
	require.NoError(t, err)

	var decoded struct {
		Retracted []json.RawMessage `json:"retracted"`
	}
	require.NoError(t, json.Unmarshal(encoded, &decoded))
	require.Len(t, decoded.Retracted, 2)
	assert.JSONEq(t, `{"id":"p1-correctness-1","lens":"correctness","severity":"blocking","anchor":{"kind":"change"},`+
		`"substance":{"problem":"","impact":"","remedy":""},"replaced_by":"p1-correctness-2"}`, string(decoded.Retracted[0]))
	assert.JSONEq(t, `{"id":"p1-tests-1","lens":"tests","severity":"advisory","anchor":{"kind":"change"},`+
		`"substance":{"problem":"","impact":"","remedy":""},"reason":"the scenario pins it"}`, string(decoded.Retracted[1]))
	var back Artifact
	require.NoError(t, json.Unmarshal(encoded, &back))
	assert.Equal(t, artifact.Retracted, back.Retracted)
}

func TestFinding_AMergeCarriesEachMemberWholeOnTheWire(t *testing.T) {
	merged := Finding{
		ID: "p1-security-1", Lens: LensSecurity, Severity: SeverityBlocking, Anchor: Anchor{Kind: AnchorChange},
		MergedFrom: []Origin{{
			ID: "p1-correctness-1", Lens: LensCorrectness, Severity: SeverityAdvisory,
			Anchor:    Anchor{Kind: AnchorFile, Path: "a.py"},
			Substance: Substance{Problem: "p", Impact: "i", Remedy: "r"},
		}},
	}

	encoded, err := json.Marshal(merged)
	require.NoError(t, err)

	var decoded struct {
		MergedFrom []json.RawMessage `json:"merged_from"`
	}
	require.NoError(t, json.Unmarshal(encoded, &decoded))
	require.Len(t, decoded.MergedFrom, 1)
	assert.JSONEq(t, `{"id":"p1-correctness-1","lens":"correctness","severity":"advisory",`+
		`"anchor":{"kind":"file","path":"a.py"},"substance":{"problem":"p","impact":"i","remedy":"r"}}`, string(decoded.MergedFrom[0]))
}

func TestArtifact_TheActionsEnabledAreOnTheWireAndAbsentWhenNoneWereRecorded(t *testing.T) {
	recorded, err := json.Marshal(Artifact{EnabledActions: &EnabledActions{Acting: true}})
	require.NoError(t, err)
	none, err := json.Marshal(Artifact{})
	require.NoError(t, err)

	var decoded struct {
		EnabledActions json.RawMessage `json:"enabled_actions"`
	}
	require.NoError(t, json.Unmarshal(recorded, &decoded))
	assert.JSONEq(t, `{"acting":true,"request_changes":false}`, string(decoded.EnabledActions))
	assert.NotContains(t, string(none), "enabled_actions", "an artifact that recorded none leaves the field out, so it stays additive")
}

func TestArtifact_FingerprintsAreOnTheWireAndAbsentWhenNoneWereRecorded(t *testing.T) {
	recorded, err := json.Marshal(Artifact{Fingerprints: &Fingerprints{Reviewed: []Revision{"h1", "h2"}, Files: map[string]Fingerprint{"a.py": {Value: "100644 abc", Since: 1}}}})
	require.NoError(t, err)
	none, err := json.Marshal(Artifact{})
	require.NoError(t, err)

	var decoded struct {
		Fingerprints json.RawMessage `json:"fingerprints"`
	}
	require.NoError(t, json.Unmarshal(recorded, &decoded))
	assert.JSONEq(t, `{"reviewed":["h1","h2"],"files":{"a.py":{"fingerprint":"100644 abc","since":1}}}`, string(decoded.Fingerprints))
	assert.NotContains(t, string(none), "fingerprints", "the field is additive")
}

func TestPersonaUsage_AnUnknownCostIsAbsentAndAFreeOneIsZero(t *testing.T) {
	free := 0.0
	unknown, err := json.Marshal(PersonaUsage{Persona: "scout"})
	require.NoError(t, err)
	zero, err := json.Marshal(PersonaUsage{Persona: "scout", EstimatedCost: &free})
	require.NoError(t, err)

	assert.NotContains(t, string(unknown), "estimated_cost")
	assert.Contains(t, string(zero), `"estimated_cost":0`)
}

func TestFinding_WhatItsRechecksAnsweredIsOnTheWireAndAbsentWhenNoneRan(t *testing.T) {
	finding := Finding{ID: "e1", RaisedAt: "h1", MergedFrom: []Origin{{ID: "e1", RaisedAt: "h1"}}, Rechecks: []Recheck{
		{Lens: LensTests, Result: RecheckFixed, Reason: "A test pins it.", Citations: []CodeRef{{Path: "a_test.py", StartLine: 1, EndLine: 2}}, At: "h2"},
		{Lens: LensSecurity, Result: RecheckHolds, At: "h2"},
	}}

	encoded, err := json.Marshal(finding)
	require.NoError(t, err)
	none, err := json.Marshal(Finding{ID: "e1", MergedFrom: []Origin{{ID: "e1"}}})
	require.NoError(t, err)

	var decoded struct {
		RaisedAt string          `json:"raised_at"`
		Rechecks json.RawMessage `json:"rechecks"`
	}
	require.NoError(t, json.Unmarshal(encoded, &decoded))
	assert.Equal(t, "h1", decoded.RaisedAt)
	assert.JSONEq(t, `[{"lens":"tests","result":"fixed","reason":"A test pins it.","citations":[{"path":"a_test.py","start_line":1,"end_line":2}],"at":"h2"},`+
		`{"lens":"security","result":"holds","at":"h2"}]`, string(decoded.Rechecks))
	assert.NotContains(t, string(none), "rechecks", "the fields are additive")
	assert.NotContains(t, string(none), "raised_at")
}
