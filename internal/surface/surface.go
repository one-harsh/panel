package surface

import (
	"context"

	"github.com/one-harsh/panel/internal/review"
)

type Capabilities struct {
	InlineComments    bool
	Threads           bool
	Resolving         bool
	Approving         bool
	RequestingChanges bool
	Checks            bool
}

type Thread struct {
	Finding review.FindingID
	Anchor  review.Anchor
	Body    string
}

type Publication struct {
	Summary string
	Threads []Thread
}

type Surface interface {
	Capabilities() Capabilities
	Publish(ctx context.Context, publication Publication) error
}
