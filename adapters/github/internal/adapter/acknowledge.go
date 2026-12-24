package adapter

import (
	"context"
	"fmt"
	"strconv"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func (a *Adapter) Acknowledge(ctx context.Context, params surfacev1.AcknowledgeParams) error {
	comment, err := strconv.ParseInt(params.Request, 10, 64)
	if err != nil || comment <= 0 {
		return &surfacev1.NotThisAdapters{Message: fmt.Sprintf("%q is not a comment on GitHub, which names one by its number", params.Request)}
	}
	return a.host.AcknowledgeInvocation(ctx, comment)
}
