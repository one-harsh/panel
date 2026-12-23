package herald

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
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

func TestRelay_TheRecordIsSentOnlyToASurfaceThatKeepsItAndIsTheSameOnARetry(t *testing.T) {
	keeps, does := true, surfacev1.Capabilities{}
	does.Record = &keeps
	sealed, err := recordOf(onAHost())
	require.NoError(t, err)
	for name, tc := range map[string]struct {
		surface surfacev1.InitializeResult
		want    *string
	}{
		"declared at 1.2":     {surfacev1.InitializeResult{Version: surfacev1.Version1_2, Capabilities: does}, &sealed},
		"not declared at 1.2": {surfacev1.InitializeResult{Version: surfacev1.Version1_2}, nil},
		"declared at 1.1":     {surfacev1.InitializeResult{Version: surfacev1.Version1_1, Capabilities: does}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			adapter, now := NewMockAdapter(t), asReviewed
			adapter.EXPECT().StillStands(mock.Anything, mock.Anything).Return(standing(true, &now), nil).Twice()
			var sent []*string
			adapter.EXPECT().Publish(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, p surfacev1.PublishParams) (surfacev1.PublishResult, error) {
				sent = append(sent, p.Record)
				if len(sent) == 1 {
					return surfacev1.PublishResult{}, &surfacev1.CouldNotPublish{Retryable: true}
				}
				return surfacev1.PublishResult{}, nil
			}).Twice()

			require.NoError(t, NewRelay(adapter, tc.surface, "", noRetryWait, logging.Nop()).Publish(t.Context(), onAHost()))

			assert.Equal(t, []*string{tc.want, tc.want}, sent)
		})
	}
}
