package review

// Revision names one commit of a repository.
type Revision string

// Standing is what a review binds to. A change has moved when any of the
// three differs, so a retarget counts the same as a push. The target's tip is
// deliberately absent: a merge into the target by someone else leaves what is
// examined, head against merge base, unchanged.
type Standing struct {
	Head      Revision `json:"head"`
	MergeBase Revision `json:"merge_base"`
	Target    string   `json:"target"`
}

// Issue is something a change claims to resolve.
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

// Hunk is one contiguous changed region of a file, head against merge base.
type Hunk struct {
	Path     string `json:"path"`
	OldStart int    `json:"old_start"`
	OldLines int    `json:"old_lines"`
	NewStart int    `json:"new_start"`
	NewLines int    `json:"new_lines"`
}

// CodeRef points at code in the repository at the change's head.
type CodeRef struct {
	Path      string `json:"path"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
}
