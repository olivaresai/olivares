// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/store"
)

// ONE CELL PER SENTINEL, so a mutant that drops a single arm kills exactly one.
// Grouping them in a loop over a shared assertion would let one deleted map entry
// be masked by the others passing.
//
// The four marked NEW ON 2026-08-12 are the ones this function was written for:
// core/api had mapped them for a long time and at most two of the thirty-six
// module copies carried them, so the same refusal answered 423/503/403 on a core
// route and 500 "internal error" on every module route.
func TestStoreErrorStatusMapsTheCanonicalSet(t *testing.T) {
	for _, tc := range []struct {
		name       string
		err        error
		wantStatus int
		wantMsg    string
	}{
		{"not found", store.ErrNotFound, http.StatusNotFound, "not found"},
		{"conflict", store.ErrConflict, http.StatusConflict, "conflict"},
		{"cursor with sort", store.ErrCursorWithSort, http.StatusBadRequest, "invalid query"},
		{"unknown entity", store.ErrUnknownEntity, http.StatusBadRequest, "invalid query"},
		{"audit spool full", store.ErrAuditSpoolFull, http.StatusServiceUnavailable, "audit spool full"},
		//: the backend-availability sentinel. statusFor had no arm for it, so
		// storeErrorAnswer fell to its 500 fallback and every module route answered
		// "internal error" for a dead database while core/api did the same.
		{"store unavailable", store.ErrStoreUnavailable, http.StatusServiceUnavailable, "store backend unavailable"},
		// NOTE: commit_outcome_unknown is deliberately absent from this set — see
		// the refuses-to-answer test below for the pinned reason.
		{"workspace confinement", store.ErrWorkspaceConfinement, http.StatusForbidden, "workspace confined"},
		{"workspace lineage required", store.ErrWorkspaceLineageRequired, http.StatusForbidden, "workspace confined"},

		// NEW ON 2026-08-12 — the drift this function exists to end.
		{"not leader", store.ErrNotLeader, http.StatusServiceUnavailable, "not leader"},
		{"residency violation", store.ErrResidencyViolation, http.StatusForbidden, "residency violation"},
		{"tenant suspended", store.ErrTenantSuspended, http.StatusLocked, "tenant suspended"},
		{"tenant not in service", store.ErrTenantNotInService, http.StatusLocked, "tenant not in service"},
		// A module path that gives the member role on a server that does not give it
		// (auth.MemberRoleGiven) answers what core/api's own paths answer, not a 500.
		{"role unavailable", auth.ErrRoleUnavailable, http.StatusNotImplemented, honestSeamMessage["role_unavailable"]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, msg, ok := StoreErrorStatus(tc.err)
			if !ok {
				t.Fatalf("StoreErrorStatus(%v) reported ok=false; the family must answer this sentinel", tc.err)
			}
			if status != tc.wantStatus || msg != tc.wantMsg {
				t.Fatalf("StoreErrorStatus(%v) = (%d, %q), want (%d, %q)", tc.err, status, msg, tc.wantStatus, tc.wantMsg)
			}
			// A sentinel arrives wrapped far more often than bare: the store wraps on
			// the way out (generic.go mapWriteErr) and handlers wrap for context. An
			// arm keyed on == instead of errors.Is passes the row above and fails here.
			wrapped := fmt.Errorf("handler: %w", tc.err)
			wstatus, wmsg, wok := StoreErrorStatus(wrapped)
			if !wok || wstatus != tc.wantStatus || wmsg != tc.wantMsg {
				t.Fatalf("wrapped %v = (%d, %q, %v), want (%d, %q, true)", tc.err, wstatus, wmsg, wok, tc.wantStatus, tc.wantMsg)
			}
		})
	}
}

