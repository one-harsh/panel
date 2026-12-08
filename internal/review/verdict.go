package review

type RiskSource string

const (
	RiskFromRules RiskSource = "rules"
	RiskFromScout RiskSource = "scout"
)

// RiskFlag marks a change as needing a person's approval whatever its
// findings. Only the rules and the Scout raise one, every review works its
// flags out afresh over the whole change, and no persona removes one.
type RiskFlag struct {
	Source   RiskSource `json:"source"`
	Category string     `json:"category,omitempty"`
	Reason   string     `json:"reason"`
}

// Shortfall is where a review fell short: work it planned and did not
// complete, or a claim refused as a finding.
type Shortfall struct {
	Partition PartitionID `json:"partition"`
	Lens      Lens        `json:"lens,omitempty"`
	Hunks     []Hunk      `json:"hunks,omitempty"`
	Reason    string      `json:"reason"`
	// Claim is what a Specialist asserted about code it did not read. Nothing
	// is silently lost: such a claim is never a finding, so it is kept here.
	Claim string `json:"claim,omitempty"`
}

// Coverage lists what a review fell short on. Hunks excluded by rule are
// outside coverage, not short of it, so they never appear here.
type Coverage struct {
	Shortfalls []Shortfall `json:"shortfalls,omitempty"`
}

func (c Coverage) Complete() bool { return len(c.Shortfalls) == 0 }

type Outcome string

// The outcomes, in the order of precedence the Gate applies.
const (
	OutcomeBlocked                  Outcome = "blocked"
	OutcomeNeedsPerson              Outcome = "needs_a_person"
	OutcomeIncomplete               Outcome = "incomplete"
	OutcomeApprovableWithAdvisories Outcome = "approvable_with_advisories"
	OutcomeApprovableClean          Outcome = "approvable_clean"
)

// Verdict is a review's overall outcome. Outcome is the first condition that
// holds; Holds lists every one that holds, in precedence order.
type Verdict struct {
	Outcome Outcome   `json:"outcome"`
	Holds   []Outcome `json:"holds"`
}
