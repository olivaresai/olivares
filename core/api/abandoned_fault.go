// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// faultBesideEndedRequest is the part of the error of a request whose caller left that is
// neither the caller's cancellation nor the transaction database/sql ended under them, or nil
// when there is none. A request that fails with those two alone is the caller's: it is
// answered 408 and nothing is logged. A custody or binding fault joined with them is not, and
// the server has to hear of it (writeError logs it at WARN), though its caller is gone.
func faultBesideEndedRequest(err error) error {
	return faultBeside(err, false)
}

// faultBeside returns what is left of err without the caller's part. besides says whether err
// is a branch of an errors.Join: that is the one shape in which an error stands next to
// another, as the store joins a custody, binding or rollback fault with the error of a unit
// (sqlstore Mutate, view, System). Every other wrapper describes the error it wraps: the
// store's "%w: %w" puts the sentinel of what it could not do (store backend unavailable,
// commit outcome unknown) in front of the cancellation, and that sentinel is the caller's
// part too. A branch that holds neither the cancellation nor the ended transaction is kept
// whole, its wrappers included; a wrapper that holds them is read through.
func faultBeside(err error, besides bool) error {
	if err == nil {
		return nil
	}
	if !errors.Is(err, context.Canceled) && !errors.Is(err, sql.ErrTxDone) {
		if besides {
			return err
		}
		return nil
	}
	switch wrapped := err.(type) {
	case interface{ Unwrap() []error }:
		branches := wrapped.Unwrap()
		join := isJoin(err, branches)
		var kept []error
		for _, branch := range branches {
			if fault := faultBeside(branch, join); fault != nil {
				kept = append(kept, fault)
			}
		}
		return errors.Join(kept...) // nil when nothing is kept
	case interface{ Unwrap() error }:
		return faultBeside(wrapped.Unwrap(), besides)
	}
	return nil // the cancellation or the ended transaction itself
}

// isJoin reports whether err, which unwraps to branches, is an errors.Join: its text is the
// text of each branch, one per line, as the errors package documents. A fmt.Errorf with
// several %w is not: its format puts them in one sentence.
func isJoin(err error, branches []error) bool {
	texts := make([]string, len(branches))
	for i, branch := range branches {
		texts[i] = branch.Error()
	}
	return err.Error() == strings.Join(texts, "\n")
}
