// Package integration_test is the harness scenarios drive a review through.
// Only the outermost seams, the model provider and the surface, are mocked,
// so a scenario asserts on the artifact and on what was published, never on
// an internal package.
package integration_test
