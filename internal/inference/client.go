package inference

import (
	"net/http"
	"time"
)

const responseStart = time.Minute

// NewHTTPClient limits only the wait for a response to start. A model may take
// far longer to finish its answer, and the review's own time limit covers that.
func NewHTTPClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = responseStart
	return &http.Client{Transport: transport}
}
