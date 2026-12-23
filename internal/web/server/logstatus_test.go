package server_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/require"
	"github.com/thomiceli/opengist/internal/web/test"
)

// logBuffer collects the JSON log lines written while a test runs, including
// the ones written by goroutines the test server starts (the indexer).
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *logBuffer) entries(t *testing.T) []map[string]any {
	var entries []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(b.String()), "\n") {
		if line == "" {
			continue
		}
		var entry map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &entry))
		entries = append(entries, entry)
	}
	return entries
}

// The request logger is a Pre middleware, so Echo's own call to the error
// handler only writes the error status after the logger has sampled the
// response: the logger must handle the error itself (HandleError), or a denied
// or missing resource is recorded as a success. The error handler must still
// run once per request, or the errors it logs are logged twice.
func TestRequestLogRecordsErrorStatus(t *testing.T) {
	s := test.Setup(t)
	defer test.Teardown(t)

	logs := &logBuffer{}
	previous := log.Logger
	log.Logger = zerolog.New(logs).Level(zerolog.DebugLevel)
	t.Cleanup(func() { log.Logger = previous })

	// an error returned as a *context.HTTPError
	s.Request(t, "GET", "/api/gists/doesnotexist000000000000000000", nil, 404)
	// any other error, which the error handler logs: here the CSRF middleware
	// rejecting a cross-site form
	resp := s.RequestWithHeaders(t, "POST", "/-/login", nil, 0, map[string]string{"Sec-Fetch-Site": "cross-site"})
	require.GreaterOrEqual(t, resp.StatusCode, 400, "a cross-site form must be rejected")

	var accessLog []string
	csrfErrors := 0
	for _, entry := range logs.entries(t) {
		if entry["message"] == "HTTP" {
			accessLog = append(accessLog, fmt.Sprintf("%v %v %v", entry["method"], entry["uri"], entry["status"]))
		}
		if msg, _ := entry["error"].(string); entry["level"] == "error" && strings.Contains(msg, "cross-site request blocked") {
			csrfErrors++
		}
	}
	require.Equal(t, []string{
		"GET /api/gists/doesnotexist000000000000000000 404",
		fmt.Sprintf("POST /-/login %d", resp.StatusCode),
	}, accessLog, "each request must be logged once, with the status the client got, not the default 200")
	require.Equal(t, 1, csrfErrors, "the error handler must log the error once")
}
