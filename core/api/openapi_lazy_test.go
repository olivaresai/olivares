// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"net/http"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
)

func allocatedBytesFor(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// TestServerNewDoesNotEagerlyBuildOpenAPIDocument pins that constructing a Server
// defers OpenAPI document construction until GET /openapi.json is requested, matching
// the lazy construction betaDocument already uses. Most server lifetimes and test
// harnesses never fetch /openapi.json, so eager construction in New added tens of
// megabytes per server to heap allocations and live memory.
func TestServerNewDoesNotEagerlyBuildOpenAPIDocument(t *testing.T) {
	opts, _, _, _, _, _ := newHarnessOptions(t)

	docBytes := allocatedBytesFor(func() {
		doc := api.OpenAPIDocument()
		if doc["openapi"] == nil {
			t.Fatal("OpenAPIDocument returned document without openapi version")
		}
	})
	newBytes := allocatedBytesFor(func() {
		srv, err := api.New(opts)
		if err != nil {
			t.Fatalf("api.New: %v", err)
		}
		if srv == nil {
			t.Fatal("api.New returned nil server")
		}
	})
	t.Logf("heap allocations: OpenAPIDocument=%d bytes, api.New=%d bytes", docBytes, newBytes)
	if newBytes >= docBytes/2 {
		t.Fatalf("api.New allocated %d bytes (OpenAPIDocument allocated %d bytes): "+
			"New must not eagerly build the OpenAPI document before GET /openapi.json", newBytes, docBytes)
	}
}

// TestLazyOpenAPIDocumentHonorsDeprecationsSnapshottedAtNew ensures lazy OpenAPI
// construction still reflects the deprecation table active when api.New indexed it,
// even if the global table is restored before the first GET /openapi.json request,
// and stays safe under concurrent first requests.
func TestLazyOpenAPIDocumentHonorsDeprecationsSnapshottedAtNew(t *testing.T) {
	depAt := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	sunAt := time.Date(2028, 6, 1, 0, 0, 0, 0, time.UTC)
	guide := "https://docs.olivares.invalid/how-to/migrate-lazy-openapi/"

	restore := api.SwapRouteDeprecationsForTest([]api.RouteDeprecation{
		{
			Method:       "GET",
			Path:         "/v1/agents",
			Tier:         api.StabilityStable,
			DeprecatedAt: depAt,
			SunsetAt:     sunAt,
			Docs:         guide,
		},
	})
	h := newHarness(t)
	// Restore BEFORE the first GET /openapi.json so lazy construction must use the
	// deprecation table snapshotted during api.New, not the later global state.
	restore()

	const callers = 4
	var wg sync.WaitGroup
	errs := make([]string, callers)
	for i := range callers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			rec := rawGet(h, "/openapi.json", "", nil)
			if rec.Code != http.StatusOK {
				errs[idx] = "status != 200"
				return
			}
			doc := decodeDoc(t, rec)
			paths, _ := doc["paths"].(map[string]any)
			agents, _ := paths["/v1/agents"].(map[string]any)
			get, _ := agents["get"].(map[string]any)
			if get["deprecated"] != true {
				errs[idx] = "missing deprecated: true"
				return
			}
			if get["x-deprecated-at"] != "2026-06-01T00:00:00Z" {
				errs[idx] = "unexpected x-deprecated-at"
				return
			}
			if get["x-sunset-at"] != "2028-06-01T00:00:00Z" {
				errs[idx] = "unexpected x-sunset-at"
				return
			}
			if get["x-migration-guide"] != guide {
				errs[idx] = "unexpected x-migration-guide"
				return
			}
		}(i)
	}
	wg.Wait()
	for i, msg := range errs {
		if msg != "" {
			t.Fatalf("caller %d: %s", i, msg)
		}
	}
}
