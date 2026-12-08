// Package convener is the part of orchestration that runs a review: it
// gathers the review's inputs, convenes the personas, enforces the budget,
// cancels a review its change has outrun, and records the review as its
// artifact, which it returns to its caller. It reads surfaces and never
// writes to them.
package convener
