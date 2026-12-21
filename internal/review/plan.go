package review

type PartitionID string

type Lens string

const (
	LensCorrectness    Lens = "correctness"
	LensSecurity       Lens = "security"
	LensIntentAndScope Lens = "intent_and_scope"
	LensTests          Lens = "tests"
)

type Scope string

const (
	ScopeDelta Scope = "delta"
	ScopeWhole Scope = "whole"
)

type Assessment struct {
	Connections string `json:"connections"`
	// Shared inputs, never reasoning: what to examine is posed as questions,
	// never as a conclusion about correctness or safety.
	Questions []string `json:"questions"`
}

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

type Exclusion struct {
	Hunk   Hunk   `json:"hunk"`
	Reason string `json:"reason"`
	// Left out by a rule alone, the file carrying no generated mark.
	Unmarked bool `json:"unmarked,omitempty"`
}

type Plan struct {
	Intent      string      `json:"intent"`
	Product     string      `json:"product,omitempty"`
	Scope       Scope       `json:"scope"`
	ScopeReason string      `json:"scope_reason,omitempty"`
	Partitions  []Partition `json:"partitions"`
	Excluded    []Exclusion `json:"excluded,omitempty"`
	// Nothing is silently lost: a delta scope runs from the head of the last
	// complete review, and every hunk it leaves out was examined there and is
	// unchanged since.
	Since           Revision `json:"since,omitempty"`
	ExaminedEarlier []Hunk   `json:"examined_earlier,omitempty"`
}

type RuleNotApplied struct {
	File   string `json:"file"`
	Rule   string `json:"rule"`
	Reason string `json:"reason"`
}
