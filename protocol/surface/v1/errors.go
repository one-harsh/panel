package surfacev1

import "encoding/json"

const Version1 Version = "1.0-draft"

const (
	MethodInitialize   = "initialize"
	MethodAcknowledge  = "acknowledge"
	MethodReadChange   = "read_change"
	MethodReadRecord   = "read_record"
	MethodReadPrevious = "read_previous"
	MethodStillStands  = "still_stands"
	MethodPublish      = "publish"
	MethodReadMessage  = "read_message"
	MethodAnswer       = "answer"
)

// Each error says its own wire form, so the layer that carries errors across
// needs no table of them.
type WireError interface {
	error
	WireCode() int
	WireMessage() string
	WireData() json.RawMessage
}

const (
	CodeCouldNotRead    = -32000
	CodeNotPermitted    = -32001
	CodeNoSharedVersion = -32002
	CodeNotThisAdapters = -32003
	CodeCouldNotPublish = -32004
)

type CouldNotRead struct {
	Message   string `json:"-"`
	Retryable bool   `json:"retryable"`
}

type NotPermitted struct {
	Message string `json:"-"`
}

type NoSharedVersion struct {
	Message string `json:"-"`
}

type NotThisAdapters struct {
	Message string `json:"-"`
}

type CouldNotPublish struct {
	Message string `json:"-"`
	// The review is visible, and only an action or keeping the record failed.
	Published bool `json:"published"`
	Retryable bool `json:"retryable"`
}

func (e *CouldNotRead) Error() string    { return "could not be read: " + e.Message }
func (e *NotPermitted) Error() string    { return "not permitted: " + e.Message }
func (e *NoSharedVersion) Error() string { return "no shared protocol version: " + e.Message }
func (e *NotThisAdapters) Error() string {
	return "the repository or change is unknown to this host: " + e.Message
}
func (e *CouldNotPublish) Error() string { return "could not publish: " + e.Message }

func (e *CouldNotRead) WireCode() int    { return CodeCouldNotRead }
func (e *NotPermitted) WireCode() int    { return CodeNotPermitted }
func (e *NoSharedVersion) WireCode() int { return CodeNoSharedVersion }
func (e *NotThisAdapters) WireCode() int { return CodeNotThisAdapters }
func (e *CouldNotPublish) WireCode() int { return CodeCouldNotPublish }

func (e *CouldNotRead) WireMessage() string    { return e.Message }
func (e *NotPermitted) WireMessage() string    { return e.Message }
func (e *NoSharedVersion) WireMessage() string { return e.Message }
func (e *NotThisAdapters) WireMessage() string { return e.Message }
func (e *CouldNotPublish) WireMessage() string { return e.Message }

func (e *CouldNotRead) WireData() json.RawMessage    { return data(e) }
func (e *NotPermitted) WireData() json.RawMessage    { return nil }
func (e *NoSharedVersion) WireData() json.RawMessage { return nil }
func (e *NotThisAdapters) WireData() json.RawMessage { return nil }
func (e *CouldNotPublish) WireData() json.RawMessage { return data(e) }

func data(e WireError) json.RawMessage {
	encoded, _ := json.Marshal(e)
	return encoded
}

// Data the adapter leaves out or malformed reads as false, so a retry is
// never made on a guess.
func FromWire(code int, message string, data json.RawMessage) (WireError, bool) {
	var known WireError
	switch code {
	case CodeCouldNotRead:
		known = &CouldNotRead{Message: message}
	case CodeNotPermitted:
		known = &NotPermitted{Message: message}
	case CodeNoSharedVersion:
		known = &NoSharedVersion{Message: message}
	case CodeNotThisAdapters:
		known = &NotThisAdapters{Message: message}
	case CodeCouldNotPublish:
		known = &CouldNotPublish{Message: message}
	default:
		return nil, false
	}
	_ = json.Unmarshal(data, known)
	return known, true
}
