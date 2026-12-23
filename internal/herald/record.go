package herald

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"

	"github.com/one-harsh/panel/internal/review"
)

// Before the first dot, which form the rest is sealed in, so a later Panel can
// tell what it holds: 1 is the artifact, gzipped, then base64.
const sealedForm = "1."

// Panel's record of a review is the whole artifact, sealed: an adapter keeps
// it unread, so a change to the artifact never changes the protocol.
func recordOf(artifact review.Artifact) (string, error) {
	encoded, err := artifact.Encoded()
	if err != nil {
		return "", err
	}
	var packed bytes.Buffer
	writer := gzip.NewWriter(&packed)
	if _, err := writer.Write(encoded); err != nil {
		return "", err
	}
	if err := writer.Close(); err != nil {
		return "", err
	}
	return sealedForm + base64.StdEncoding.EncodeToString(packed.Bytes()), nil
}
