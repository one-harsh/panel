package gitlab

import (
	"encoding/json"
	"fmt"
)

type Event struct {
	Kind         string
	Project      int64
	ProjectPath  string
	MergeRequest int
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
			ID   int64  `json:"id"`
			Path string `json:"path_with_namespace"`
		} `json:"project"`
		Attributes struct {
			IID    int    `json:"iid"`
			Action string `json:"action"`
			State  string `json:"state"`
			Draft  bool   `json:"draft"`
			OldRev string `json:"oldrev"`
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
		Project:      got.Project.ID,
		ProjectPath:  got.Project.Path,
		MergeRequest: got.Attributes.IID,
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
