package review

type PartitionID string

// Lens is the single angle a Specialist examines a partition through.
// Operators and repositories may add lenses beyond the built-in four.
type Lens string

const (
	LensCorrectness    Lens = "correctness"
	LensSecurity       Lens = "security"
	LensIntentAndScope Lens = "intent_and_scope"
	LensTests          Lens = "tests"
)

type Scope string

const (
	// ScopeDelta covers the change since the last reviewed revision.
	ScopeDelta Scope = "delta"
	ScopeWhole Scope = "whole"
)

// Assessment is what the Scout hands the Specialists about a partition.
// Shared inputs, never reasoning: it carries how the change connects and what
// to examine as questions, and never a conclusion about correctness or safety.
type Assessment struct {
	Connections string   `json:"connections"`
	Questions   []string `json:"questions"`
}

// LensSkip records why a mandatory lens does not examine a partition.
// Nothing is silently lost: a mandatory lens that does not run is listed.
type LensSkip struct {
	Lens   Lens   `json:"lens"`
	Reason string `json:"reason"`
}

type Partition struct {
	ID          PartitionID `json:"id"`
	Hunks       []Hunk      `json:"hunks"`
	Orientation []CodeRef   `json:"orientation,omitempty"`
	Assessment  Assessment  `json:"assessment"`
	Lenses      []Lens      `json:"lenses"`
	Skips       []LensSkip  `json:"skips,omitempty"`
}

// Exclusion is a changed hunk the rules keep out of a review.
type Exclusion struct {
	Hunk   Hunk   `json:"hunk"`
	Reason string `json:"reason"`
}

type Plan struct {
	Intent      string      `json:"intent"`
	Scope       Scope       `json:"scope"`
	ScopeReason string      `json:"scope_reason,omitempty"`
	Partitions  []Partition `json:"partitions"`
	Excluded    []Exclusion `json:"excluded,omitempty"`
}
