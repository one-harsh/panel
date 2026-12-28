package review

import (
	"encoding/json"
	"time"
)

// Publication, merge policies and other harnesses build against this version:
// a change that would break one of them is a new version, never a silent edit.
const ArtifactVersion = 1

type PersonaUsage struct {
	Persona          string      `json:"persona"`
	Lens             Lens        `json:"lens,omitempty"`
	Partition        PartitionID `json:"partition,omitempty"`
	InputTokens      int         `json:"input_tokens"`
	CachedTokens     int         `json:"cached_tokens"`
	CacheWriteTokens int         `json:"cache_write_tokens"`
	OutputTokens     int         `json:"output_tokens"`
	// Absent without the operator's prices, so an unknown cost never reads
	// as free.
	EstimatedCost *float64 `json:"estimated_cost,omitempty"`
	// Milliseconds keep the contract free of any language's duration encoding.
	DurationMillis int64 `json:"duration_ms"`
}

type EnabledActions struct {
	// Approving an approvable change and failing the check on a blocked one.
	Acting         bool `json:"acting"`
	RequestChanges bool `json:"request_changes"`
}

// A force-push can leave an earlier review's head out of the checkout, so files
// are compared with it by these. Files holds one entry for each file, however
// many reviews there were: those the change touches, those an open finding rests
// on, and those an earlier record held while a finding from then is still open.
type Fingerprints struct {
	// The heads an open finding was found at, oldest first, then this review's.
	Reviewed []Revision             `json:"reviewed"`
	Files    map[string]Fingerprint `json:"files"`
}

type Fingerprint struct {
	// Of the file's contents and mode; empty when the head lacks the file.
	Value string `json:"fingerprint"`
	// The index in Reviewed of the first head known to have it, unchanged at
	// every one after.
	Since int `json:"since"`
}

type Artifact struct {
	Version int    `json:"version"`
	Change  Change `json:"change"`
	// A change cannot rewrite the rules it is reviewed under: repository rules
	// were read here, at the target's tip when the review started.
	BaseRevision Revision    `json:"base_revision"`
	Plan         Plan        `json:"plan"`
	Findings     []Finding   `json:"findings"`
	Retracted    []Retracted `json:"retracted,omitempty"`
	Risks        []RiskFlag  `json:"risks,omitempty"`
	// Every risk the Scout raised that has closed, at this review or before it.
	ClosedRisks []ClosedRisk `json:"closed_risks,omitempty"`
	// Those turned on, whether or not one examined anything, so the next review
	// sees one turned on since. An artifact recorded before these were holds none.
	Lenses []Lens `json:"lenses,omitempty"`
	// A repository never loosens a mandatory rule, and what it asked for and
	// did not get is said rather than dropped in silence.
	RulesNotApplied []RuleNotApplied `json:"rules_not_applied,omitempty"`
	// Rules decide the verdict, and these what Panel may do about it, so a
	// review publishes its actions from its artifact alone. An artifact
	// recorded before they were holds none, and nothing is enabled for it.
	EnabledActions *EnabledActions `json:"enabled_actions,omitempty"`
	Coverage       Coverage        `json:"coverage"`
	Verdict        Verdict         `json:"verdict"`
	Summary        string          `json:"summary"`
	Usage          []PersonaUsage  `json:"usage"`
	Currency       string          `json:"currency,omitempty"`
	// An artifact recorded before these were holds none.
	Fingerprints *Fingerprints `json:"fingerprints,omitempty"`
	StartedAt    time.Time     `json:"started_at"`
	FinishedAt   time.Time     `json:"finished_at"`
}

// One encoding, so what a caller keeps and what a surface keeps are the same.
func (a Artifact) Encoded() ([]byte, error) {
	encoded, err := json.MarshalIndent(a, "", "  ")
	return append(encoded, '\n'), err
}
