// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"sort"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
)

// : 408 request_abandoned is the transport's answer, not a route's. The engine answers
// it on every route of both documents (core/api abandoned.go sits in the global middleware
// chain, ahead of authenticate): a request whose caller leaves during the credential read is
// answered 408 where it would have been 401. So every operation of both published documents
// lists it, also one that publishes a response set of its own; a document that left it out
// would tell a client that route never answers it.
func TestEveryOperationPublishesTheAbandonedRequestAnswer(t *testing.T) {
	beta, err := moduleOpenAPIDocument()
	if err != nil {
		t.Fatal(err)
	}
	for _, doc := range []struct {
		name string
		doc  map[string]any
	}{{"openapi.json", api.OpenAPIDocument()}, {"openapi.beta.json", beta}} {
		paths, _ := doc.doc["paths"].(map[string]any)
		operations := 0
		var missing []string
		for path, rawItem := range paths {
			item, _ := rawItem.(map[string]any)
			for method, rawOp := range item {
				op, _ := rawOp.(map[string]any)
				responses, ok := op["responses"].(map[string]any)
				if !ok {
					continue // the path item's parameters, not an operation
				}
				operations++
				if _, ok := responses["408"]; !ok {
					missing = append(missing, strings.ToUpper(method)+" "+path)
				}
			}
		}
		if operations < 100 {
			t.Fatalf("%s: %d operations found; this test would pass on almost nothing", doc.name, operations)
		}
		if len(missing) > 0 {
			sort.Strings(missing)
			t.Errorf("%s: %d of %d operations do not publish the 408 every route can answer:\n%s",
				doc.name, len(missing), operations, strings.Join(missing, "\n"))
		}
	}
}
