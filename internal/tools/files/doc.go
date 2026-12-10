// Package files holds the read tools that read a tree of the repository, at
// the change's head or at its merge base: a file, a search across files, a
// directory, the files whose names match a pattern. What they show counts as read on the side it was read at, so a
// finding may cite it there.
package files
