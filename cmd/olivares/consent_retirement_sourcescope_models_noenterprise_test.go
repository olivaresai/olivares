// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"context"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

// TestASourceScopeBindingDoesNotSurviveALift verifies in Community (where the
// sourcescope module is withheld behind its retiring registry placeholder) that
// account retirement deletes already-stored user bindings while preserving
// workspace bindings.
func TestASourceScopeBindingDoesNotSurviveALift(t *testing.T) {
	onConsentEngines(t, func(t *testing.T, e *consentEstate) {
		e.requireRetirementCompletion(t, "checking stored binding retirement requires completed retirement")
		const email = "binding@consent.test"
		user := e.onboard(e.tT, email, "viewer")
		userBinding := e.seedFenced(e.tT, "sourcescope.binding", model.Record{
			"source_type": "mcp", "source_ref": "binding-S", "scope_tree": "user", "scope_ref": user.String(),
			"cred_name": "C", "cred_ref_kind": "env", "cred_ref": "SOURCE_C", "enabled": true, "created_by": "test",
		}, user)
		workspaceBinding := e.seedFenced(e.tT, "sourcescope.binding", model.Record{
			"source_type": "mcp", "source_ref": "binding-V", "scope_tree": "workspace", "scope_ref": "binding-w2",
			"cred_name": "C2", "cred_ref_kind": "env", "cred_ref": "SOURCE_C2", "enabled": true, "created_by": "test",
		})

		e.deprovision(e.tT, user)
		e.runPump()
		e.wantRetired(t, user, e.tT)

		if e.rowExists(e.tT, "sourcescope.binding", userBinding) {
			t.Errorf("Community placeholder retirement kept the account's user binding %s", userBinding)
		}
		if !e.rowExists(e.tT, "sourcescope.binding", workspaceBinding) {
			t.Errorf("Community placeholder retirement deleted an unrelated workspace binding %s", workspaceBinding)
		}

		t.Run("control: with the step skipped the binding survives", func(t *testing.T) {
			const kept = "binding-control@consent.test"
			subject := e.onboard(e.tT, kept, "viewer")
			keptID := e.seedFenced(e.tT, "sourcescope.binding", model.Record{
				"source_type": "mcp", "source_ref": "binding-K", "scope_tree": "user", "scope_ref": subject.String(),
				"cred_name": "C", "cred_ref_kind": "env", "cred_ref": "SOURCE_C", "enabled": true, "created_by": "test",
			}, subject)
			e.deprovision(e.tT, subject)
			var skipped []declaredModule
			for _, d := range e.pump().modules {
				if d.name == "sourcescope" {
					d.step = inertStep{module: d.name}
				}
				skipped = append(skipped, d)
			}
			worker := &retirementPump{authr: e.pump().authr, modules: skipped}
			advancePumpClock(worker)
			for i := 0; i < 8; i++ {
				n, err := worker.runOnce(context.Background())
				if err != nil {
					t.Fatalf("retirement pump: %v", err)
				}
				if n == 0 {
					break
				}
			}
			if !e.rowExists(e.tT, "sourcescope.binding", keptID) {
				t.Errorf("without the step the binding %s disappeared", keptID)
			}
		})
	})
}

// TestAModelForbidOutlivesTheRetirementAndStillRestricts verifies in Community
// (where the models module is withheld behind modelsStandIn) that account
// retirement deletes stored model-access allows while keeping forbids intact.
func TestAModelForbidOutlivesTheRetirementAndStillRestricts(t *testing.T) {
	onConsentEngines(t, func(t *testing.T, e *consentEstate) {
		e.requireRetirementCompletion(t, "checking a forbid after readmission requires completed retirement")
		const email = "model-forbid@consent.test"
		user := e.onboard(e.tT, email, "viewer")
		allowID := e.seedFenced(e.tT, "models.model_access", model.Record{
			"subject_kind": "user", "subject_ref": user.String(),
			"target_kind": "model", "target_ref": "claude-sonnet-4-6", "effect": "allow", "enabled": true,
		}, user)
		forbidID := e.seedFenced(e.tT, "models.model_access", model.Record{
			"subject_kind": "user", "subject_ref": user.String(),
			"target_kind": "model", "target_ref": "claude-opus-4-8", "effect": "forbid", "enabled": true,
		}, user)

		e.deprovision(e.tT, user)
		e.runPump()
		e.wantRetired(t, user, e.tT)
		if e.rowExists(e.tT, "models.model_access", allowID) {
			t.Errorf("the retirement kept the account's model-access allow")
		}
		if !e.rowExists(e.tT, "models.model_access", forbidID) {
			t.Errorf("the retirement deleted a forbid that only restricted the account")
		}
		if r := e.readmit(e.tT, email, "viewer"); r.code != http.StatusCreated {
			t.Fatalf("re-admission = %d %s", r.code, r.raw)
		}
		if got := e.rowColumn(e.tT, "models.model_access", forbidID, "subject_ref"); got != user.String() {
			t.Errorf("the forbid after the re-admission names %q, want the re-admitted account", got)
		}
	})
}
