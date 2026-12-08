// Package review is the review model. It holds shapes only, and no behavior.
// A unit test tests its own package: a rule such as "a finding with no
// closure is open" belongs to the package that applies it, so no other
// package's tests run this package's logic.
package review
