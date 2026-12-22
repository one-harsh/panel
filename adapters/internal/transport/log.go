package transport

import (
	"fmt"
	"io"
	"net/http"
	"time"
)

// The log reaches whoever can read Panel's, so this layer sits outside the
// one that sets the credential and writes no header, query or body.
func RequestLog(next http.RoundTripper, log io.Writer, name string) http.RoundTripper {
	return requestLog{next: next, log: log, name: name}
}

type requestLog struct {
	next http.RoundTripper
	log  io.Writer
	name string
}

func (l requestLog) RoundTrip(req *http.Request) (*http.Response, error) {
	started := time.Now()
	resp, err := l.next.RoundTrip(req)
	took := time.Since(started).Round(time.Millisecond)
	if err != nil {
		fmt.Fprintf(l.log, "%s: %s %s%s: no answer after %s\n", l.name, req.Method, req.URL.Host, req.URL.EscapedPath(), took)
		return nil, err
	}
	fmt.Fprintf(l.log, "%s: %s %s%s: %d %s in %s\n", l.name, req.Method, req.URL.Host, req.URL.EscapedPath(), resp.StatusCode, http.StatusText(resp.StatusCode), took)
	return resp, nil
}
