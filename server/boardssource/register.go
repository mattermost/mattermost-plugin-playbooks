// Copyright (c) 2020-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package boardssource

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
)

const (
	BoardsPluginID = "com.mattermost.boardsv2"
	SourceID       = "runs"

	registerPath           = "/" + BoardsPluginID + "/api/v1/sources/register"
	registerDisplayName    = "Playbook runs"
	defaultInitialBackoff  = 5 * time.Second
	defaultMaxBackoff      = 5 * time.Minute
	maxRegisterResponseLen = 64 * 1024
)

type PluginHTTPDoer interface {
	PluginHTTP(*http.Request) *http.Response
}

type registerRequest struct {
	SourceID    string `json:"source_id"`
	DisplayName string `json:"display_name"`
	Writable    bool   `json:"writable"`
}

type registerResponse struct {
	Kind string `json:"kind"`
}

// Registrar registers Playbooks with Boards as a data source, retrying until Boards accepts
// the registration. Registration is idempotent, so it is repeated on every activation and
// never undone.
type Registrar struct {
	doer     PluginHTTPDoer
	pluginID string

	initialBackoff time.Duration
	maxBackoff     time.Duration
	wait           func(ctx context.Context, d time.Duration) bool

	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
}

func NewRegistrar(doer PluginHTTPDoer, pluginID string) *Registrar {
	return &Registrar{
		doer:           doer,
		pluginID:       pluginID,
		initialBackoff: defaultInitialBackoff,
		maxBackoff:     defaultMaxBackoff,
		wait:           sleepContext,
	}
}

func sleepContext(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// Start launches the registration retry loop in the background.
func (r *Registrar) Start() {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.cancel != nil {
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	r.done = make(chan struct{})

	go func() {
		defer close(r.done)
		r.run(ctx)
	}()
}

// Stop cancels the retry loop and waits for it to exit.
func (r *Registrar) Stop() {
	r.mu.Lock()
	cancel, done := r.cancel, r.done
	r.mu.Unlock()

	if cancel == nil {
		return
	}

	cancel()
	<-done
}

func (r *Registrar) run(ctx context.Context) {
	backoff := r.initialBackoff
	for attempt := 1; ctx.Err() == nil; attempt++ {
		err := r.register(ctx)
		if err == nil {
			return
		}
		if ctx.Err() != nil {
			return
		}

		logger := logrus.WithError(err).WithFields(logrus.Fields{
			"boards_plugin_id": BoardsPluginID,
			"attempt":          attempt,
			"retry_in":         backoff.String(),
		})
		var statusErr *registerStatusError
		if errors.As(err, &statusErr) && statusErr.expected() {
			logger.Debug("Boards is not ready to register the playbook runs data source; will retry")
		} else {
			logger.Warn("Failed to register the playbook runs data source with Boards; will retry")
		}

		if !r.wait(ctx, backoff) {
			return
		}

		backoff *= 2
		if backoff > r.maxBackoff {
			backoff = r.maxBackoff
		}
	}
}

type registerStatusError struct {
	status int
}

func (e *registerStatusError) Error() string {
	return fmt.Sprintf("unexpected response status %d", e.status)
}

// expected reports statuses seen while Boards is not installed or not yet active.
func (e *registerStatusError) expected() bool {
	return e.status == http.StatusNotFound || e.status == http.StatusServiceUnavailable
}

// register makes a single registration attempt.
func (r *Registrar) register(ctx context.Context) error {
	body, err := json.Marshal(registerRequest{
		SourceID:    SourceID,
		DisplayName: registerDisplayName,
		Writable:    true,
	})
	if err != nil {
		return errors.Wrap(err, "failed to marshal register request")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, registerPath, bytes.NewReader(body))
	if err != nil {
		return errors.Wrap(err, "failed to build register request")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Mattermost-Plugin-ID", r.pluginID)

	resp := r.doer.PluginHTTP(req)
	if resp == nil {
		return errors.New("no response from plugin HTTP")
	}
	if resp.Body == nil {
		resp.Body = http.NoBody
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxRegisterResponseLen))
		return &registerStatusError{status: resp.StatusCode}
	}

	var result registerResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxRegisterResponseLen)).Decode(&result); err != nil {
		logrus.WithError(err).Debug("Registered with Boards but could not decode the response")
		return nil
	}

	logrus.WithField("kind", result.Kind).Info("Registered the playbook runs data source with Boards")
	return nil
}
