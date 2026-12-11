// Package conformance runs Panel against a real model. Every test here costs
// money, so each skips unless PANEL_CONFORMANCE is set, and CI runs them only
// on a merge to main, on a model chosen for cost: they ask whether Panel works
// against a real model, not how good its reviews are. The TestConformanceReuse
// tests check Panel's cache marks, so they run only when asked, against a
// provider that honours the marks: one that caches on its own ignores them,
// and reuses only some of the time.
package conformance
