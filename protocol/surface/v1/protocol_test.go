package surfacev1

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRetryable_OnlyWhenTheAdapterSaysSo(t *testing.T) {
	for err, want := range map[error]bool{
		&CouldNotRead{Retryable: true}: true,
		&CouldNotRead{}:                false,
		fmt.Errorf("publish: %w", &CouldNotPublish{Retryable: true}): true,
		&CouldNotPublish{Published: true, Retryable: true}:           true,
		&CouldNotPublish{Published: true}:                            false,
		&NotPermitted{}:                                              false,
	} {
		assert.Equal(t, want, Retryable(err), err.Error())
	}
	assert.Equal(t, byte('{'), Document()[0])
}
