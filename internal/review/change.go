package review

type Revision string

// The target's tip is deliberately absent: a merge into the target by
// someone else leaves what is examined, head against merge base, unchanged.
type Standing struct {
	Head      Revision `json:"head"`
	MergeBase Revision `json:"merge_base"`
	Target    string   `json:"target"`
}

type Issue struct {
	Reference string `json:"reference"`
	Title     string `json:"title"`
	Body      string `json:"body"`
}

type Change struct {
	Repository  string   `json:"repository"`
	Standing    Standing `json:"standing"`
	Description string   `json:"description"`
	Issues      []Issue  `json:"issues,omitempty"`
}

type Hunk struct {
	Path     string `json:"path"`
	OldPath  string `json:"old_path,omitempty"`
	OldStart int    `json:"old_start"`
	OldLines int    `json:"old_lines"`
	NewStart int    `json:"new_start"`
	NewLines int    `json:"new_lines"`
}

// Side names which tree of a change a line is on. A citation without one is
// on the head, which is what every citation meant before sides existed.
type Side string

const (
	SideHead      Side = "head"
	SideMergeBase Side = "merge_base"
	// The base revision is not a tree of the change but the target's tip as
	// the review started, where the project's notes are read.
	SideBase Side = "base"
)

type CodeRef struct {
	Path      string `json:"path"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
	At        Side   `json:"at,omitempty"`
}
