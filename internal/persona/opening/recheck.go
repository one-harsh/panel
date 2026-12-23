package opening

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/review"
)

var errNothingToRecheck = errors.New("opening: there are no earlier findings to re-check")

type Recheck struct {
	opening []inference.Segment
	lens    review.Lens
	shown   []review.CodeRef
}

// Starts with the bytes every partition's opening starts with, so the
// provider reuses what the partitions' Specialists stored.
func PrepareRecheck(r Review, lens review.Lens, earlier []review.Finding) (Recheck, error) {
	if !slices.Contains(lenses, lens) {
		return Recheck{}, fmt.Errorf("opening: lens %q is not one Panel examines through", lens)
	}
	if len(earlier) == 0 {
		return Recheck{}, errNothingToRecheck
	}
	shared, shown := reviewMaterial(r)
	parts := make([]string, len(earlier))
	for i, finding := range earlier {
		// TODO: once Panel reads a surface's threads, a finding's comments
		// follow it here, as material of their own.
		parts[i] = wrap(kindEarlierFinding, describeForRecheck(finding))
	}
	return Recheck{
		opening: []inference.Segment{{Text: shared, Shared: true}, {Text: strings.Join(parts, "\n\n")}},
		lens:    lens,
		shown:   shown,
	}, nil
}

func (r Recheck) Opening() []inference.Segment {
	return slices.Clone(r.opening)
}

func (r Recheck) Shown() []review.CodeRef {
	return slices.Clone(r.shown)
}

func (r Recheck) Assignment() string {
	return `<assignment role="recheck" lens="` + string(r.lens) + `"/>`
}

func describeForRecheck(f review.Finding) string {
	var b strings.Builder
	b.WriteString(describeFinding(f))
	for _, member := range f.MergedFrom {
		if member.ID != f.ID {
			b.WriteString("\n\nAlso raised as ")
			b.WriteString(describeFinding(review.Finding{
				ID:        member.ID,
				Lens:      member.Lens,
				Severity:  member.Severity,
				Anchor:    member.Anchor,
				Substance: member.Substance,
			}))
		}
	}
	return b.String()
}
