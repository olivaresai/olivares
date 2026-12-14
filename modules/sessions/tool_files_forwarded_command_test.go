// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// THE COMMAND. A variable an administrator forwarded by hand to a session of an earlier version
// left no record of its name, so the first start cannot mask it: the administrator names it, and
// the engine masks its present value in the homes another person's session can run in.

// forwardedMaskFixture is a node with a home on the tool's own login and a person's own home, each holding
// what a tool recorded of the forwarded value.
func forwardedMaskFixture(t *testing.T) (f *sessionValueFixture, shared, own string) {
	t.Helper()
	withServerEnvironment(t)
	f = newSessionValueFixture(t, WithCredentialDataDir(t.TempDir()))
	prof := f.loginProfile(t, "Sign-in in the home", AuthSourceAccountHome)
	shared = filepath.Join(prof.ConfigHome, "projects", "-work", "earlier.jsonl")
	writeEarlier(t, shared, earlierLine(forwardedCanary))
	person := f.keyProfile(t, "A person's own", model.NewID().String(), t.TempDir())
	own = filepath.Join(person.ConfigHome, "projects", "-work", "own.jsonl")
	writeEarlier(t, own, earlierLine(forwardedCanary))
	return f, shared, own
}

func TestTheMaskOfAVariableForwardedByHandMasksSharedHomesOnly(t *testing.T) {
	onBothStores(t, func(t *testing.T) {
		f, shared, own := forwardedMaskFixture(t)
		report, err := f.m.MaskForwardedVariables(context.Background(), f.tenant, []string{"SESSION_VALUE_TEST_REGION"}, false)
		if err != nil {
			t.Fatal(err)
		}
		if report.Masked != 1 || report.Files != 1 || len(report.Unproven) != 0 {
			t.Fatalf("report %+v, want one place masked in one file and nothing unproven", report)
		}
		want := earlierLine(string(maskOf([]byte(forwardedCanary))))
		if raw, _ := os.ReadFile(shared); string(raw) != want {
			t.Fatalf("the shared home's file:\n%s\nwant only the forwarded value masked:\n%s", raw, want)
		}
		if raw, _ := os.ReadFile(own); string(raw) != earlierLine(forwardedCanary) {
			t.Fatalf("a person's own profile's home was rewritten:\n%s", raw)
		}
	})
}

func TestADryRunOfTheMaskSaysWhatItWouldTouchAndChangesNothing(t *testing.T) {
	onBothStores(t, func(t *testing.T) {
		f, shared, own := forwardedMaskFixture(t)
		before, _ := os.Stat(shared)
		report, err := f.m.MaskForwardedVariables(context.Background(), f.tenant, []string{"SESSION_VALUE_TEST_REGION"}, true)
		if err != nil {
			t.Fatal(err)
		}
		if report.Masked != 0 || report.Files != 1 || !slices.Equal(report.Touched, []string{shared}) {
			t.Fatalf("dry run %+v, want the shared home's file alone, nothing masked", report)
		}
		for _, file := range []string{shared, own} {
			if raw, _ := os.ReadFile(file); string(raw) != earlierLine(forwardedCanary) {
				t.Fatalf("a dry run changed %s:\n%s", file, raw)
			}
		}
		if after, _ := os.Stat(shared); !after.ModTime().Equal(before.ModTime()) {
			t.Fatal("a dry run wrote the file")
		}
	})
}

func TestTheMaskRefusesWhatItCannotMaskSafely(t *testing.T) {
	onBothStores(t, func(t *testing.T) {
		f, shared, _ := forwardedMaskFixture(t)
		t.Setenv("SESSION_VALUE_TEST_SHORT", "eu-west")
		t.Setenv("SESSION_VALUE_TEST_PATH", "/srv/olivares/projects")
		for _, c := range []struct{ name, reason string }{
			{"SESSION_VALUE_TEST_ABSENT", "is not in this server's environment"},
			{"SESSION_VALUE_TEST_SHORT", "is shorter than 8 characters"},
			{"SESSION_VALUE_TEST_PATH", "is an absolute path"},
		} {
			_, err := f.m.MaskForwardedVariables(context.Background(), f.tenant, []string{"SESSION_VALUE_TEST_REGION", c.name}, false)
			var re *runErr
			if !errors.As(err, &re) || re.status != http.StatusBadRequest || !strings.Contains(re.msg, c.reason) {
				t.Fatalf("%s: %v, want 400 saying it %s", c.name, err, c.reason)
			}
			if raw, _ := os.ReadFile(shared); string(raw) != earlierLine(forwardedCanary) {
				t.Fatalf("%s: a refused mask masked the other variable", c.name)
			}
		}
	})
}

func TestTheMaskOfForwardedVariablesNeedsWhatForwardingThemNeeds(t *testing.T) {
	onBothStores(t, func(t *testing.T) {
		f, shared, _ := forwardedMaskFixture(t)
		r := httptest.NewRequest(http.MethodPost, "/forwarded-variables/mask", strings.NewReader(`{"names":["SESSION_VALUE_TEST_REGION"]}`))
		w := httptest.NewRecorder()
		f.m.handleMaskForwardedVariables(w, r, api.ModuleContext{Tenant: f.tenant, Principal: auth.Principal{UserID: model.NewID()}})
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "tenant administration") {
			t.Fatalf("a caller who may not forward variables: %d %s, want 403 naming tenant administration", w.Code, w.Body)
		}
		if raw, _ := os.ReadFile(shared); string(raw) != earlierLine(forwardedCanary) {
			t.Fatal("a refused caller's mask changed a file")
		}
	})
}
