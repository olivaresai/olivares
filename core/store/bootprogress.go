// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package store

import "context"

// bootProgressKey carries the store preparation's progress report in a context.
type bootProgressKey struct{}

// WithBootProgress returns ctx carrying report, which the store's preparation calls with the
// name of each step as it starts (prepareSchema, verifyReadiness, ...). A first start after an
// upgrade or an edition switch spends minutes in those steps with nothing listening yet; the
// serving engine hands them to its service manager, so the service says what it is doing.
func WithBootProgress(ctx context.Context, report func(step string)) context.Context {
	if report == nil {
		return ctx
	}
	return context.WithValue(ctx, bootProgressKey{}, report)
}

// ReportBootProgress calls the report ctx carries, if any, with step.
func ReportBootProgress(ctx context.Context, step string) {
	if report, ok := ctx.Value(bootProgressKey{}).(func(string)); ok {
		report(step)
	}
}