// THE NON-FIRING DIRECTION. A mapper that answered something for everything would
// pass every row above; these rows are what make those rows mean anything.
func TestStoreErrorStatusRefusesToAnswerForWhatItDoesNotMap(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"a genuine internal fault", fmt.Errorf("the disk caught fire")},
		// Internal invariant violations. statusFor answers 500 "internal" for these on
		// purpose — they are never the client's fault — and this function must not
		// dress them as something the caller can act on.
		{"no tenant bound", store.ErrNoTenant},
		{"scope is read-only", store.ErrReadOnly},
		{"append-only table", store.ErrAppendOnly},
		{"tenant scope violation", store.ErrTenantViolation},
		// NOT A WIDENING. statusFor folds auth.ErrInvalidRole into the bad_request
		// code, which the module family words as "invalid query". Answering that for a
		// bad role would be both a status change nobody asked for and a false sentence,
		// which is why moduleErrorMessage deliberately has no bad_request entry.
		{"an invalid role is not a bad query", auth.ErrInvalidRole},
		{"a step-up demand is not the module family's to answer", auth.ErrStepUpRequired},
		// An undetermined commit is the WORK vocabulary's to word, not the module
		// family's: modules/sessions classifyWorkStoreError + writeWorkError answer
		// it with their own verdict shape (HP-9/E9, pinned by
		// TestWorkStoreErrorCommitOutcomePreserved), so a module that receives it
		// raw keeps the shared 500 internal_error rather than a 503 that reads as
		// retryable. statusFor maps it for core REST/gRPC; this family must not.
		{"an undetermined commit is the work seam's to word", store.ErrCommitOutcomeUnknown},
		// The real producer shape carries the availability sentinel too. A flipped
		// statusFor order would answer it ok=true with the store_unavailable message,
		// a retryable-sounding answer for a write that may be durable.
		{"an undetermined commit over a lost connection is the work seam's to word",
			fmt.Errorf("%w: %w", store.ErrCommitOutcomeUnknown, store.ErrStoreUnavailable)},
		// nil is a caller bug, and it fails closed rather than manufacturing a 200.
		{"nil", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, msg, ok := StoreErrorStatus(tc.err)
			if ok {
				t.Fatalf("StoreErrorStatus(%v) claimed the family answers it: (%d, %q)", tc.err, status, msg)
			}
			if status != http.StatusInternalServerError || msg != "internal error" {
				t.Fatalf("StoreErrorStatus(%v) fallback = (%d, %q), want (500, %q)",
					tc.err, status, msg, "internal error")
			}
		})
	}
}

// THE STATUS IS STATUSFOR'S, NOT A SECOND COPY OF IT. This is the property that
// makes the whole design work: a sentinel added to statusFor reaches all thirty-six
// module mappers without anyone editing them. A future refactor that inlines a
// status here — the obvious "simplification" — makes this red.
func TestStoreErrorStatusNeverDisagreesWithStatusFor(t *testing.T) {
	for _, err := range []error{
		store.ErrNotFound, store.ErrConflict, store.ErrAuditSpoolFull,
		store.ErrStoreUnavailable,
		store.ErrWorkspaceConfinement, store.ErrWorkspaceLineageRequired,
		store.ErrNotLeader, store.ErrResidencyViolation,
		store.ErrTenantSuspended, store.ErrTenantNotInService,
		license.ErrAddonRequiresLicense,
	} {
		want, _ := statusFor(err)
		got, _, ok := StoreErrorStatus(err)
		if !ok {
			t.Fatalf("StoreErrorStatus(%v) reported ok=false", err)
		}
		if got != want {
			t.Errorf("StoreErrorStatus(%v) = %d but statusFor says %d — core and the modules now disagree", err, got, want)
		}
	}
}

// THE LICENSE CASE, DRIVEN DIRECTLY. It cannot be reached end to end in this build:
// license.AddonRequired (core/license/entitlement.go:61) has no caller outside its
// own file and tests, because the addonGate that constructs it lives in the closed
// enterprise overlay. So the mapper is exercised with the constructor, and the
// declaration is part of the test rather than a comment somewhere else.
func TestStoreErrorStatusAnswersTheAddonRefusalTheOverlayProduces(t *testing.T) {
	for _, tc := range []struct {
		name       string
		err        error
		wantSubstr string
	}{
		{"names the add-on and the operation", license.AddonRequired("compliance-packs", "compliance.depth.export"), "compliance.depth.export (the compliance-packs add-on) is part of Olivares AI Business."},
		{"add-on only", license.AddonRequired("regulated", ""), "The regulated add-on is part of Olivares AI Business."},
		{"bare sentinel", license.ErrAddonRequiresLicense, "This operation is part of Olivares AI Business."},
		{"wrapped by a handler", fmt.Errorf("depth pack: %w", license.AddonRequired("identity-scale", "op")), "op (the identity-scale add-on) is part of Olivares AI Business."},
		{"in the edition its gate names", license.AddonRequiredIn(license.EditionEnterprise, "x", "y"), "y (the x add-on) is part of Olivares AI Enterprise."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, msg, ok := StoreErrorStatus(tc.err)
			if !ok || status != http.StatusForbidden {
				t.Fatalf("StoreErrorStatus(%v) = (%d, %q, %v), want (403, …, true)", tc.err, status, msg, ok)
			}
			// The reassurance is the half an operator acts on: it separates "your
			// license lapsed" from "you may not read your own data".
			if want := tc.wantSubstr + " Reading, verifying and exporting your data are unaffected."; msg != want {
				t.Fatalf("message %q, want %q", msg, want)
			}
		})
	}
}

