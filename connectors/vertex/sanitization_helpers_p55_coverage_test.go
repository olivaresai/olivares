// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package vertex

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestSanitizationRAIFilterResultUnmarshalJSONP55(t *testing.T) {
	var bad sanitizationRAIFilterResult
	if err := json.Unmarshal([]byte(`{bad`), &bad); err == nil {
		t.Fatal("expected error for malformed JSON")
	}

	var byMap sanitizationRAIFilterResult
	mapJSON := `{"matchState":"NO_MATCH_FOUND","raiFilterTypeResults":{"harassment":{"matchState":"MATCH_FOUND"},"hate_speech":{"matchState":"NO_MATCH_FOUND"}}}`
	if err := json.Unmarshal([]byte(mapJSON), &byMap); err != nil {
		t.Fatalf("unmarshal map shape: %v", err)
	}
	wantNested := []string{"MATCH_FOUND", "NO_MATCH_FOUND"}
	if !reflect.DeepEqual(byMap.NestedMatchState, wantNested) {
		t.Fatalf("NestedMatchState = %v, want %v", byMap.NestedMatchState, wantNested)
	}
	if !byMap.matched() {
		t.Fatal("expected matched() true when nested state has MATCH_FOUND")
	}

	var byList sanitizationRAIFilterResult
	listJSON := `{"matchState":"NO_MATCH_FOUND","raiFilterTypeResults":[{"matchState":"NO_MATCH_FOUND"},{"matchState":"match_found"}]}`
	if err := json.Unmarshal([]byte(listJSON), &byList); err != nil {
		t.Fatalf("unmarshal list shape: %v", err)
	}
	if len(byList.NestedMatchState) != 2 || !byList.matched() {
		t.Fatalf("expected list shape to match, got %+v", byList)
	}

	var empty sanitizationRAIFilterResult
	if err := json.Unmarshal([]byte(`{"matchState":"NO_MATCH_FOUND"}`), &empty); err != nil {
		t.Fatalf("unmarshal empty nested: %v", err)
	}
	if empty.matched() {
		t.Fatal("expected empty RAI filter result not to match")
	}
}

func TestSanitizationResultMatchedFiltersAndTaxonomyP55(t *testing.T) {
	var empty sanitizationResult
	if got := empty.matchedFilterNames(); got != nil {
		t.Fatalf("expected nil for empty FilterResults, got %v", got)
	}
	if llm, asi := empty.taxonomy(nil); llm != nil || asi != nil {
		t.Fatalf("expected nil taxonomy for empty matchedFilters, got (%v, %v)", llm, asi)
	}

	res := sanitizationResult{
		FilterResults: map[string]sanitizationFilterResult{
			"sdp":          {SDPFilterResult: sanitizationSimpleResult{MatchState: "MATCH_FOUND"}},
			"pi_jailbreak": {PIAndJailbreakFilterResult: sanitizationSimpleResult{MatchState: " match_found "}},
			"uri":          {MaliciousURIFilterResult: sanitizationSimpleResult{MatchState: "MATCH_FOUND"}},
			"clean":        {VirusScanFilterResult: sanitizationSimpleResult{MatchState: "NO_MATCH_FOUND"}},
		},
	}
	gotNames := res.matchedFilterNames()
	wantNames := []string{"pi_jailbreak", "sdp", "uri"}
	if !reflect.DeepEqual(gotNames, wantNames) {
		t.Fatalf("matchedFilterNames() = %v, want %v", gotNames, wantNames)
	}

	llm, asi := res.taxonomy(gotNames)
	if !reflect.DeepEqual(llm, []string{"LLM01:2025", "LLM02:2025"}) {
		t.Fatalf("taxonomy llm = %v, want [LLM01:2025 LLM02:2025]", llm)
	}
	if !reflect.DeepEqual(asi, []string{"ASI01"}) {
		t.Fatalf("taxonomy asi = %v, want [ASI01]", asi)
	}

	if sortedSet(nil) != nil || sortedSet(map[string]struct{}{}) != nil {
		t.Fatal("expected nil for empty sortedSet")
	}
}

