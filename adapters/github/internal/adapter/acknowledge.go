package adapter

import (
	"context"
	"fmt"
	"strconv"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func (a *Adapter) Acknowledge(ctx context.Context, params surfacev1.AcknowledgeParams) error {
	comment, err := commentNumber(params.Request)
	if err != nil {
		return err
	}
	return a.host.AcknowledgeInvocation(ctx, comment)
}

func commentNumber(name string) (int64, error) {
	number, err := strconv.ParseInt(name, 10, 64)
	if err != nil || number <= 0 {
		return 0, &surfacev1.NotThisAdapters{Message: fmt.Sprintf("%q is not a comment on GitHub, which names one by its number", name)}
	}
	return number, nil
}
