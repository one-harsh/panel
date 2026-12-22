// Package surfacev1 is version 1 of the surface protocol as Go data: its
// contract, the types generated from it, and its methods and errors.
package surfacev1

import (
	_ "embed"
	"errors"
	"strconv"
	"strings"
)

//go:embed openrpc.json
var document []byte

func Document() []byte {
	return append([]byte(nil), document...)
}

// Only when the adapter says so, and for a publication only while nothing is
// visible yet.
func Retryable(err error) bool {
	var read *CouldNotRead
	if errors.As(err, &read) {
		return read.Retryable
	}
	var publish *CouldNotPublish
	return errors.As(err, &publish) && publish.Retryable && !publish.Published
}

// By number, so 1.10 follows 1.9.
func (v Version) AtLeast(other Version) bool {
	major, minor := v.numbers()
	otherMajor, otherMinor := other.numbers()
	return major > otherMajor || major == otherMajor && minor >= otherMinor
}

func (v Version) numbers() (int, int) {
	major, minor, _ := strings.Cut(string(v), ".")
	m, _ := strconv.Atoi(major)
	n, _ := strconv.Atoi(minor)
	return m, n
}
