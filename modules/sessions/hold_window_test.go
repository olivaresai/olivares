// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/engine/enginetest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	complianceschema "github.com/olivaresai/olivares/modules/schema/compliance"
	"github.com/olivaresai/olivares/modules/schema/compliance/holdtest"
)

// The legal-hold window. A destruction asks the holds and then destroys; a hold placed by an
// administrator and answered active in between must stop it. Each test stops one destruction
// at a hook, places a stored hold through the store as the compliance module does, and lets
// it go: what follows is decided by the store's disposition barrier, never by a timer.

type holdWindowEnv struct {
	h      *harness
	tenant model.TenantID
	admin  string
	gate   *holdtest.SubjectGate
	probe  requestProbe
}

// requestProbe runs fn inside a request of its caller, with that request's own context: the API
// marks the request of a person placed in a department, and the store then answers what they see.
type requestProbe struct {
	fn  func(context.Context) error
	err error
}

func (*requestProbe) APINamespace() string { return "holdprobe" }

func (*requestProbe) Permissions() []auth.Permission {
	return []auth.Permission{"holdprobe:request:read"}
}

func (p *requestProbe) APIRoutes(reg api.RouteRegistrar) {
	reg.Handle("GET", "/run", "holdprobe:request:read", func(w http.ResponseWriter, r *http.Request, _ api.ModuleContext) {
		p.err = p.fn(r.Context())
		w.WriteHeader(http.StatusNoContent)
	})
}

// holdWindowBackends runs fn on SQLite and, where a PostgreSQL server is configured, on it.
func holdWindowBackends(t *testing.T, fn func(t *testing.T, newEnv func() *holdWindowEnv)) {
	t.Run("sqlite", func(t *testing.T) {
		fn(t, func() *holdWindowEnv { return newHoldWindowEnv(t, false) })
	})
	if !enginetest.PostgresAvailable(t) {
		t.Logf("%s unset: PostgreSQL NOT exercised (SQLite-only this run)", enginetest.EnvSuperuserDSN)
		return
	}
	t.Run("postgres", func(t *testing.T) {
		fn(t, func() *holdWindowEnv { return newHoldWindowEnv(t, true) })
	})
}

func newHoldWindowEnv(t *testing.T, postgres bool) *holdWindowEnv {
	t.Helper()
	return newHoldWindowEnvPool(t, postgres, 8)
}

// newHoldWindowEnvPool is newHoldWindowEnv with an application pool of maxConns connections on
// PostgreSQL.
func newHoldWindowEnvPool(t *testing.T, postgres bool, maxConns int) *holdWindowEnv {
	t.Helper()
	ctx := context.Background()
	gate := &holdtest.SubjectGate{}
	m := New(WithHoldGate(gate))
	cfg := store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true}
	env := &holdWindowEnv{gate: gate}
	if postgres {
		pg := enginetest.IsolatedPostgres(t)
		cfg = store.Config{Engine: store.EnginePostgres, DSN: pg.App, MaxConns: maxConns}
	}
	// The compliance tables and their disposition policy are registered in every edition.
	st, err := engine.Open(ctx, cfg, func(reg store.ExtensionRegistry) error {
		if err := complianceschema.Register(reg); err != nil {
			return err
		}
		return m.RegisterSchema(reg)
	})
	if err != nil {
		t.Fatal(err)
	}
	env.h = newHarnessOnStore(t, m, st, nil, func(o *api.Options) { o.Modules = append(o.Modules, &env.probe) })
	gate.Records.Store(holdtest.Records(api.NewModuleData(st)))
	env.admin = env.h.adminLogin()
	env.tenant = env.h.createOrg(env.admin, "hold-window")
	return env
}

// stopAt installs the hook for one destruction at one point, run once.
func stopAt(t *testing.T, op, point string, fn func()) {
	t.Helper()
	var once sync.Once
	hook := func(gotOp, gotPoint string) {
		if gotOp == op && gotPoint == point {
			once.Do(fn)
		}
	}
	holdWindowTestHook.Store(&hook)
	t.Cleanup(func() { holdWindowTestHook.Store(nil) })
}

// holdWindowCase is one destruction a hold can stop: how to run it, what it destroys and
// the hold that covers it.
type holdWindowCase struct {
	op      string
	prepare func(t *testing.T, env *holdWindowEnv) (destroy func() resp, material func() bool, hold holdtest.Hold)
}