func TestSanitizationSubjectRefFingerprintAndHelpersP55(t *testing.T) {
	src := &Source{cfg: config{project: "proj-alpha"}}
	if got := src.sanitizationSubjectRef("tmpl-1", "cont-1", "us-central1"); got != "tmpl-1" {
		t.Fatalf("templateID priority = %q, want tmpl-1", got)
	}
	if got := src.sanitizationSubjectRef("", "cont-1", "us-central1"); got != "cont-1/us-central1" {
		t.Fatalf("container/location fallback = %q", got)
	}
	if got := src.sanitizationSubjectRef("", "cont-1", ""); got != "projects/proj-alpha" {
		t.Fatalf("projectRef fallback = %q, want projects/proj-alpha", got)
	}
	if got := (&Source{}).projectRef(); got != "vertex" {
		t.Fatalf("empty projectRef() = %q, want vertex", got)
	}

	entry := sanitizationLogEntry{
		InsertID: "ins-1",
		LogName:  "projects/proj-alpha/logs/modelarmor",
		Labels: map[string]string{
			"modelarmor.googleapis.com/client_name":           "cli",
			"modelarmor.googleapis.com/client_correlation_id": "corr-9",
		},
		JSONPayload: sanitizationJSONPayload{
			SanitizationVerdict:       "BLOCKED",
			SanitizationVerdictReason: "POLICY",
			SanitizationResult:        sanitizationResult{InvocationResult: "SUCCESS"},
		},
	}
	fp := sanitizationFingerprint(entry, []string{"pi", "sdp"}, "t1", "us", "c1")
	if !strings.Contains(fp, "insert_id=ins-1") || !strings.Contains(fp, "matched_filters=pi,sdp") || !strings.Contains(fp, "client_correlation_id=corr-9") {
		t.Fatalf("unexpected fingerprint: %q", fp)
	}

	if sanitizationOutcome(true, true) != "block" || sanitizationOutcome(false, true) != "match" || sanitizationOutcome(false, false) != "no_match" {
		t.Fatal("unexpected sanitizationOutcome results")
	}
	if sanitizeOperation("  SanitizeUserPrompt ", "fallback") != "sanitizeuserprompt" || sanitizeOperation("   ", "fallback") != "fallback" {
		t.Fatal("unexpected sanitizeOperation results")
	}
	if !isMatchFound(" match_found ") || isMatchFound("NO_MATCH_FOUND") {
		t.Fatal("unexpected isMatchFound results")
	}
	if !containsOpen("  block_input ", "BLOCK") || containsOpen("allow", "BLOCK") {
		t.Fatal("unexpected containsOpen results")
	}
}

func TestVertexURLStatusAndSanitizationMetricsP55(t *testing.T) {
	q := url.Values{"pageSize": {"50"}}
	if got := joinURL("https://logging.googleapis.com/", "/v2/entries:list", q); got != "https://logging.googleapis.com/v2/entries:list?pageSize=50" {
		t.Fatalf("joinURL with query = %q", got)
	}
	if got := joinURL("https://logging.googleapis.com///", "/v2/entries:list", nil); got != "https://logging.googleapis.com/v2/entries:list" {
		t.Fatalf("joinURL without query = %q", got)
	}

	se := &statusError{method: http.MethodGet, path: "/v1/models", status: http.StatusNotFound}
	if got := se.Error(); got != "vertex: GET /v1/models returned status 404" {
		t.Fatalf("statusError.Error() = %q", got)
	}
	wrapped := fmt.Errorf("outer: %w", se)
	if !isStatus(wrapped, http.StatusNotFound) || isStatus(wrapped, http.StatusForbidden) {
		t.Fatal("unexpected isStatus behavior on wrapped statusError")
	}
	if isStatus(errors.New("plain"), http.StatusNotFound) || isStatus(nil, http.StatusNotFound) {
		t.Fatal("expected isStatus false for non-statusError")
	}

	at := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	src := &Source{cfg: config{project: "proj-alpha"}}
	counts := map[sanitizationMetricKey]int64{
		{verdict: "match", operation: "b"}:    2,
		{verdict: "block", operation: "z"}:    5,
		{verdict: "block", operation: "a"}:    1,
		{verdict: "no_match", operation: "c"}: 0,
	}
	samples := src.sanitizationMetricSamples(counts, at)
	if len(samples) != 3 {
		t.Fatalf("len(samples) = %d, want 3 (zero count dropped)", len(samples))
	}
	if samples[0].Dimensions["verdict"] != "block" || samples[0].Dimensions["operation"] != "a" || samples[0].Value != 1 {
		t.Fatalf("unexpected samples[0]: %+v", samples[0])
	}
	if samples[1].Dimensions["verdict"] != "block" || samples[1].Dimensions["operation"] != "z" || samples[1].Value != 5 {
		t.Fatalf("unexpected samples[1]: %+v", samples[1])
	}
	if samples[2].Dimensions["verdict"] != "match" || samples[2].Dimensions["operation"] != "b" || samples[2].Value != 2 {
		t.Fatalf("unexpected samples[2]: %+v", samples[2])
	}
}
