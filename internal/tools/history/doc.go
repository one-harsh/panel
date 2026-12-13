// Package history holds the read tools that read how revisions of the
// repository relate: how the change's head differs from its merge base, which
// commits changed a path, which commit last changed each line, and what a
// commit in the change's history changed. What they show at the change's head,
// its merge base or the base revision counts as read there; a past commit is
// context, not something a finding can cite.
package history
