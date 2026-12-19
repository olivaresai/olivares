// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package governance

import (
	"context"
	"net/http"

	"github.com/olivaresai/olivares/core/auth"
)

// httpDoer is the minimal HTTP client interface used by the OPA adapter signature.
type httpDoer interface {
	Do(*http.Request) (*http.Response, error)
}

// OPAEvaluator is a Community placeholder for the Open Policy Agent adapter (Olivares AI Business).
// In !enterprise builds newOPAEvaluator stays nil, so OPAAdapterInBuild() is false and every
// attempt to construct or evaluate it refuses with errOPANotInBuild.
type OPAEvaluator struct{}

var _ auth.PolicyEvaluator = (*OPAEvaluator)(nil)

// NewOPAEvaluator refuses in !enterprise builds because the OPA adapter is Olivares AI Business.
func NewOPAEvaluator(string, string, string, httpDoer) (*OPAEvaluator, error) {
	return nil, errOPANotInBuild
}

// Evaluate fails closed in !enterprise builds.
func (*OPAEvaluator) Evaluate(context.Context, auth.Request) (auth.Decision, error) {
	return auth.Decision{}, errOPANotInBuild
}
