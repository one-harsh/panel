package review

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A review binds to head, merge base and target together: a retarget is a
// change that moved, the same as a push.
func TestStanding_AnyOfTheThreeMovingIsADifferentStanding(t *testing.T) {
	reviewed := Standing{Head: "h1", MergeBase: "m1", Target: "main"}

	assert.Equal(t, reviewed, Standing{Head: "h1", MergeBase: "m1", Target: "main"})
	assert.NotEqual(t, reviewed, Standing{Head: "h2", MergeBase: "m1", Target: "main"})
	assert.NotEqual(t, reviewed, Standing{Head: "h1", MergeBase: "m2", Target: "main"})
	assert.NotEqual(t, reviewed, Standing{Head: "h1", MergeBase: "m1", Target: "release"})
}

// The artifact is a contract: an open finding carries no closure, and a
// closed one carries its cause.
func TestArtifact_FindingStatusOnTheWire(t *testing.T) {
	artifact := Artifact{
		Version: ArtifactVersion,
		Findings: []Finding{
			{ID: "open", Lens: LensSecurity, Severity: SeverityBlocking, Anchor: Anchor{Kind: AnchorChange}},
			{ID: "closed", Lens: LensTests, Severity: SeverityAdvisory, Anchor: Anchor{Kind: AnchorChange}, Closure: &Closure{Cause: ClosureFixed}},
			{ID: "waived", Lens: LensSecurity, Severity: SeverityBlocking, Anchor: Anchor{Kind: AnchorChange}, Closure: &Closure{Cause: ClosureAccepted, By: "author"}},
			{ID: "agreed", Lens: LensSecurity, Severity: SeverityBlocking, Anchor: Anchor{Kind: AnchorChange}, Closure: &Closure{Cause: ClosureAccepted, By: "author", Concurs: true}},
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
	require.Len(t, decoded.Findings, 4)
	assert.Empty(t, decoded.Findings[0].Closure)
	assert.JSONEq(t, `{"cause":"fixed"}`, string(decoded.Findings[1].Closure))
	assert.JSONEq(t, `{"cause":"accepted","by":"author"}`, string(decoded.Findings[2].Closure))
	assert.JSONEq(t, `{"cause":"accepted","by":"author","concurs":true}`, string(decoded.Findings[3].Closure))
	assert.Equal(t, []string{"gone"}, decoded.Lost)
}
