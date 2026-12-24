// Package surfacev1 is version 1 of the surface protocol as Go data: its
// contract, the types generated from it, and its methods and errors.
package surfacev1

import (
	_ "embed"
	"errors"
)

//go:embed openrpc.json
var document []byte

func Document() []byte {
	return append([]byte(nil), document...)
}

// An error is retryable only if the adapter marked it so.
func Retryable(err error) bool {
	var read *CouldNotRead
	if errors.As(err, &read) {
		return read.Retryable
	}
	var publish *CouldNotPublish
	return errors.As(err, &publish) && publish.Retryable
}
