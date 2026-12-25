package convener

import (
	"slices"

	"github.com/one-harsh/panel/internal/review"
)

func (r *reviewing) earlierFingerprints() review.Fingerprints {
	if r.request.Previous == nil || r.request.Previous.Fingerprints == nil {
		return review.Fingerprints{}
	}
	return *r.request.Previous.Fingerprints
}

func (r *reviewing) changedByFingerprint(since review.Revision) (changed map[string]bool, recorded bool) {
	earlier := r.earlierFingerprints()
	at := slices.Index(earlier.Reviewed, since)
	if at < 0 {
		return nil, false
	}
	changed = map[string]bool{}
	for path, file := range earlier.Files {
		if file.Since > at || file.Value != r.fingerprints[path] {
			changed[path] = true
		}
	}
	for _, path := range changedPaths(r.hunks) {
		// The change did not touch this file at any review recorded.
		if _, known := earlier.Files[path]; !known {
			changed[path] = true
		}
	}
	return changed, true
}

func (r *reviewing) recordedFingerprints() *review.Fingerprints {
	head := r.request.Change.Standing.Head
	paths := changedPaths(r.hunks)
	inChange := map[string]bool{}
	for _, path := range paths {
		inChange[path] = true
	}
	var foundAt []review.Revision
	for _, finding := range stillOpen(r.findings) {
		paths = append(paths, filesOf(finding)...)
		foundAt = append(foundAt, recordedAt(finding)...)
	}

	earlier := r.earlierFingerprints()
	var reviewed []review.Revision
	// A head no longer listed gives its place to the next one that is.
	places := make([]int, len(earlier.Reviewed))
	for i, at := range earlier.Reviewed {
		places[i] = len(reviewed)
		if at != head && slices.Contains(foundAt, at) {
			reviewed = append(reviewed, at)
		}
	}
	now := len(reviewed)
	reviewed = append(reviewed, head)
	if now > 0 {
		for path := range earlier.Files {
			paths = append(paths, path)
		}
	}

	files := map[string]review.Fingerprint{}
	for _, path := range paths {
		file := review.Fingerprint{Value: r.fingerprints[path], Since: now}
		before, known := earlier.Files[path]
		switch {
		case known && before.Value == file.Value:
			file.Since = places[before.Since]
		// No review saw the change touch this file, so nothing shows that it
		// changed.
		case !known && !inChange[path]:
			file.Since = 0
		}
		files[path] = file
	}
	return &review.Fingerprints{Reviewed: reviewed, Files: files}
}
