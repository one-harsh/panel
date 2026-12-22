package adapter

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/one-harsh/panel/adapters/github/internal/github"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

type Host interface {
	Open(ctx context.Context, owner, name string) (github.Access, error)
}

type Adapter struct {
	host Host
}

func New(host Host) *Adapter {
	return &Adapter{host: host}
}

func (a *Adapter) Initialize(ctx context.Context, params surfacev1.InitializeParams) (surfacev1.InitializeResult, error) {
	if !slices.Contains(params.Versions, surfacev1.Version1) {
		return surfacev1.InitializeResult{}, &surfacev1.NoSharedVersion{Message: "this adapter speaks version 1.0"}
	}
	owner, name, found := strings.Cut(params.Repository, "/")
	if !found || owner == "" || name == "" || strings.Contains(name, "/") {
		return surfacev1.InitializeResult{}, &surfacev1.NotThisAdapters{
			Message: fmt.Sprintf("%q is not a repository on GitHub, which names one as owner/name", params.Repository)}
	}
	number, err := strconv.Atoi(params.Change)
	if err != nil || number <= 0 || strconv.Itoa(number) != params.Change {
		return surfacev1.InitializeResult{}, &surfacev1.NotThisAdapters{
			Message: fmt.Sprintf("%q is not a pull request on GitHub, which names one by its number", params.Change)}
	}
	// TODO: reading a pull request, the change after this scaffold, finds the
	// pull request here and declares each read the installation allows.
	if _, err := a.host.Open(ctx, owner, name); err != nil {
		return surfacev1.InitializeResult{}, err
	}
	// A capability means it takes effect, and nothing beyond the core is
	// built yet.
	return surfacev1.InitializeResult{Version: surfacev1.Version1, Capabilities: surfacev1.Capabilities{}}, nil
}

// TODO: reading a pull request is the change after this scaffold; until
// then nothing is read, and trying again cannot help.
func (a *Adapter) ReadChange(context.Context) (surfacev1.ReadChangeResult, error) {
	return surfacev1.ReadChangeResult{}, &surfacev1.CouldNotRead{Message: "this adapter does not read pull requests from GitHub yet"}
}

// TODO: reading a pull request is the change after this scaffold; until
// then whether the change stands cannot be read, so nothing is published.
func (a *Adapter) StillStands(context.Context, surfacev1.StillStandsParams) (surfacev1.StillStandsResult, error) {
	return surfacev1.StillStandsResult{}, &surfacev1.CouldNotRead{Message: "this adapter does not read pull requests from GitHub yet"}
}

// TODO: publishing to GitHub (the pending review, its threads, the check
// run and the actions) is a later change; until then nothing is made
// visible, and trying again cannot help.
func (a *Adapter) Publish(context.Context, surfacev1.PublishParams) (surfacev1.PublishResult, error) {
	return surfacev1.PublishResult{}, &surfacev1.CouldNotPublish{Message: "this adapter does not publish to GitHub yet"}
}
