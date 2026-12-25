package adapter

import (
	"context"
	"fmt"
	"os"
	"slices"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// Panel obtains a local change with its own git and hands it over: the
// adapter reads no repository, as a host's adapter reads no code.
type Given struct {
	Change      surfacev1.Change
	Description string
	Out         string
	Terminal    bool
	Dark        bool
	Width       int
	Report      string
}

type Layout interface {
	Markdown(publication surfacev1.Publication, reviewed surfacev1.Revision, collapsed bool) string
	Terminal(publication surfacev1.Publication, reviewed surfacev1.Revision, styled, dark bool, width int) (string, error)
}

type Adapter struct {
	given  Given
	layout Layout
}

func New(given Given, layout Layout) *Adapter {
	return &Adapter{given: given, layout: layout}
}

// Highest first: the adapter picks the highest version it shares with Panel.
var speaks = []surfacev1.Version{surfacev1.Version1}

func (a *Adapter) Initialize(_ context.Context, params surfacev1.InitializeParams) (surfacev1.InitializeResult, error) {
	shared := slices.IndexFunc(speaks, func(version surfacev1.Version) bool { return slices.Contains(params.Versions, version) })
	if shared < 0 {
		return surfacev1.InitializeResult{}, &surfacev1.NoSharedVersion{Message: "this adapter speaks version 1.0-draft"}
	}
	// A session started for another change than the one handed over would
	// publish a review where nobody asked for it.
	if params.Repository != a.given.Change.Repository || params.Change != string(a.given.Change.Head) {
		return surfacev1.InitializeResult{}, &surfacev1.NotThisAdapters{
			Message: fmt.Sprintf("this adapter was handed %s at %s", a.given.Change.Repository, a.given.Change.Head),
		}
	}
	return surfacev1.InitializeResult{Version: speaks[shared], Capabilities: surfacev1.Capabilities{}}, nil
}

func (a *Adapter) ReadChange(context.Context) (surfacev1.ReadChangeResult, error) {
	description, err := os.ReadFile(a.given.Description)
	if err != nil {
		return surfacev1.ReadChangeResult{}, &surfacev1.CouldNotRead{Message: fmt.Sprintf("the description: %v", err)}
	}
	return surfacev1.ReadChangeResult{Change: a.given.Change, Description: string(description)}, nil
}

// A review from the command line is of the change as it was handed over:
// committing while it runs changes nothing about what was reviewed.
func (a *Adapter) StillStands(_ context.Context, params surfacev1.StillStandsParams) (surfacev1.StillStandsResult, error) {
	// A change other than the one handed over is one this adapter does not
	// hold, and a change not held does not stand.
	if params.Change != a.given.Change {
		return surfacev1.StillStandsResult{Stands: false}, nil
	}
	now := a.given.Change
	return surfacev1.StillStandsResult{Stands: true, Now: &now}, nil
}

func (a *Adapter) Publish(_ context.Context, params surfacev1.PublishParams) (surfacev1.PublishResult, error) {
	// A review is bound to the change as given: one of other code is never
	// laid out as the verdict on this one.
	if params.Change != a.given.Change {
		return surfacev1.PublishResult{}, &surfacev1.CouldNotPublish{
			Message: fmt.Sprintf("the review is of %s at %s, and this adapter was handed %s at %s",
				params.Change.Repository, params.Change.Head, a.given.Change.Repository, a.given.Change.Head),
		}
	}
	laidOut, err := a.layout.Terminal(params.Review, params.Change.Head, a.given.Terminal, a.given.Dark, a.given.Width)
	if err != nil {
		return surfacev1.PublishResult{}, &surfacev1.CouldNotPublish{Message: err.Error()}
	}
	// What is laid out for the terminal is what makes the review visible, so
	// it is written last: any failure before it leaves nothing visible, the
	// one answer a failed publish may give here, as no action is taken.
	if a.given.Report != "" {
		if err := os.WriteFile(a.given.Report, []byte(a.layout.Markdown(params.Review, params.Change.Head, true)), 0o600); err != nil {
			return surfacev1.PublishResult{}, &surfacev1.CouldNotPublish{Message: fmt.Sprintf("the Markdown report: %v", err)}
		}
	}
	if err := os.WriteFile(a.given.Out, []byte(laidOut), 0o600); err != nil {
		return surfacev1.PublishResult{}, &surfacev1.CouldNotPublish{Message: fmt.Sprintf("the report: %v", err)}
	}
	return surfacev1.PublishResult{Threads: []surfacev1.Placement{}}, nil
}
