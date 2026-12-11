// Package conformance runs Panel against a real model. Every test here costs
// money, so each skips unless PANEL_CONFORMANCE is set, and CI runs them only
// on a merge to main, on a model chosen for cost: they ask whether Panel works
// against a real model, not how good its reviews are.
package conformance
