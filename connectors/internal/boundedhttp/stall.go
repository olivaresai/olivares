// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

// Package boundedhttp ends the outbound calls that have stopped, and only those.
package boundedhttp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/keyguard"
)

// StallLimit is how long a call may go without a byte sent or received: before the first
// answer, and again between the parts of it. Ten minutes is the request timeout the model
// providers' own SDKs start with, so an answer they would wait for is waited for here.
// There is no limit on the whole call: an answer that keeps arriving is never cut.
const StallLimit = 10 * time.Minute

// StallTransport returns base with StallLimit on every call. A nil base is
// http.DefaultTransport, read at each call. A request that carries a private key is refused
// (keyguard).
func StallTransport(base http.RoundTripper) http.RoundTripper {
	return stallTransport{base: base, limit: StallLimit}
}

// stallError is a call that StallTransport ended. It is a timeout to every caller that
// asks: net.Error and context.DeadlineExceeded.
type stallError struct{ after time.Duration }

func (e *stallError) Error() string   { return fmt.Sprintf("no data received for %s", e.after) }
func (e *stallError) Timeout() bool   { return true }
func (e *stallError) Temporary() bool { return true }
func (e *stallError) Unwrap() error   { return context.DeadlineExceeded }

// outerWait is the context key of a StallTransport's function that ends its own wait.
type outerWait struct{}

type stallTransport struct {
	base  http.RoundTripper
	limit time.Duration
}

func (t stallTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := keyguard.Check(req); err != nil {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, err
	}
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	// A transport between two of these may read the whole answer before it returns, as the
	// tracing one does: only the one nearest the network sees it arrive, so only that one waits.
	if end, ok := req.Context().Value(outerWait{}).(func()); ok {
		end()
	}
	ctx, cancel := context.WithCancelCause(req.Context())
	// The request can still be on its way when its answer starts, so the wait for an answer
	// may be started again after it is over: answered makes that one harmless.
	var answered atomic.Bool
	timer := time.AfterFunc(t.limit, func() {
		if !answered.Load() {
			cancel(&stallError{after: t.limit})
		}
	})
	end := func() {
		answered.Store(true)
		timer.Stop()
	}
	out := req.WithContext(context.WithValue(ctx, outerWait{}, end))
	if req.Body != nil && req.Body != http.NoBody {
		out.Body = &sentBody{ReadCloser: req.Body, timer: timer, limit: t.limit}
		if req.GetBody != nil { // net/http sends this one when it replays the request
			out.GetBody = func() (io.ReadCloser, error) {
				body, err := req.GetBody()
				if err != nil {
					return nil, err
				}
				return &sentBody{ReadCloser: body, timer: timer, limit: t.limit}, nil
			}
		}
	}
	resp, err := base.RoundTrip(out)
	end()
	if err != nil {
		err = stallCause(ctx, err)
		cancel(nil)
		return nil, err
	}
	if resp.Body != nil {
		resp.Body = &receivedBody{ReadCloser: resp.Body, ctx: ctx, cancel: cancel, limit: t.limit}
	}
	return resp, nil
}

// sentBody starts the wait again with every part of the request that is sent.
type sentBody struct {
	io.ReadCloser
	timer *time.Timer
	limit time.Duration
}

func (b *sentBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.timer.Reset(b.limit)
	return n, err
}

// receivedBody limits each read: the time the caller takes between reads is its own.
type receivedBody struct {
	io.ReadCloser
	ctx    context.Context
	cancel context.CancelCauseFunc
	limit  time.Duration
}

func (b *receivedBody) Read(p []byte) (int, error) {
	timer := time.AfterFunc(b.limit, func() { b.cancel(&stallError{after: b.limit}) })
	n, err := b.ReadCloser.Read(p)
	timer.Stop()
	if err == io.EOF {
		b.cancel(nil)
	} else if err != nil {
		err = stallCause(b.ctx, err)
	}
	return n, err
}

func (b *receivedBody) Close() error {
	err := b.ReadCloser.Close()
	b.cancel(nil)
	return err
}

// stallCause names the stall when the limit, not the caller, ended the call.
func stallCause(ctx context.Context, err error) error {
	var stalled *stallError
	if errors.As(context.Cause(ctx), &stalled) {
		return stalled
	}
	return err
}
