package herald

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"strings"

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

// Limits memory use when decompressing. Real artifacts are far smaller.
const maxOpened = 16 << 20

func OpenRecord(record string) (review.Artifact, error) {
	sealed, known := strings.CutPrefix(record, sealedForm)
	if !known {
		return review.Artifact{}, fmt.Errorf("herald: the record is not in the sealed form this Panel opens, %q", sealedForm)
	}
	unpacked, err := gzip.NewReader(base64.NewDecoder(base64.StdEncoding, strings.NewReader(sealed)))
	if err != nil {
		return review.Artifact{}, fmt.Errorf("herald: opening the record: %w", err)
	}
	encoded, err := io.ReadAll(io.LimitReader(unpacked, maxOpened+1))
	if err != nil {
		return review.Artifact{}, fmt.Errorf("herald: opening the record: %w", err)
	}
	if len(encoded) > maxOpened {
		return review.Artifact{}, fmt.Errorf("herald: the record opens to more than %d bytes", maxOpened)
	}
	var artifact review.Artifact
	if err := json.Unmarshal(encoded, &artifact); err != nil {
		return review.Artifact{}, fmt.Errorf("herald: the record does not hold an artifact: %w", err)
	}
	return artifact, nil
}