func holdWindowCases() []holdWindowCase {
	folder := func(t *testing.T, env *holdWindowEnv) (ref, root string) {
		t.Helper()
		root = t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "a.md"), []byte("page"), 0o644); err != nil {
			t.Fatal(err)
		}
		r := env.h.doJSON("POST", "/v1/m/sessions/workspaces", env.admin, map[string]any{"root_path": root}, tenantHdr(env.tenant))
		if r.code != http.StatusCreated {
			t.Fatalf("register the folder = %d %s", r.code, r.raw)
		}
		return r.body["workspace_ref"].(string), root
	}
	fileKept := func(root string) func() bool {
		return func() bool {
			b, err := os.ReadFile(filepath.Join(root, "a.md"))
			return err == nil && bytes.Equal(b, []byte("page"))
		}
	}
	return []holdWindowCase{
		{"session-rm", func(t *testing.T, env *holdWindowEnv) (func() resp, func() bool, holdtest.Hold) {
			const runRef, claim = "run-window", "osn_01a14509-fee7-7000-8000-000000000009"
			seedCleanedRun(t, env.h.st, env.tenant, runRef, workAPICreateWorkspace(t, env.h, env.tenant, "window"), claim)
			return func() resp {
					return env.h.do("DELETE", "/v1/m/sessions/runs/"+runRef, env.admin, tenantHdr(env.tenant))
				},
				func() bool { _, err := env.h.m.loadRun(context.Background(), env.tenant, runRef); return err == nil },
				holdtest.Subject(holdSubjectSession, claim)
		}},
		{"folder-write", func(t *testing.T, env *holdWindowEnv) (func() resp, func() bool, holdtest.Hold) {
			ref, root := folder(t, env)
			return func() resp {
				return env.h.do("PUT", "/v1/m/sessions/workspaces/"+ref+"/files/raw?path=a.md", env.admin, tenantHdr(env.tenant))
			}, fileKept(root), holdtest.Subject(holdSubjectFolder, ref)
		}},
		{"folder-move", func(t *testing.T, env *holdWindowEnv) (func() resp, func() bool, holdtest.Hold) {
			ref, root := folder(t, env)
			return func() resp {
				return env.h.doJSON("POST", "/v1/m/sessions/workspaces/"+ref+"/files/move", env.admin,
					map[string]string{"from": "a.md", "to": "b.md"}, tenantHdr(env.tenant))
			}, fileKept(root), holdtest.Subject(holdSubjectFolder, ref)
		}},
		{"folder-delete", func(t *testing.T, env *holdWindowEnv) (func() resp, func() bool, holdtest.Hold) {
			ref, root := folder(t, env)
			return func() resp {
				return env.h.do("DELETE", "/v1/m/sessions/workspaces/"+ref+"/files?path=a.md", env.admin, tenantHdr(env.tenant))
			}, fileKept(root), holdtest.Subject(holdSubjectFolder, ref)
		}},
		{"folder-deregister", func(t *testing.T, env *holdWindowEnv) (func() resp, func() bool, holdtest.Hold) {
			ref, _ := folder(t, env)
			return func() resp {
					return env.h.do("DELETE", "/v1/m/sessions/workspaces/"+ref, env.admin, tenantHdr(env.tenant))
				}, func() bool {
					_, err := env.h.m.loadWorkspaceRec(context.Background(), env.tenant, ref)
					return err == nil
				}, holdtest.Subject(holdSubjectFolder, ref)
		}},
	}
}

func refusedForHold(r resp) bool {
	e, _ := r.body["error"].(map[string]any)
	return r.code == http.StatusLocked && e["code"] == "legal_hold"
}

// A hold answered active while a destruction was on its way, before it asked the holds,
// stops it: the destruction answers the product's hold refusal (423 legal_hold) and the
// material is still there.
func TestLegalHoldAnsweredBeforeTheCheckStopsTheDestruction(t *testing.T) {
	for _, c := range holdWindowCases() {
		t.Run(c.op, func(t *testing.T) {
			holdWindowBackends(t, func(t *testing.T, newEnv func() *holdWindowEnv) {
				env := newEnv()
				destroy, material, hold := c.prepare(t, env)
				stopAt(t, c.op, "enter", func() {
					if err := holdtest.Place(context.Background(), env.h.st, env.tenant, hold); err != nil {
						t.Fatalf("place the hold: %v", err)
					}
				})
				r := destroy()
				if !refusedForHold(r) || !material() {
					t.Fatalf("%s under a hold answered active: answered %d %s, material kept=%v; want 423 legal_hold and the material kept",
						c.op, r.code, r.raw, material())
				}
			})
		})
	}
}

