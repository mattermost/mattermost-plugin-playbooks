// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package boardssource

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type recordedRequest struct {
	method  string
	path    string
	header  http.Header
	body    []byte
	bodyErr error
}

type fakeDoer struct {
	mu        sync.Mutex
	responses []*http.Response
	requests  []recordedRequest
	attempted chan struct{}
}

func newFakeDoer(responses ...*http.Response) *fakeDoer {
	return &fakeDoer{responses: responses, attempted: make(chan struct{}, 100)}
}

func (f *fakeDoer) PluginHTTP(req *http.Request) *http.Response {
	body, err := io.ReadAll(req.Body)

	f.mu.Lock()
	f.requests = append(f.requests, recordedRequest{
		method:  req.Method,
		path:    req.URL.Path,
		header:  req.Header.Clone(),
		body:    body,
		bodyErr: err,
	})
	var resp *http.Response
	if len(f.responses) > 0 {
		resp = f.responses[0]
		if len(f.responses) > 1 {
			f.responses = f.responses[1:]
		}
	}
	f.mu.Unlock()

	f.attempted <- struct{}{}
	return resp
}

func (f *fakeDoer) attempts() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

func (f *fakeDoer) snapshot() []recordedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]recordedRequest(nil), f.requests...)
}

func statusResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}
}

func okResponse() *http.Response {
	return statusResponse(http.StatusOK, `{"kind":"plugin:playbooks/runs"}`)
}

type waitRecorder struct {
	mu        sync.Mutex
	durations []time.Duration
	ok        func(call int) bool
}

func (w *waitRecorder) wait(_ context.Context, d time.Duration) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.durations = append(w.durations, d)
	if w.ok == nil {
		return true
	}
	return w.ok(len(w.durations))
}

func (w *waitRecorder) recorded() []time.Duration {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]time.Duration(nil), w.durations...)
}

func TestRegisterRequest(t *testing.T) {
	doer := newFakeDoer(okResponse())
	r := NewRegistrar(doer, "playbooks")

	require.NoError(t, r.register(context.Background()))

	reqs := doer.snapshot()
	require.Len(t, reqs, 1)
	req := reqs[0]
	require.NoError(t, req.bodyErr)
	assert.Equal(t, http.MethodPost, req.method)
	assert.Equal(t, "/com.mattermost.boardsv2/api/v1/sources/register", req.path)
	assert.Equal(t, "application/json", req.header.Get("Content-Type"))
	assert.Equal(t, "playbooks", req.header.Get("Mattermost-Plugin-ID"))

	var body map[string]any
	require.NoError(t, json.Unmarshal(req.body, &body))
	assert.Equal(t, map[string]any{
		"source_id":    "runs",
		"display_name": "Playbook runs",
		"writable":     true,
	}, body)
}

func TestRegisterFailures(t *testing.T) {
	tests := map[string]*http.Response{
		"nil response":    nil,
		"not found":       statusResponse(http.StatusNotFound, ""),
		"not active":      statusResponse(http.StatusServiceUnavailable, `{"error":"not_active"}`),
		"server error":    statusResponse(http.StatusInternalServerError, "oops"),
		"unauthorized":    statusResponse(http.StatusUnauthorized, ""),
		"nil body in 503": {StatusCode: http.StatusServiceUnavailable},
	}

	for name, resp := range tests {
		t.Run(name, func(t *testing.T) {
			r := NewRegistrar(newFakeDoer(resp), "playbooks")
			require.Error(t, r.register(context.Background()))
		})
	}
}

func TestRegisterClosesResponseBody(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusServiceUnavailable} {
		body := &closeTracker{Reader: strings.NewReader(`{"kind":"plugin:playbooks/runs"}`)}
		resp := &http.Response{StatusCode: status, Body: body}

		r := NewRegistrar(newFakeDoer(resp), "playbooks")
		_ = r.register(context.Background())

		assert.True(t, body.closed, "body not closed for status %d", status)
	}
}

