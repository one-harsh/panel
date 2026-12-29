package review

type RiskSource string

const (
	RiskFromRules RiskSource = "rules"
	RiskFromScout RiskSource = "scout"
)

// Rules decide the verdict: rules the change leaves unreadable block it, as a
// blocking finding does, since merged they would fail every later review.
const RulesUnreadable = "repository_rules_unreadable"

type RiskID string

type RiskFlag struct {
	// Only a risk the Scout raised has an id, since only it gets a thread.
	ID       RiskID     `json:"id,omitempty"`
	Source   RiskSource `json:"source"`
	Category string     `json:"category,omitempty"`
	Reason   string     `json:"reason"`
	// The changed lines a risk the Scout raised concerns: it stands at the next
	// review while they are unchanged.
	Citations []CodeRef `json:"citations,omitempty"`
	Finding   FindingID `json:"finding,omitempty"`
	// The settled risk this one raises again, once its lines changed.
	RecursOf RiskID `json:"recurs_of,omitempty"`
	// The head the Scout last raised it at: carried since, it stands on lines
	// unchanged since then.
	RaisedAt Revision   `json:"raised_at,omitempty"`
	Reopen   RiskReopen `json:"reopen,omitempty"`
	// Set only at the review that answers a new reply on its thread.
	Answer *RiskAnswer `json:"answer,omitempty"`
}

type RiskAnswer struct {
	// Panel's own name for the reply, never the host's.
	To     string `json:"to"`
	Reason string `json:"reason"`
}

// Why a risk whose thread only the change's author resolved still stands.
type RiskReopen string

const (
	RiskReopenUnchanged   RiskReopen = "unchanged"
	RiskReopenRaisedAgain RiskReopen = "raised_again"
)

type RiskClosureCause string

const (
	RiskNoLongerStands   RiskClosureCause = "no_longer_stands"
	RiskResolvedByPerson RiskClosureCause = "resolved_by_person"
	RiskWithdrawn        RiskClosureCause = "withdrawn"
)

// A closed risk raises no flag, so it is kept apart from those that do.
type ClosedRisk struct {
	Risk  RiskFlag         `json:"risk"`
	Cause RiskClosureCause `json:"cause"`
	By    string           `json:"by,omitempty"`
	// Why the Scout withdrew it, and the lines that show it.
	Reason    string    `json:"reason,omitempty"`
	Citations []CodeRef `json:"citations,omitempty"`
	At        Revision  `json:"at"`
}

type Shortfall struct {
	Partition PartitionID `json:"partition"`
	Lens      Lens        `json:"lens,omitempty"`
	Hunks     []Hunk      `json:"hunks,omitempty"`
	Reason    string      `json:"reason"`
	// Nothing is silently lost: a claim about code its Specialist did not read
	// is never a finding, so it is kept here.
	Claim string `json:"claim,omitempty"`
}

// Hunks excluded by rule are outside coverage, not short of it, so they
// never appear here.
type Coverage struct {
	Shortfalls []Shortfall `json:"shortfalls,omitempty"`
}

type Outcome string

const (
	OutcomeBlocked                  Outcome = "blocked"
	OutcomeNeedsPerson              Outcome = "needs_a_person"
	OutcomeIncomplete               Outcome = "incomplete"
	OutcomeApprovableWithAdvisories Outcome = "approvable_with_advisories"
	OutcomeApprovableClean          Outcome = "approvable_clean"
)

type Verdict struct {
	Outcome Outcome   `json:"outcome"`
	Holds   []Outcome `json:"holds"`
}
