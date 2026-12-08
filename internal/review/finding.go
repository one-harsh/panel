package review

type FindingID string

type Severity string

const (
	// SeverityBlocking stands between the change and approval.
	SeverityBlocking Severity = "blocking"
	SeverityAdvisory Severity = "advisory"
)

// Highest returns the more severe of two severities: a merged finding takes
// the highest severity among those merged, so a merge never softens one.
func Highest(a, b Severity) Severity {
	if a == SeverityBlocking || b == SeverityBlocking {
		return SeverityBlocking
	}
	return SeverityAdvisory
}

type AnchorKind string

const (
	AnchorLines  AnchorKind = "lines"
	AnchorFile   AnchorKind = "file"
	AnchorChange AnchorKind = "change"
)

// Anchor is where a finding attaches: changed lines, a changed file, or the
// change as a whole.
type Anchor struct {
	Kind      AnchorKind `json:"kind"`
	Path      string     `json:"path,omitempty"`
	StartLine int        `json:"start_line,omitempty"`
	EndLine   int        `json:"end_line,omitempty"`
}

type Substance struct {
	Problem  string `json:"problem"`
	Impact   string `json:"impact"`
	Remedy   string `json:"remedy"`
	Proposal string `json:"proposal,omitempty"`
}

type ClosureCause string

const (
	// ClosureFixed: a re-check found the issue no longer holds.
	ClosureFixed ClosureCause = "fixed"
	// ClosureWithdrawn: Panel was persuaded by a factual correction that
	// checked out against the code.
	ClosureWithdrawn ClosureCause = "withdrawn"
	// ClosureAccepted: the author explicitly accepted the risk.
	ClosureAccepted ClosureCause = "accepted"
	// ClosureResolvedByPerson: someone other than the author resolved its thread.
	ClosureResolvedByPerson ClosureCause = "resolved_by_person"
)

// Closure is why a finding stopped being open. A finding closes with exactly
// one cause.
type Closure struct {
	Cause ClosureCause `json:"cause"`
	// By names who accepted the risk or resolved the thread.
	By string `json:"by,omitempty"`
	// Concurs is set only on an acceptance whose reason checked out against
	// the code or the repository's rules. Rules decide the verdict: an accepted
	// blocking finding without it raises a risk flag, so an author's word alone
	// never clears the way to approval.
	Concurs bool `json:"concurs,omitempty"`
}

// Origin is one finding a merged finding was composed from. A merge keeps
// each constituent's identity and lens, so each is re-checked by its own lens.
type Origin struct {
	ID   FindingID `json:"id"`
	Lens Lens      `json:"lens"`
}

type Finding struct {
	ID        FindingID `json:"id"`
	Lens      Lens      `json:"lens"`
	Severity  Severity  `json:"severity"`
	Anchor    Anchor    `json:"anchor"`
	Substance Substance `json:"substance"`
	// Citations is the code the finding rests on, all of which its Specialist
	// read during the review.
	Citations  []CodeRef `json:"citations"`
	MergedFrom []Origin  `json:"merged_from,omitempty"`
	// RecursOf links an issue found again after closing to the earlier finding.
	RecursOf FindingID `json:"recurs_of,omitempty"`
	Closure  *Closure  `json:"closure,omitempty"`
}

func (f Finding) Open() bool { return f.Closure == nil }
