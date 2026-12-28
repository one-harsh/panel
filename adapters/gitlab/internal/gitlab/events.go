package gitlab

import (
	"encoding/json"
	"fmt"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

type Event struct {
	Kind         string
	ProjectPath  string
	MergeRequest int
	Head         surfacev1.Revision
	Action       string
	Open         bool
	Draft        bool
	Pushed       bool
	MarkedReady  bool
	By           Account
	// Nil when the reviewers did not change.
	Reviewers *ReviewersChange
}

type ReviewersChange struct {
	Previous []Reviewer `json:"previous"`
	Current  []Reviewer `json:"current"`
}

type Reviewer struct {
	ID          int64 `json:"id"`
	ReRequested bool  `json:"re_requested"`
}

// A webhook's payload, such as a pipeline trigger hands on in TRIGGER_PAYLOAD.
// https://docs.gitlab.com/user/project/integrations/webhook_events/#merge-request-events
func ReadEvent(payload []byte) (Event, error) {
	var got struct {
		Kind    string  `json:"object_kind"`
		User    Account `json:"user"`
		Project struct {
			Path string `json:"path_with_namespace"`
		} `json:"project"`
		Attributes struct {
			IID    int    `json:"iid"`
			Action string `json:"action"`
			State  string `json:"state"`
			Draft  bool   `json:"draft"`
			OldRev string `json:"oldrev"`
			Last   struct {
				ID string `json:"id"`
			} `json:"last_commit"`
		} `json:"object_attributes"`
		Changes struct {
			Reviewers *ReviewersChange `json:"reviewers"`
			Draft     *struct {
				Previous bool `json:"previous"`
				Current  bool `json:"current"`
			} `json:"draft"`
		} `json:"changes"`
	}
	if err := json.Unmarshal(payload, &got); err != nil {
		return Event{}, fmt.Errorf("the webhook's payload could not be read: %w", err)
	}
	draft := got.Changes.Draft
	return Event{
		Kind:         got.Kind,
		ProjectPath:  got.Project.Path,
		MergeRequest: got.Attributes.IID,
		Head:         surfacev1.Revision(got.Attributes.Last.ID),
		Action:       got.Attributes.Action,
		Open:         got.Attributes.State == "opened",
		Draft:        got.Attributes.Draft,
		// GitLab names the earlier head only on an update that pushed commits.
		Pushed:      got.Attributes.OldRev != "",
		MarkedReady: draft != nil && draft.Previous && !draft.Current,
		By:          got.User,
		Reviewers:   got.Changes.Reviewers,
	}, nil
}
