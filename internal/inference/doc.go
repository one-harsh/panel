// Package inference is the provider-neutral seam through which personas reach
// a model provider. A provider answers each call with one model response,
// retrying itself what is worth retrying, and runs no tools.
package inference
