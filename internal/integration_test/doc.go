// Package integration_test is the harness Panel's integration scenarios drive
// a review through: a front end, real orchestration, and the review as it is
// published. Only the outermost seams — the model provider and the surface —
// are mocked, by mockery.
//
// Scenarios live in scenarios/. They start a review the way a caller would
// and assert on the artifact and on what was published, never on an internal
// package, so they survive internal refactors.
package integration_test
