// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"net/http"
	goruntime "runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/engine/enginetest"
	"github.com/olivaresai/olivares/core/modulespec"
	"github.com/olivaresai/olivares/core/runtime"
)

// Every module that applies live turns off and on in the running engine, twice,
// through the console's module selection, and the engine is never restarted:
//
//   - off: the module and every module that requires it are dormant, answer each of
//     their routes with module_not_enabled, run none of their periodic jobs and no
//     goroutine of their own; every other module keeps serving;
//   - on: they run again, answer their reads and run their jobs;
//   - the second cycle leaves no more goroutines than the first: turning a module
//     off and on leaks none.
//
// A boot-bound module (eventing) is not in the table: it waits for the next start
// (TestABootBoundModuleChangeWaitsForTheNextStart).
func TestEveryLiveModuleTurnsOffAndOnWithoutARestart(t *testing.T) {
	moduleUpgradeBackends(t, func(t *testing.T, cfg bootConfig, _ enginetest.DSNs) {
		restarts := 0
		e, tenant := liveModuleEstate(t, cfg, &restarts)
		all := allModuleSelection()
		baseline := mountedModuleRoutes(t, e.h)
		assertEngineHealthy(t, e)
		rt := e.eng.rt

		selectLive := func(t *testing.T, selected []string) {
			t.Helper()
			r := e.do(http.MethodPut, "/v1/console/modules", e.admin, "", map[string]any{"selected": selected})
			if r.code != http.StatusOK || r.body["restarting"] == true || restarts != 0 {
				t.Fatalf("select %v = %d %s, restarts %d; want 200, applied live, no restart", selected, r.code, r.raw, restarts)
			}
			if e.eng.rt != rt {
				t.Fatal("the engine was replaced")
			}
			assertEngineHealthy(t, e)
		}

		rows := 0
		for _, spec := range modulespec.All() {
			if !spec.Selectable || spec.Kind != "catalog" {
				continue
			}
			off := modulesOffWithout(t, spec.Namespace)
			if slices.ContainsFunc(off, func(n string) bool { return slices.Contains(bootBoundModules, n) }) {
				continue
			}
			rows++
			t.Run(spec.Namespace, func(t *testing.T) {
				var running []string
				for ns := range baseline {
					if !slices.Contains(off, ns) {
						running = append(running, ns)
					}
				}
				slices.Sort(running)
				// A package another running module shares keeps its goroutines.
				var packages []string
				for _, ns := range off {
					pkg := moduleSpec(t, ns).Package
					shared := slices.ContainsFunc(all, func(other string) bool {
						return !slices.Contains(off, other) && moduleCatalog[other].Package == pkg
					})
					if !shared && !slices.Contains(packages, pkg) {
						packages = append(packages, pkg)
					}
				}
				goroutinesOn := 0
				for cycle := range 2 {
					selectLive(t, slices.DeleteFunc(slices.Clone(all), func(n string) bool { return slices.Contains(off, n) }))
					if got := notEnabledOf(t, e); !slices.Equal(got, off) {
						t.Fatalf("cycle %d: modules_not_enabled = %v, want %v", cycle, got, off)
					}
					assertModulesServe(t, e, tenant.String(), baseline, running)
					for _, ns := range off {
						if got := moduleStatus(e.eng, moduleSpec(t, ns).Name); got != runtime.StatusDormant {
							t.Errorf("cycle %d: %s runtime = %q, want dormant", cycle, ns, got)
						}
						for _, route := range append([]string{http.MethodGet + " /v1/m/" + ns}, baseline[ns]...) {
							method, path, _ := strings.Cut(route, " ")
							r := e.do(method, concretePath(path), e.admin, tenant, nil)
							errBody, _ := r.body["error"].(map[string]any)
							if r.code != http.StatusNotFound || errBody["code"] != "module_not_enabled" || errBody["module"] != ns {
								t.Errorf("cycle %d: %s = %d %s, want 404 module_not_enabled for %s", cycle, route, r.code, r.raw, ns)
							}
						}
					}
					assertModuleJobs(t, e.eng, off, false)
					for _, pkg := range packages {
						waitModuleGoroutines(t, pkg, false)
					}

					selectLive(t, all)
					if got := notEnabledOf(t, e); len(got) != 0 {
						t.Fatalf("cycle %d: modules_not_enabled = %v after selecting every module", cycle, got)
					}
					for _, ns := range off {
						if got := moduleStatus(e.eng, moduleSpec(t, ns).Name); got != runtime.StatusRunning {
							t.Errorf("cycle %d: %s runtime = %q, want running", cycle, ns, got)
						}
					}
					assertModulesServe(t, e, tenant.String(), baseline, off)
					assertModuleJobs(t, e.eng, off, true)
					if cycle == 0 {
						goroutinesOn = settledGoroutines(0)
					} else if got := settledGoroutines(goroutinesOn + 2); got > goroutinesOn+2 {
						t.Errorf("goroutines after the second off and on = %d, after the first = %d: turning %v off and on leaks", got, goroutinesOn, off)
					}
				}
			})
		}
		if rows == 0 {
			t.Fatal("the module spec has no live module to turn off")
		}
		if restarts != 0 {
			t.Fatalf("the engine was asked to restart %d times", restarts)
		}
	})
}

// assertModuleJobs checks that every periodic job of the modules runs (want) or
// skips its passes.
func assertModuleJobs(t *testing.T, eng *engine, modules []string, want bool) {
	t.Helper()
	for job, module := range eng.moduleJobs {
		if slices.Contains(modules, module) && eng.rt.JobActive(job) != want {
			t.Errorf("job %s of %s active = %v, want %v", job, module, !want, want)
		}
	}
}

// waitModuleGoroutines waits until a goroutine runs code of the module package
// (want) or none does.
func waitModuleGoroutines(t *testing.T, pkg string, want bool) {
	t.Helper()
	frame := "github.com/olivaresai/olivares/modules/" + pkg + "."
	deadline := time.Now().Add(10 * time.Second)
	for {
		stacks := allStacks()
		var held []string
		for _, g := range strings.Split(stacks, "\n\n") {
			if strings.Contains(g, frame) {
				held = append(held, g)
			}
		}
		if (len(held) > 0) == want {
			return
		}
		if time.Now().After(deadline) {
			t.Errorf("goroutines of modules/%s while it is off = %d, want none; first:\n%s", pkg, len(held), held[0])
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// settledGoroutines waits up to five seconds for the goroutine count to fall to
// at most bound and returns it; a bound of 0 waits for it to stop falling.
func settledGoroutines(bound int) int {
	deadline := time.Now().Add(5 * time.Second)
	n := goruntime.NumGoroutine()
	for time.Now().Before(deadline) {
		if bound > 0 && n <= bound {
			return n
		}
		time.Sleep(100 * time.Millisecond)
		next := goruntime.NumGoroutine()
		if bound == 0 && next >= n {
			return next
		}
		n = next
	}
	return n
}

func allStacks() string {
	buf := make([]byte, 1<<20)
	for {
		n := goruntime.Stack(buf, true)
		if n < len(buf) {
			return string(buf[:n])
		}
		buf = make([]byte, 2*len(buf))
	}
}