type closeTracker struct {
	io.Reader
	closed bool
}

func (c *closeTracker) Close() error {
	c.closed = true
	return nil
}

func TestRunRetriesUntilSuccess(t *testing.T) {
	doer := newFakeDoer(
		statusResponse(http.StatusServiceUnavailable, ""),
		statusResponse(http.StatusNotFound, ""),
		nil,
		okResponse(),
	)
	waits := &waitRecorder{}
	r := NewRegistrar(doer, "playbooks")
	r.wait = waits.wait

	r.run(context.Background())

	assert.Equal(t, 4, doer.attempts())
	assert.Equal(t, []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second}, waits.recorded())
}

func TestRunBackoffIsCapped(t *testing.T) {
	failures := make([]*http.Response, 0, 12)
	for range 11 {
		failures = append(failures, statusResponse(http.StatusServiceUnavailable, ""))
	}
	doer := newFakeDoer(append(failures, okResponse())...)
	waits := &waitRecorder{}
	r := NewRegistrar(doer, "playbooks")
	r.wait = waits.wait

	r.run(context.Background())

	assert.Equal(t, 12, doer.attempts())
	expected := []time.Duration{
		5 * time.Second, 10 * time.Second, 20 * time.Second, 40 * time.Second,
		80 * time.Second, 160 * time.Second, 5 * time.Minute, 5 * time.Minute,
		5 * time.Minute, 5 * time.Minute, 5 * time.Minute,
	}
	assert.Equal(t, expected, waits.recorded())
}

func TestRunStopsWhenWaitIsCancelled(t *testing.T) {
	doer := newFakeDoer(statusResponse(http.StatusServiceUnavailable, ""))
	waits := &waitRecorder{ok: func(call int) bool { return call < 2 }}
	r := NewRegistrar(doer, "playbooks")
	r.wait = waits.wait

	r.run(context.Background())

	assert.Equal(t, 2, doer.attempts())
	assert.Len(t, waits.recorded(), 2)
}

func TestRunStopsOnCancelledContext(t *testing.T) {
	doer := newFakeDoer(okResponse())
	r := NewRegistrar(doer, "playbooks")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	r.run(ctx)

	assert.Zero(t, doer.attempts())
}

func TestStopInterruptsBackoffWait(t *testing.T) {
	doer := newFakeDoer(statusResponse(http.StatusServiceUnavailable, ""))
	r := NewRegistrar(doer, "playbooks")
	r.initialBackoff = time.Hour
	r.maxBackoff = time.Hour

	r.Start()
	select {
	case <-doer.attempted:
	case <-time.After(5 * time.Second):
		require.FailNow(t, "registration was never attempted")
	}

	stopped := make(chan struct{})
	go func() {
		r.Stop()
		close(stopped)
	}()

	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		require.FailNow(t, "Stop did not return while waiting to retry")
	}

	assert.Equal(t, 1, doer.attempts())
}

func TestStartRetriesInBackgroundUntilSuccess(t *testing.T) {
	doer := newFakeDoer(statusResponse(http.StatusNotFound, ""), okResponse())
	r := NewRegistrar(doer, "playbooks")
	r.initialBackoff = time.Millisecond
	r.maxBackoff = time.Millisecond

	r.Start()
	for range 2 {
		select {
		case <-doer.attempted:
		case <-time.After(5 * time.Second):
			require.FailNow(t, "registration was not retried")
		}
	}
	r.Stop()

	assert.Equal(t, 2, doer.attempts())
}

func TestStopWithoutStart(t *testing.T) {
	r := NewRegistrar(newFakeDoer(), "playbooks")
	require.NotPanics(t, r.Stop)
}

func TestStartTwiceRunsOneLoop(t *testing.T) {
	doer := newFakeDoer(okResponse())
	r := NewRegistrar(doer, "playbooks")

	r.Start()
	r.Start()
	r.Stop()

	assert.LessOrEqual(t, doer.attempts(), 1)
}
