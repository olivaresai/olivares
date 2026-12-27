// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package permcensus

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/modules/registry"
)

func TestCommunityRouteSurfaces(t *testing.T) {
	if Business {
		t.Fatal("Community build reports Business")
	}
	if len(editionRouteSurfaces) != len(communityRouteSurfaces) {
		t.Fatalf("Community table has %d entries, want its own %d: the Business base leaked in",
			len(editionRouteSurfaces), len(communityRouteSurfaces))
	}
	modules := testModules(t)
	// The Community export withholds the modules placed above Community (reporting, recording, deploy and
	// orchestration among them): the registry answers each of their namespaces with a placeholder that mounts no
	// route and refuses the whole namespace. Their routes are not in this tree's inventory, so the rows below that
	// name them are checked only where the module itself is built (every development tree).
	withheld := map[string]bool{}
	for _, m := range modules {
		rt := reflect.TypeOf(m)
		for rt.Kind() == reflect.Pointer {
			rt = rt.Elem()
		}
		if strings.HasSuffix(rt.PkgPath(), "/modules/registry") {
			withheld[m.APINamespace()] = true
		}
	}
	b, err := json.Marshal(Build(modules))
	if err != nil {
		t.Fatal(err)
	}
	var inv struct {
		Modules []struct {
			Namespace string `json:"namespace"`
			Routes    []struct {
				Method     string `json:"method"`
				Pattern    string `json:"pattern"`
				Permission string `json:"permission"`
				Surface    string `json:"surface"`
			} `json:"routes"`
		} `json:"modules"`
	}
	if err := json.Unmarshal(b, &inv); err != nil {
		t.Fatal(err)
	}
	// The claude-policy console is not a registry placeholder: the governance module's
	// PolicyConsole stays, and where the Community export withholds claudepolicy.go (Engineer)
	// it mounts no route, so core/api refuses /v1/m/claude-policy naming Engineer.
	// A tree whose claude-policy mounts nothing is withholding it; the development tree, which
	// mounts its routes, still checks every claude-policy surface.
	for _, m := range inv.Modules {
		if m.Namespace == "claude-policy" && len(m.Routes) == 0 {
			withheld["claude-policy"] = true
		}
	}
	got := map[string]string{}
	// Capabilities extracted to Business whose Community routes all refuse with 501: no
	// Community screen asks for their permissions, so none may be counted as a missing
	// console surface. The Identity & Scale lifecycle, and the Recordings and Deployment
	// pages, which left the Community tree.
	refused := map[string]int{"governance:nhi:": 0, "recording:": 0, "deploy:": 0}
	for _, m := range inv.Modules {
		for _, r := range m.Routes {
			got[m.Namespace+" "+r.Method+" "+r.Pattern] = r.Surface
			for prefix := range refused {
				if !strings.HasPrefix(r.Permission, prefix) {
					continue
				}
				refused[prefix]++
				if r.Surface != "edition-refusal" {
					t.Errorf("%s %s %s requires %s and has surface %q, want edition-refusal",
						m.Namespace, r.Method, r.Pattern, r.Permission, r.Surface)
				}
			}
		}
	}
	for prefix, n := range refused {
		if n == 0 && !withheld[strings.SplitN(prefix, ":", 2)[0]] {
			t.Errorf("the inventory carries no %s* route: the class assertion above checked nothing", prefix)
		}
	}
	for route := range editionRouteSurfaces {
		if _, ok := got[route]; !ok && !withheld[strings.SplitN(route, " ", 2)[0]] {
			t.Errorf("surface annotation names an unmounted route: %s", route)
		}
	}
	for route, want := range map[string]string{
		"finops GET /spend/export":       "api-only",
		"finops POST /cost":              "api-only",
		"finops GET /spend":              "edition-refusal",
		"finops GET /budgets":            "console",
		"finops POST /admission/reserve": "console",
		"redteam POST /runs":             "edition-refusal",
		"orchestration GET /graph":       "edition-refusal",
		"governance POST /breakglass":    "edition-refusal",
		"governance POST /agents":        "edition-refusal",
		"governance GET /nhi":            "edition-refusal",
		"governance GET /bindings":       "console",
		// Business classifies these two api-only; Community must override them.
		"finops POST /seats":                  "edition-refusal",
		"governance POST /breakglass/consume": "edition-refusal",
		"compliance POST /aims/pack":          "edition-refusal",
		"compliance GET /aims/pack":           "api-only",
		"compliance PUT /nis2/incidents/{id}": "api-only",
		"compliance POST /risk/classify":      "console",
		"reporting GET /reports":              "edition-refusal",
		"posture GET /export":                 "edition-refusal",

		// Fleet-wide managed settings are Business; the files of this server are not the fleet's.
		"claude-policy POST /{surface}/publish":     "edition-refusal",
		"claude-policy GET /{surface}/artifact":     "edition-refusal",
		"claude-policy GET /{surface}/artifact/own": "edition-refusal",
		"claude-policy GET /inventory":              "edition-refusal",
		"claude-policy POST /{surface}/validate":    "console",
		"claude-policy POST /{surface}/apply":       "console",
		"claude-policy GET /{surface}/versions":     "console",
	} {
		if withheld[strings.SplitN(route, " ", 2)[0]] {
			if _, ok := got[route]; ok {
				t.Errorf("%s is mounted although a placeholder answers its namespace", route)
			}
			continue
		}
		if got[route] != want {
			t.Errorf("%s surface = %q, want %q", route, got[route], want)
		}
	}
}

func TestEditionRefusalMustReturn501(t *testing.T) {
	for _, status := range []int{200, 401, 403, 500} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("non-501 handler silently received edition-refusal credit")
				}
			}()
			routeSurface("finops", "GET", "/spend", func(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext) {
				w.WriteHeader(status)
			})
		})
	}
	t.Run("403-non-edition-body", func(t *testing.T) {
		defer func() {
			if recover() == nil {
				t.Fatal("ordinary 403 silently received edition-refusal credit")
			}
		}()
		routeSurface("observability", "GET", "/traces", func(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext) {
			api.WriteJSON(w, http.StatusForbidden, map[string]any{"error": map[string]any{"code": "forbidden"}})
		})
	})
	t.Run("403-edition-required", func(t *testing.T) {
		got := routeSurface("observability", "GET", "/traces", func(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext) {
			api.WriteJSON(w, http.StatusForbidden, api.EditionRefusalBody(api.NewEditionRequired("engineer", "observability", "Observability")))
		})
		if got != "edition-refusal" {
			t.Fatalf("got %q, want edition-refusal", got)
		}
	})
}

func testModules(t *testing.T) []api.Module {
	t.Helper()
	modules, err := registry.Build(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return modules
}
