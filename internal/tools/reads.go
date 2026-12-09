package tools

import (
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/one-harsh/panel/internal/review"
)

type span struct{ start, end int }

// Reads is the record of what a persona has read: what its read tools showed
// it, and the material given to it in its opening. A finding may cite only
// what is here. Reads run in parallel, so it is safe for concurrent use.
type Reads struct {
	mu    sync.Mutex
	spans map[string][]span
}

func NewReads() *Reads {
	return &Reads{spans: map[string][]span{}}
}

// A path is read the same however a model spells it: "./a.go" and "/a.go"
// are "a.go".
func CleanPath(name string) string {
	return strings.TrimPrefix(path.Clean("/"+name), "/")
}

func (r *Reads) Mark(refs ...review.CodeRef) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, ref := range refs {
		name := CleanPath(ref.Path)
		spans := append(r.spans[name], span{ref.StartLine, ref.EndLine})
		slices.SortFunc(spans, func(a, b span) int { return a.start - b.start })
		merged := spans[:1]
		for _, next := range spans[1:] {
			last := &merged[len(merged)-1]
			if next.start <= last.end+1 {
				last.end = max(last.end, next.end)
				continue
			}
			merged = append(merged, next)
		}
		r.spans[name] = merged
	}
}

func (r *Reads) Covers(ref review.CodeRef) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, read := range r.spans[CleanPath(ref.Path)] {
		if read.start <= ref.StartLine && ref.EndLine <= read.end {
			return true
		}
	}
	return false
}
