package opening

import (
	"strings"

	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
)

// A lens is shown only its own blocks of a file another partition also
// changes, so what it reads, and what counts as read, is its partition's.
func PartitionDiff(full repository.Patch, hunks []review.Hunk) (repository.Patch, error) {
	placed, err := place(full.Hunks, hunks)
	if err != nil {
		return repository.Patch{}, err
	}

	var (
		b                strings.Builder
		kept             repository.Patch
		pending          string
		inHeader, show   bool
		next, old, fresh int
	)
	take := func(i int) {
		block := full.Hunks[i]
		kept.Hunks = append(kept.Hunks, block)
		if block.OldLines > 0 {
			kept.Old = append(kept.Old, full.Old[old])
		}
		if block.NewLines > 0 {
			kept.New = append(kept.New, full.New[fresh])
		}
	}
	skip := func(i int) {
		if full.Hunks[i].OldLines > 0 {
			old++
		}
		if full.Hunks[i].NewLines > 0 {
			fresh++
		}
	}
	for line := range strings.Lines(full.Text) {
		switch {
		case strings.HasPrefix(line, "diff --git ") && next < len(full.Hunks):
			pending, inHeader, show = line, true, false
			// A file that changed without a changed line is one block from
			// its header on.
			if block := full.Hunks[next]; block == (review.Hunk{Path: block.Path}) {
				_, show = placed[next]
				if show {
					b.WriteString(pending)
					take(next)
				}
				pending, inHeader = "", false
				next++
			}
			continue
		case strings.HasPrefix(line, "@@ ") && next < len(full.Hunks):
			inHeader = false
			_, show = placed[next]
			if show {
				b.WriteString(pending)
				pending = ""
				take(next)
			}
			skip(next)
			next++
		case inHeader:
			pending += line
			continue
		}
		if show {
			b.WriteString(line)
		}
	}
	kept.Text = b.String()
	return kept, nil
}
