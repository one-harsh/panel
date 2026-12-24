package transport

import (
	"errors"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// A failure before anything of the review is known to be visible. When only the
// answer was lost, trying again finds the review by its key.
func NotPublished(err error) error {
	var refused *surfacev1.NotPermitted
	if errors.As(err, &refused) {
		return refused
	}
	return &surfacev1.CouldNotPublish{Message: Said(err), Retryable: surfacev1.Retryable(err)}
}

func Said(err error) string {
	var failed surfacev1.WireError
	if errors.As(err, &failed) {
		return failed.WireMessage()
	}
	return err.Error()
}
