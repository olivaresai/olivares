// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// givenAtEachStep runs a rotation as root over a data directory of the engine's account and fails
// when, at one of its steps, a file that the run made is not given to that account: a run cut there
// would leave the engine a file it cannot read. It returns the steps it saw.
func givenAtEachStep(t *testing.T, dir string, hook *func(string), names []string, args ...string) string {
	t.Helper()
	before := estateFiles(t, dir)
	for _, path := range before { // held open, so that no new file takes the number of an old one
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })
	}
	given := engineAccountHost(t, dir)
	previous := *hook
	t.Cleanup(func() { *hook = previous })
	var steps []string
	made, ours := map[string]bool{}, map[any]bool{} // a file keeps its account when it is renamed
	*hook = func(step string) {
		steps = append(steps, step)
		now := estateFiles(t, dir)
		for id, path := range now {
			for _, name := range names {
				if path != filepath.Join(dir, name) {
					continue
				}
				if _, was := before[id]; was {
					continue
				}
				made[name] = true
				if given[path] == [2]int{testDataOwnerUID, testDataOwnerGID} {
					ours[id] = true
				}
				if !ours[id] {
					t.Errorf("cut at %s, the engine cannot read %s: it is root's", step, name)
				}
			}
		}
	}
	if out, err := runRotateStore(t, args...); err != nil {
		t.Fatalf("%s: %v\n%s", strings.Join(args[:2], " "), err, out)
	}
	for _, name := range names {
		if !made[name] {
			t.Errorf("no step saw %s made by the run, so nothing was checked for it", name)
		}
	}
	return strings.Join(steps, " ")
}

func TestTOTPKeyRotationByRootLeavesEveryFileToTheEngine(t *testing.T) {
	e := newTOTPEstate(t, newRotateEstate(t, false))
	steps := givenAtEachStep(t, e.dir, &rotateTOTPStep, []string{rotateTOTPKeyFileName, rotateTOTPNextKeyFileName}, e.args(t)...)
	if want := "next-key-written before-the-commit sealed-again key-written key-switched"; steps != want {
		t.Errorf("the steps were %q, want %q", steps, want)
	}
}

// A start that waited too long for the lock may read the enrollments before the commit and remove
// the next key after it. The rotation still ends with the key that opens the enrollments.
func TestTOTPKeyRotationEndsWhenItsNextKeyIsGone(t *testing.T) {
	e := newTOTPEstate(t, newRotateEstate(t, false))
	previous := rotateTOTPStep
	t.Cleanup(func() { rotateTOTPStep = previous })
	rotateTOTPStep = func(step string) {
		if step == rotateTOTPStepSealedAgain {
			if err := os.Remove(filepath.Join(e.dir, rotateTOTPNextKeyFileName)); err != nil {
				t.Error(err)
			}
		}
	}
	if out, err := runRotateStore(t, e.args(t)...); err != nil {
		t.Fatalf("rotate-totp: %v\n%s", err, out)
	}
	e.signsIn(t, "after the rotation")
}
