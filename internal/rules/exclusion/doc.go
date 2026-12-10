// Package exclusion finds the parts of a change a review leaves out. Generated
// files are left out by a built-in rule: what is worth checking is the source
// they are generated from, which stays in. A file counts as generated only by
// a mark it carried before the change; one the change marks itself is set
// apart, so a change cannot remove its own code from the review. A file that
// keeps its mark is trusted to have been regenerated, not edited by hand; the
// project's own checks, such as regenerating in CI and failing on a
// difference, are what catch a hand edit.
package exclusion
