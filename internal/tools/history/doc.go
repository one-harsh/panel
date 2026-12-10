// Package history holds the read tools that read how revisions of the
// repository relate: how the change's head differs from its merge base, which
// commits changed a path, and which commit last changed each line. What they
// show of the change's two sides counts as read; a past commit is context,
// not something a finding can cite.
package history
