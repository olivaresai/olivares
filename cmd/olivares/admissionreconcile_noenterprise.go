// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/olivaresai/olivares/core/store"
)

// admissionJobScheduler is the one runtime method the recovery loop needs: *runtime.Runtime.
type admissionJobScheduler interface {
	SchedulePeriodic(name string, interval time.Duration, runImmediately bool, job func(context.Context) error) error
}

// admissionReconciler is the FinOps admission recovery (admissionreconcile_enterprise.go). A
// Community build composes no FinOps module (EDITIONS.md U5), so there is no admission
// ledger to recover and no loop to schedule.
type admissionReconciler struct{}

// newAdmissionReconciler is nil in a Community build: no FinOps is composed.
func newAdmissionReconciler(store.Store, finopsModule, *slog.Logger) *admissionReconciler {
	return nil
}

// register schedules nothing.
func (*admissionReconciler) register(admissionJobScheduler) error { return nil }
