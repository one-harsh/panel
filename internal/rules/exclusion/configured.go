package exclusion

import (
	"slices"

	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/rules"
)

func Configured(applied rules.Rules, hunks []review.Hunk, found Found) (Found, []review.RuleNotApplied) {
	var notApplied []review.RuleNotApplied
	for _, hunk := range hunks {
		if slices.ContainsFunc(found.Excluded, func(e review.Exclusion) bool { return e.Hunk == hunk }) {
			continue
		}
		reason, refused, excluded := applied.Excludes(hunk)
		if refused != nil && !slices.Contains(notApplied, *refused) {
			notApplied = append(notApplied, *refused)
		}
		if !excluded {
			continue
		}
		found.Excluded = append(found.Excluded, review.Exclusion{Hunk: hunk, Reason: reason})
		found.MarkedByChange = slices.DeleteFunc(found.MarkedByChange, func(e review.Exclusion) bool { return e.Hunk == hunk })
	}
	return found, notApplied
}
