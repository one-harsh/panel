package review

type FindingID string

type Severity string

const (
	SeverityBlocking Severity = "blocking"
	SeverityAdvisory Severity = "advisory"
)

type AnchorKind string

const (
	AnchorLines  AnchorKind = "lines"
	AnchorFile   AnchorKind = "file"
	AnchorChange AnchorKind = "change"
)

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
	ClosureFixed            ClosureCause = "fixed"
	ClosureWithdrawn        ClosureCause = "withdrawn"
	ClosureAccepted         ClosureCause = "accepted"
	ClosureResolvedByPerson ClosureCause = "resolved_by_person"
)

type Closure struct {
	Cause ClosureCause `json:"cause"`
	By    string       `json:"by,omitempty"`
	// Rules decide the verdict: an accepted blocking finding without Panel's
	// concurrence raises a risk flag, so an author's word alone never clears the
	// way to approval.
	Concurs bool `json:"concurs,omitempty"`
	// After a closure other than fixed, an issue is raised again only for what
	// changed since, so the head the closure counted at is kept with it.
	At Revision `json:"at,omitempty"`
	// The head of the last review that found the issue again and left it closed.
	FoundAgain Revision `json:"found_again,omitempty"`
}

// A merge keeps each member whole: every lens that raised a finding re-checks
// it, and the lead's wording never stands in for what another lens said.
type Origin struct {
	ID        FindingID `json:"id"`
	Lens      Lens      `json:"lens"`
	Severity  Severity  `json:"severity"`
	Anchor    Anchor    `json:"anchor"`
	Substance Substance `json:"substance"`
	RaisedAt  Revision  `json:"raised_at,omitempty"`
	PlacedAt  Revision  `json:"placed_at,omitempty"`
}

type RecheckResult string

const (
	RecheckHolds     RecheckResult = "holds"
	RecheckFixed     RecheckResult = "fixed"
	RecheckWithdrawn RecheckResult = "withdrawn"
	RecheckAccepted  RecheckResult = "accepted"
)

// A finding closes as fixed or withdrawn only when every lens that raised it
// says so, so each lens's last answer is kept with the head it was given at.
type Recheck struct {
	Lens      Lens          `json:"lens"`
	Result    RecheckResult `json:"result"`
	Reason    string        `json:"reason,omitempty"`
	Citations []CodeRef     `json:"citations,omitempty"`
	Gone      string        `json:"gone,omitempty"`
	// Only with accepted: the author's reason checks out.
	Concurs bool     `json:"concurs,omitempty"`
	At      Revision `json:"at"`
}

// What a person replied on a finding's thread, or said on the change itself.
type Reply struct {
	By       string
	ByAuthor bool
	Body     string
	// Panel's, where the message was a question Panel answered.
	Answer string
}

type MessageAnswer struct {
	Text      string
	Citations []CodeRef
	// Problems no review has reported, for the next one to check.
	Reported []Finding
	// The question calls for another review.
	MayChangeVerdict bool
	// No review of the change had finished.
	Unreviewed bool
}

// A first review has no earlier one to check a reported problem after.
func (a MessageAnswer) ReviewFollows() bool {
	return a.MayChangeVerdict || len(a.Reported) > 0 && !a.Unreviewed
}

type QuoteSource string

const (
	QuoteDescription QuoteSource = "description"
	QuoteIssue       QuoteSource = "issue"
)

// For a problem no code shows, such as a promise the change does not keep or
// an attempt to steer the review.
type Quote struct {
	Source    QuoteSource `json:"source"`
	Reference string      `json:"reference,omitempty"`
	Text      string      `json:"text"`
}

type Finding struct {
	ID         FindingID `json:"id"`
	Lens       Lens      `json:"lens"`
	Severity   Severity  `json:"severity"`
	Anchor     Anchor    `json:"anchor"`
	Substance  Substance `json:"substance"`
	Citations  []CodeRef `json:"citations,omitempty"`
	Quotes     []Quote   `json:"quotes,omitempty"`
	MergedFrom []Origin  `json:"merged_from,omitempty"`
	RecursOf   FindingID `json:"recurs_of,omitempty"`
	RemainsOf  FindingID `json:"remains_of,omitempty"`
	// Used to check that code changed before a finding is closed as fixed.
	// Empty in older artifacts.
	RaisedAt Revision `json:"raised_at,omitempty"`
	// The last head git followed the anchor to; RaisedAt when empty.
	PlacedAt Revision `json:"placed_at,omitempty"`
	// Set only by the review that followed it to another file.
	MovedFrom *Anchor   `json:"moved_from,omitempty"`
	Rechecks  []Recheck `json:"rechecks,omitempty"`
	Closure   *Closure  `json:"closure,omitempty"`
	// Set only by the review that found it still holding after its author
	// resolved its thread.
	Reopen bool `json:"reopen,omitempty"`
	// Set only by the review that answers a new reply on its thread.
	Answer *Answer `json:"answer,omitempty"`
}

// What a Specialist took back before it first finished: kept, so a finding
// replaced at a lower severity, or retracted under the sway of the material,
// is never silently lost, and never published, since what stands is what it
// raised (DL-005).
type Retracted struct {
	Finding
	ReplacedBy FindingID `json:"replaced_by,omitempty"`
	Reason     string    `json:"reason,omitempty"`
}

// The first lines cited at the head, or the change as a whole where none are.
func AnchorOn(citations []CodeRef) Anchor {
	for _, cited := range citations {
		if cited.At == "" {
			return Anchor{Kind: AnchorLines, Path: cited.Path, StartLine: cited.StartLine, EndLine: cited.EndLine}
		}
	}
	return Anchor{Kind: AnchorChange}
}