// THE MODULE ENVELOPE CARRIES CORE'S CODE. A client tells an add-on license refusal
// (addon_requires_license) from a role refusal (forbidden) by the code, without
// reading the sentence: before 2026-10-02 the module envelope had no code, and the
// reporting module sent the HTTP status text, "Forbidden", for both. The message is
// StoreErrorStatus's, unchanged.
func TestStoreErrorBodyCarriesTheCodeCoreAnswers(t *testing.T) {
	for _, tc := range []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{"add-on refusal", license.AddonRequired("reporting", "reporting.posture"), http.StatusForbidden, "addon_requires_license"},
		{"bare add-on sentinel", license.ErrAddonRequiresLicense, http.StatusForbidden, "addon_requires_license"},
		{"not found", store.ErrNotFound, http.StatusNotFound, "not_found"},
		{"tenant suspended", store.ErrTenantSuspended, http.StatusLocked, "tenant_suspended"},
		{"store unavailable", store.ErrStoreUnavailable, http.StatusServiceUnavailable, "store_unavailable"},
		{"workspace confinement", store.ErrWorkspaceConfinement, http.StatusForbidden, "workspace_confined"},
		// The module family answers both query sentinels 400, so the code is the 400's.
		{"cursor with sort", store.ErrCursorWithSort, http.StatusBadRequest, "bad_request"},
		{"unknown entity", store.ErrUnknownEntity, http.StatusBadRequest, "bad_request"},
		{"a genuine fault", fmt.Errorf("the disk caught fire"), http.StatusInternalServerError, "internal"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := fmt.Errorf("handler: %w", tc.err)
			status, body, ok := StoreErrorBody(err)
			envelope, _ := body["error"].(map[string]string)
			if status != tc.wantStatus || envelope["code"] != tc.wantCode {
				t.Fatalf("StoreErrorBody(%v) = %d %v, want %d with code %q", tc.err, status, body, tc.wantStatus, tc.wantCode)
			}
			wantStatus, wantMsg, wantOK := StoreErrorStatus(err)
			if status != wantStatus || envelope["message"] != wantMsg || ok != wantOK {
				t.Fatalf("StoreErrorBody(%v) = (%d, %q, %v), StoreErrorStatus = (%d, %q, %v)", tc.err, status, envelope["message"], ok, wantStatus, wantMsg, wantOK)
			}
		})
	}
	// Every code the module family maps is statusFor's code for the same sentinel.
	for _, err := range []error{
		store.ErrNotFound, store.ErrConflict, store.ErrAuditSpoolFull,
		store.ErrStoreUnavailable,
		store.ErrWorkspaceConfinement, store.ErrWorkspaceLineageRequired,
		store.ErrNotLeader, store.ErrResidencyViolation,
		store.ErrTenantSuspended, store.ErrTenantNotInService,
		license.ErrAddonRequiresLicense,
	} {
		_, want := statusFor(err)
		_, body, _ := StoreErrorBody(err)
		if got := body["error"].(map[string]string)["code"]; got != want {
			t.Errorf("StoreErrorBody(%v) code = %q but statusFor says %q", err, got, want)
		}
	}
}

