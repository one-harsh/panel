package herald

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/review"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func TestRecordOf_IsTheWholeArtifactUnderTheFormItIsSealedIn(t *testing.T) {
	record, err := recordOf(reReviewed())

	require.NoError(t, err)
	form, sealed, _ := strings.Cut(record, ".")
	assert.Equal(t, "1", form)
	packed, err := base64.StdEncoding.DecodeString(sealed)
	require.NoError(t, err)
	reader, err := gzip.NewReader(bytes.NewReader(packed))
	require.NoError(t, err)
	encoded, err := io.ReadAll(reader)
	require.NoError(t, err)
	var kept review.Artifact
	require.NoError(t, json.Unmarshal(encoded, &kept))
	assert.Equal(t, reReviewed(), kept)
}

func sealed(t *testing.T, content string) string {
	t.Helper()
	var packed bytes.Buffer
	writer := gzip.NewWriter(&packed)
	_, err := writer.Write([]byte(content))
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	return "1." + base64.StdEncoding.EncodeToString(packed.Bytes())
}

func TestOpenRecord_IsTheArtifactThatWasSealed(t *testing.T) {
	record, err := recordOf(reReviewed())
	require.NoError(t, err)

	opened, err := OpenRecord(record)

	require.NoError(t, err)
	assert.Equal(t, reReviewed(), opened)
}

func TestOpenRecord_RefusesWhatItCannotOpenWhole(t *testing.T) {
	whole := sealed(t, `{"version":1}`)
	for name, tc := range map[string]struct{ record, want string }{
		"a later sealed form":   {"2." + whole[2:], "not in the sealed form this Panel opens"},
		"no form named":         {whole[2:], "not in the sealed form this Panel opens"},
		"not base64":            {"1.====", "opening the record"},
		"not gzipped":           {"1.aGVsbG8gdGhlcmU=", "opening the record"},
		"cut short":             {whole[:len(whole)-8], "opening the record"},
		"not an artifact":       {sealed(t, `[]`), "does not hold what Panel sealed"},
		"more than it may hold": {sealed(t, `"`+strings.Repeat(" ", maxOpened)+`"`), "opens to more than 16777216 bytes"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := OpenRecord(tc.record)

			assert.ErrorContains(t, err, tc.want)
		})
	}
}

func TestRelay_TheRecordIsSentOnlyToASurfaceThatKeepsItAndIsTheSameOnARetry(t *testing.T) {
	keeps, never := true, false
	sealed, err := recordOf(onAHost())
	require.NoError(t, err)
	for name, tc := range map[string]struct {
		declared surfacev1.Capabilities
		want     *string
	}{
		"declared":          {surfacev1.Capabilities{Record: &keeps}, &sealed},
		"declared as false": {surfacev1.Capabilities{Record: &never}, nil},
		"not declared":      {surfacev1.Capabilities{}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			adapter, now := NewMockAdapter(t), asReviewed
			adapter.EXPECT().StillStands(mock.Anything, mock.Anything).Return(standing(true, &now), nil).Twice()
			if tc.want != nil {
				adapter.EXPECT().ReadRecord(mock.Anything).Return(surfacev1.ReadRecordResult{}, nil).Twice()
			}
			var sent []*string
			adapter.EXPECT().Publish(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, p surfacev1.PublishParams) (surfacev1.PublishResult, error) {
				sent = append(sent, p.Record)
				if len(sent) == 1 {
					return surfacev1.PublishResult{}, &surfacev1.CouldNotPublish{Retryable: true}
				}
				return surfacev1.PublishResult{}, nil
			}).Twice()

			require.NoError(t, NewRelay(adapter, tc.declared, "", noRetryWait, logging.Nop()).Publish(t.Context(), onAHost()))

			assert.Equal(t, []*string{tc.want, tc.want}, sent)
		})
	}
}

func TestRelay_AReviewPublishesOnlyWhileTheLastOneIsTheOneItFollows(t *testing.T) {
	keeps, now := true, asReviewed
	own, err := recordOf(onAHost())
	require.NoError(t, err)
	before, another := "1.before", "1.another"
	holding := func(record *string) surfacev1.ReadRecordResult { return surfacev1.ReadRecordResult{Record: record} }
	for name, tc := range map[string]struct {
		follows, held *string
		unread        error
		superseded    bool
		failed        string
	}{
		"the same review":                  {follows: &before, held: &before},
		"still none":                       {},
		"none now":                         {follows: &before},
		"its own, from an earlier attempt": {follows: &before, held: &own},
		"another":                          {follows: &before, held: &another, superseded: true},
		"another, where there was none":    {held: &another, superseded: true},
		"a record that could not be read":  {follows: &before, unread: &surfacev1.CouldNotRead{Message: "no"}, failed: "whether another review was published meanwhile could not be read"},
	} {
		t.Run(name, func(t *testing.T) {
			adapter := NewMockAdapter(t)
			adapter.EXPECT().ReadRecord(mock.Anything).Return(holding(tc.follows), nil).Once()
			adapter.EXPECT().ReadRecord(mock.Anything).Return(holding(tc.held), tc.unread).Once()
			adapter.EXPECT().StillStands(mock.Anything, mock.Anything).Return(standing(true, &now), nil).Once()
			if !tc.superseded && tc.failed == "" {
				adapter.EXPECT().Publish(mock.Anything, mock.Anything).Return(surfacev1.PublishResult{}, nil).Once()
			}
			relay := NewRelay(adapter, surfacev1.Capabilities{Record: &keeps}, "", noRetryWait, logging.Nop())
			_, err := relay.LastRecord(t.Context())
			require.NoError(t, err)

			err = relay.Publish(t.Context(), onAHost())

			assert.Equal(t, tc.superseded, errors.Is(err, ErrSuperseded))
			if tc.failed != "" {
				assert.ErrorContains(t, err, tc.failed)
				return
			}
			assert.Equal(t, tc.superseded, err != nil)
		})
	}
}

func TestOpenReported_IsWhatTheAnswerReported(t *testing.T) {
	problems := []review.Finding{{ID: "a1", Lens: review.LensCorrectness, Severity: review.SeverityAdvisory}}
	record, err := reportedOf(problems)
	require.NoError(t, err)

	opened, err := OpenReported(record)

	require.NoError(t, err)
	assert.Equal(t, problems, opened)
	_, err = OpenReported("2." + record)
	assert.Error(t, err)
}
