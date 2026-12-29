// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package main

import "testing"

func TestErasureKeyRotationByRootLeavesEveryFileToTheEngine(t *testing.T) {
	e := erasedEstateForRotation(t)
	steps := givenAtEachStep(t, e.dir, &rotateErasureStep, []string{rotateErasureKeyFileName, rotateErasureNextKeyFileName, rotateErasureLogFileName, rotateErasureNextLogFileName}, e.args()...)
	if want := "next-key-written next-log-written log-switched key-written key-switched"; steps != want {
		t.Errorf("the steps were %q, want %q", steps, want)
	}
	if !e.opensLog(t, e.file(t, rotateErasureKeyFileName)) {
		t.Error("the key in effect does not open the log")
	}
}
