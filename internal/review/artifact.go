package review

import "time"

// ArtifactVersion is the version of the artifact contract. Publication, merge
// policies and other harnesses build against it: a change that would break
// one of them is a new version, never a silent edit.
const ArtifactVersion = 1

// PersonaUsage is what one persona invocation consumed.
type PersonaUsage struct {
	Persona       string      `json:"persona"`
	Lens          Lens        `json:"lens,omitempty"`
	Partition     PartitionID `json:"partition,omitempty"`
	InputTokens   int         `json:"input_tokens"`
	CachedTokens  int         `json:"cached_tokens"`
	OutputTokens  int         `json:"output_tokens"`
	EstimatedCost float64     `json:"estimated_cost"`
	// DurationMillis keeps the contract free of any language's duration encoding.
	DurationMillis int64 `json:"duration_ms"`
}

// Artifact is the structured record of one review. Everything a review
// publishes derives from it.
type Artifact struct {
	Version int    `json:"version"`
	Change  Change `json:"change"`
	// BaseRevision is the tip of the change's target when the review started.
	// A change cannot rewrite the rules it is reviewed under: repository rules
	// were read there, never from the change.
	BaseRevision Revision       `json:"base_revision"`
	Plan         Plan           `json:"plan"`
	Findings     []Finding      `json:"findings"`
	Lost         []FindingID    `json:"lost,omitempty"`
	Risks        []RiskFlag     `json:"risks,omitempty"`
	Coverage     Coverage       `json:"coverage"`
	Verdict      Verdict        `json:"verdict"`
	Summary      string         `json:"summary"`
	Usage        []PersonaUsage `json:"usage"`
	StartedAt    time.Time      `json:"started_at"`
	FinishedAt   time.Time      `json:"finished_at"`
}
