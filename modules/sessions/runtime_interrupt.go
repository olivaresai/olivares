// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
)

// defaultInterruptTimeout leaves 15 seconds for admission and storage in addition
// to the existing five-second call drain and ten-second provider confirmation.
const defaultInterruptTimeout = 30 * time.Second

// A variable permits deadline tests without spending the production budget.
var interruptTimeout = defaultInterruptTimeout

// The HTTP owner carries progress only through its synchronous interrupt call.
// Keeping the original context values retains authorization and confinement.
type interruptOperation struct{ stage string }
type interruptOperationKey struct{}

func markInterruptStage(ctx context.Context, stage string) {
	if op, _ := ctx.Value(interruptOperationKey{}).(*interruptOperation); op != nil {
		op.stage = stage
	}
}

func (m *Module) finishInterruptedTurn(ctx context.Context, lr *liveRun, id model.ID) error {
	if ctx.Value(interruptOperationKey{}) == nil {
		m.finishRunTurn(lr, "interrupted", id, false)
		return nil
	}
	markInterruptStage(ctx, "transition")
	return m.settleRunTurns(ctx, lr, "interrupted", id, false)
}

func (m *Module) logInterruptFailure(ctx context.Context, w http.ResponseWriter, ref, stage string, err error) bool {
	class := "interrupt_failed"
	// Asked before the body is built: the body logs an error the mapping does not know, and
	// this line says that one's class and never its text, which may hold the session's content.
	if _, _, known := api.StoreErrorStatusForRequest(ctx, err); known {
		_, body, _ := api.StoreErrorBodyForRequest(ctx, err)
		if envelope, ok := body["error"].(map[string]string); ok {
			class = envelope["code"]
		}
	}
	var typed *runErr
	if errors.As(err, &typed) {
		class = fmt.Sprintf("http_%d", typed.status)
	}
	if work := asWorkError(err); work != nil {
		class = work.code
	}
	class = errorCause(err, class)
	var sqlCode interface{ Code() int }
	code := 0
	if errors.As(err, &sqlCode) {
		code = sqlCode.Code()
		class = "sqlite_error"
	}
	canceled := errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled)
	timedOut := errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded)
	if timedOut {
		class = "deadline_exceeded"
	}
	m.warnf("session interrupt failed", "request_id", w.Header().Get("X-Request-ID"),
		"run_ref", ref, "stage", stage, "canceled", canceled, "timed_out", timedOut,
		"error_class", class, "error_type", fmt.Sprintf("%T", err), "sqlite_code", code)
	return timedOut
}

func (m *Module) writeInterruptError(ctx context.Context, w http.ResponseWriter, r *http.Request, ref string, op *interruptOperation, err error) {
	timedOut := m.logInterruptFailure(ctx, w, ref, op.stage, err)
	var typed *runErr
	// Fenced work retains its UNKNOWN/refusal vocabulary, including when its
	// bounded outcome write could not establish completion.
	if asWorkError(err) != nil {
		writeRuntimeControlErr(w, r, err)
		return
	}
	if timedOut {
		writeJSON(w, http.StatusGatewayTimeout, api.ErrorBody("interrupt_incomplete", "Stop did not complete within the server deadline; the turn may still be running."))
		return
	}
	if errors.As(err, &typed) {
		writeRunErr(w, r, err)
		return
	}
	status, _, known := api.StoreErrorStatusForRequest(ctx, err)
	if known {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, status, api.ErrorBody("interrupt_failed", "Stop did not complete; the turn may still be running."))
}
