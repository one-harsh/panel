package tools

import (
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/one-harsh/panel/internal/review"
)

type span struct{ start, end int }

// Line 40 at the merge base is not line 40 at the head, so what was read is
// kept apart by side.
type file struct {
	at   review.Side
	name string
}

// Reads is the record of what a persona has read: what its read tools showed
// it, and the material given to it in its opening. A finding may cite only
// what is here. Reads run in parallel, so it is safe for concurrent use.
type Reads struct {
	mu    sync.Mutex
	spans map[file][]span
}

func NewReads() *Reads {
	return &Reads{spans: map[file][]span{}}
}

// A path is read the same however a model spells it: "./a.go" and "/a.go"
// are "a.go".
func CleanPath(name string) string {
	return strings.TrimPrefix(path.Clean("/"+name), "/")
}

func fileOf(ref review.CodeRef) file {
	at := ref.At
	if at == "" {
		at = review.SideHead
	}
	return file{at: at, name: CleanPath(ref.Path)}
}

func (r *Reads) Mark(refs ...review.CodeRef) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, ref := range refs {
		read := fileOf(ref)
		spans := append(r.spans[read], span{ref.StartLine, ref.EndLine})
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
		r.spans[read] = merged
	}
}

func (r *Reads) Covers(ref review.CodeRef) bool {
	return len(r.Missing(ref)) == 0
}

func (r *Reads) Missing(ref review.CodeRef) []review.CodeRef {
	r.mu.Lock()
	defer r.mu.Unlock()
	var missing []review.CodeRef
	gap := func(start, end int) {
		if start <= end {
			missing = append(missing, review.CodeRef{Path: CleanPath(ref.Path), StartLine: start, EndLine: end, At: ref.At})
		}
	}
	next := ref.StartLine
	for _, read := range r.spans[fileOf(ref)] {
		if read.end < next {
			continue
		}
		if read.start > ref.EndLine {
			break
		}
		gap(next, read.start-1)
		next = read.end + 1
	}
	gap(next, ref.EndLine)
	return missing
}