// , and the rule made for core: a module route answers 408 request_abandoned
// only when the request's own caller left, asked of the request (auth.CanceledByCaller),
// never read from the error alone. The first-hour proof run 43322668428 logged 500 for 31
// sessions reads the console abandoned on navigation (attach and queue among them),
// because the module family had no answer for a caller who left.
//
// The other rows are what keep that answer honest. The same cancellation under a caller
// who is still there is a dependency's or the server's (a child context it canceled,
// its shutdown) and keeps the family's 500; so does a deadline, the server's own budget;
// so does a commit whose outcome is unknown, which the work seam words itself even when
// the caller also left; and a boundary that holds no request has no caller to leave.
func TestStoreErrorForRequestAnswersOnlyACallerWhoLeft(t *testing.T) {
	left, leave := context.WithCancel(context.Background())
	left = auth.WithRequest(left)
	leave()

	stays := auth.WithRequest(context.Background())
	// A child context the server canceled under a caller who is still there.
	serverChild, cancelChild := context.WithCancel(stays)
	cancelChild()
	// The request's own deadline: the server's budget, not the caller leaving.
	expired, cancelExpired := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelExpired()
	expired = auth.WithRequest(expired)
	// A cancellation that names its cause, as the engine's shutdown does.
	shut, shutdown := context.WithCancelCause(context.Background())
	shut = auth.WithRequest(shut)
	shutdown(errors.New("engine shutting down"))

	const abandoned, internal = http.StatusRequestTimeout, http.StatusInternalServerError
	for _, tc := range []struct {
		name       string
		ctx        context.Context
		err        error
		wantStatus int
		wantCode   string
		wantMsg    string
		wantOK     bool
	}{
		{"the caller left during the read", left, context.Canceled, abandoned, "request_abandoned", "request abandoned", true},
		{"the caller left, the store wrapped it", left, fmt.Errorf("list runs: %w", context.Canceled), abandoned, "request_abandoned", "request abandoned", true},
		{"the caller left over a lost connection", left, fmt.Errorf("%w: %w", store.ErrStoreUnavailable, context.Canceled), abandoned, "request_abandoned", "request abandoned", true},
		{"the caller left, the read had answered", left, store.ErrNotFound, http.StatusNotFound, "not_found", "not found", true},
		{"the caller left, a fault that is no cancellation", left, errors.New("the disk caught fire"), internal, "internal", "internal error", false},
		{"the caller left, the commit outcome unknown", left, fmt.Errorf("%w: %w", store.ErrCommitOutcomeUnknown, context.Canceled), internal, "internal", "internal error", false},
		{"a dependency's cancellation, the caller still there", stays, fmt.Errorf("list runs: %w", context.Canceled), internal, "internal", "internal error", false},
		{"a child the server canceled, the caller still there", serverChild, fmt.Errorf("list runs: %w", context.Canceled), internal, "internal", "internal error", false},
		{"the request's deadline", expired, fmt.Errorf("list runs: %w", context.DeadlineExceeded), internal, "internal", "internal error", false},
		{"a deadline error, the caller left", left, fmt.Errorf("list runs: %w", context.DeadlineExceeded), internal, "internal", "internal error", false},
		{"a shutdown that names its cause", shut, fmt.Errorf("list runs: %w", context.Canceled), internal, "internal", "internal error", false},
		{"no request at this boundary", context.Background(), context.Canceled, internal, "internal", "internal error", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, msg, ok := StoreErrorStatusForRequest(tc.ctx, tc.err)
			if status != tc.wantStatus || msg != tc.wantMsg || ok != tc.wantOK {
				t.Fatalf("StoreErrorStatusForRequest(%v) = (%d, %q, %v), want (%d, %q, %v)",
					tc.err, status, msg, ok, tc.wantStatus, tc.wantMsg, tc.wantOK)
			}
			status, body, ok := StoreErrorBodyForRequest(tc.ctx, tc.err)
			envelope, _ := body["error"].(map[string]string)
			if status != tc.wantStatus || envelope["code"] != tc.wantCode || envelope["message"] != tc.wantMsg || ok != tc.wantOK {
				t.Fatalf("StoreErrorBodyForRequest(%v) = (%d, %v, %v), want (%d, %q, %q, %v)",
					tc.err, status, body, ok, tc.wantStatus, tc.wantCode, tc.wantMsg, tc.wantOK)
			}
			// Core answers the same request the same status, except where the module
			// family keeps its own answer (the unknown commit, the work seam's to word).
			if tc.err != nil && !errors.Is(tc.err, store.ErrCommitOutcomeUnknown) {
				if want, _ := statusForRequest(tc.ctx, tc.err); want != status {
					t.Fatalf("module %d, core %d for %v: the two now disagree", status, want, tc.err)
				}
			}
		})
	}
	// The forms without a request hold none: nothing they answer is abandoned.
	if status, _, ok := StoreErrorStatus(fmt.Errorf("list runs: %w", context.Canceled)); status != internal || ok {
		t.Fatalf("StoreErrorStatus(a cancellation) = (%d, %v), want (500, false): no request, no caller to leave", status, ok)
	}
}