// A hold placed once the destruction asked the holds and before it destroyed anything can
// never be answered active while the destruction may still commit: its placement waits for
// the destruction to finish (the store's disposition barrier), then is answered. Either the
// hold is answered first and the material is kept with a 423, or the material was destroyed
// before the hold was answered. A hold answered active over material that is then destroyed
// fails the test.
func TestLegalHoldPlacedDuringTheDestructionIsAnsweredOnlyAfterIt(t *testing.T) {
	for _, c := range holdWindowCases() {
		t.Run(c.op, func(t *testing.T) {
			holdWindowBackends(t, func(t *testing.T, newEnv func() *holdWindowEnv) {
				env := newEnv()
				destroy, material, hold := c.prepare(t, env)
				var placement *holdtest.Placement
				stopAt(t, c.op, "destroy", func() {
					placement = holdtest.PlaceDuring(t, env.h.st, env.tenant, hold, material)
				})
				r := destroy()
				if placement == nil {
					t.Fatalf("%s never reached its destruction: %d %s", c.op, r.code, r.raw)
				}
				keptAtAnswer := placement.Wait(t)
				switch {
				case keptAtAnswer && !material():
					t.Fatalf("%s destroyed material after a covering hold was answered active (delete answered %d %s)", c.op, r.code, r.raw)
				case keptAtAnswer && !refusedForHold(r):
					t.Fatalf("%s kept the material but answered %d %s, want 423 legal_hold", c.op, r.code, r.raw)
				case !keptAtAnswer && r.code != http.StatusOK:
					t.Fatalf("%s destroyed the material but answered %d %s, want 200", c.op, r.code, r.raw)
				case placement.Answered:
					t.Fatalf("%s: the hold was answered active while the destruction stood between its check and its commit", c.op)
				}
			})
		})
	}
}

// With no hold, every one of these destructions still does what it did, with the same answer.
func TestNoLegalHoldTheDestructionsStillRun(t *testing.T) {
	for _, c := range holdWindowCases() {
		t.Run(c.op, func(t *testing.T) {
			holdWindowBackends(t, func(t *testing.T, newEnv func() *holdWindowEnv) {
				env := newEnv()
				destroy, material, _ := c.prepare(t, env)
				if r := destroy(); r.code != http.StatusOK || material() {
					t.Fatalf("%s with no hold = %d %s, material kept=%v; want 200 and the material gone", c.op, r.code, r.raw, material())
				}
			})
		})
	}
}

// A person confined to a department changes the files of its folder, and every hold of the
// organization still stops the change: one on that folder, and one on a folder of another
// department that holds it, which the person never sees.
func TestAPersonConfinedToADepartmentChangesItsFilesUnderEveryHold(t *testing.T) {
	for _, held := range []string{"the department's folder", "another department's folder above it"} {
		t.Run(held, func(t *testing.T) {
			env := newHoldWindowEnv(t, false)
			finance := workAPICreateWorkspace(t, env.h, env.tenant, "finance")
			legal := workAPICreateWorkspace(t, env.h, env.tenant, "legal")
			person := workAPIRoleTokenIn(t, env.h, env.admin, env.tenant, auth.RoleEditor, "olivia@hold-window.test", finance)
			above := t.TempDir()
			root := filepath.Join(above, "finance")
			if err := os.Mkdir(root, 0o755); err != nil {
				t.Fatal(err)
			}
			register := func(path string, department model.ID) string {
				t.Helper()
				r := env.h.doJSON("POST", "/v1/m/sessions/workspaces", env.admin,
					map[string]any{"root_path": path, "workspace_id": department.String()}, tenantHdr(env.tenant))
				if r.code != http.StatusCreated {
					t.Fatalf("register the folder = %d %s", r.code, r.raw)
				}
				return r.body["workspace_ref"].(string)
			}
			folders := map[string]string{
				"another department's folder above it": register(above, legal),
				"the department's folder":              register(root, finance),
			}
			files := "/v1/m/sessions/workspaces/" + folders["the department's folder"] + "/files"
			changes := []struct {
				what string
				do   func() resp
			}{
				{"replaces a file", func() resp {
					return env.h.do("PUT", files+"/raw?path=a.md", person, tenantHdr(env.tenant))
				}},
				{"moves a file", func() resp {
					return env.h.doJSON("POST", files+"/move", person, map[string]string{"from": "a.md", "to": "b.md"}, tenantHdr(env.tenant))
				}},
				{"deletes a file", func() resp {
					return env.h.do("DELETE", files+"?path=a.md", person, tenantHdr(env.tenant))
				}},
			}
			page := func() {
				t.Helper()
				if err := os.RemoveAll(filepath.Join(root, "b.md")); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, "a.md"), []byte("page"), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			if r := env.h.do("PUT", files+"/raw?path=new.md", person, tenantHdr(env.tenant)); r.code != http.StatusOK {
				t.Errorf("nothing is held: a person of the department writes a new file = %d %s, want 200", r.code, r.raw)
			}
			for _, c := range changes {
				page()
				if r := c.do(); r.code != http.StatusOK {
					t.Errorf("nothing is held: a person of the department %s = %d %s, want 200", c.what, r.code, r.raw)
				}
			}

			page()
			if err := holdtest.Place(context.Background(), env.h.st, env.tenant, holdtest.Subject(holdSubjectFolder, folders[held])); err != nil {
				t.Fatal(err)
			}
			for _, c := range changes {
				if r := c.do(); !refusedForHold(r) {
					t.Errorf("under a hold on %s a person of the department %s = %d %s, want 423 legal_hold", held, c.what, r.code, r.raw)
				}
			}
			if b, err := os.ReadFile(filepath.Join(root, "a.md")); err != nil || string(b) != "page" {
				t.Errorf("the held file is now %q, %v; want it unchanged", b, err)
			}
		})
	}
}
