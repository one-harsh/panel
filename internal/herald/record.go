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
// tell how to open it: 1 is JSON, gzipped, then base64. A review's record holds
// its artifact, and an answer's the problems it reports.
const sealedForm = "1."

// Panel's record of a review is the whole artifact, sealed: an adapter keeps
// it unread, so a change to the artifact never changes the protocol.
func recordOf(artifact review.Artifact) (string, error) {
	encoded, err := artifact.Encoded()
	if err != nil {
		return "", err
	}
	return seal(encoded)
}

// The problems an answer reports, kept with it for the next review.
func reportedOf(problems []review.Finding) (string, error) {
	encoded, err := json.Marshal(problems)
	if err != nil {
		return "", err
	}
	return seal(encoded)
}

func seal(encoded []byte) (string, error) {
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
	var artifact review.Artifact
	if err := open(record, &artifact); err != nil {
		return review.Artifact{}, err
	}
	return artifact, nil
}

func OpenReported(record string) ([]review.Finding, error) {
	var problems []review.Finding
	if err := open(record, &problems); err != nil {
		return nil, err
	}
	return problems, nil
}

func open(record string, held any) error {
	sealed, known := strings.CutPrefix(record, sealedForm)
	if !known {
		return fmt.Errorf("herald: the record is not in the sealed form this Panel opens, %q", sealedForm)
	}
	unpacked, err := gzip.NewReader(base64.NewDecoder(base64.StdEncoding, strings.NewReader(sealed)))
	if err != nil {
		return fmt.Errorf("herald: opening the record: %w", err)
	}
	encoded, err := io.ReadAll(io.LimitReader(unpacked, maxOpened+1))
	if err != nil {
		return fmt.Errorf("herald: opening the record: %w", err)
	}
	if len(encoded) > maxOpened {
		return fmt.Errorf("herald: the record opens to more than %d bytes", maxOpened)
	}
	if err := json.Unmarshal(encoded, held); err != nil {
		return fmt.Errorf("herald: the record does not hold what Panel sealed: %w", err)
	}
	return nil
}
