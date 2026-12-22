package surfacev1

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRetryable_OnlyWhenTheAdapterSaysSoAndNothingIsVisible(t *testing.T) {
	for err, want := range map[error]bool{
		&CouldNotRead{Retryable: true}: true,
		&CouldNotRead{}:                false,
		fmt.Errorf("publish: %w", &CouldNotPublish{Retryable: true}): true,
		&CouldNotPublish{Published: true, Retryable: true}:           false,
		&NotPermitted{}: false,
	} {
		assert.Equal(t, want, Retryable(err), err.Error())
	}
	assert.Equal(t, byte('{'), Document()[0])
}

func TestAtLeast_ComparesVersionsByNumber(t *testing.T) {
	for _, tc := range []struct {
		version, other Version
		want           bool
	}{
		{Version1_1, Version1_1, true},
		{Version1_1, Version1, true},
		{Version1, Version1_1, false},
		{"1.10", "1.9", true},
		{"2.0", "1.9", true},
		{"1.9", "2.0", false},
	} {
		assert.Equal(t, tc.want, tc.version.AtLeast(tc.other), "%s at least %s", tc.version, tc.other)
	}
}
