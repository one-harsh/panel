// Package history holds the read tools that read how revisions of the
// repository relate: how the change's head differs from its merge base, and
// which commits changed a path. What the change's diff shows counts as read;
// a past commit is context, not something a finding can cite.
package history
