// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestIAMMemberNameAndSortItemsP42(t *testing.T) {
	t.Parallel()

	if got := (iamMember{RoleName: "r1", UserName: "u1", PolicyName: "p1"}).name(); got != "r1" {
		t.Errorf("RoleName precedence = %q, want r1", got)
	}
	if got := (iamMember{UserName: "u1", PolicyName: "p1"}).name(); got != "u1" {
		t.Errorf("UserName precedence = %q, want u1", got)
	}
	if got := (iamMember{PolicyName: "p1"}).name(); got != "p1" {
		t.Errorf("PolicyName fallback = %q, want p1", got)
	}
	if got := (iamMember{}).name(); got != "" {
		t.Errorf("empty iamMember.name() = %q, want empty", got)
	}

	items := []iamItem{
		{name: "z-role", arn: "arn:aws:iam::123:role/b"},
		{name: "b-role", arn: "arn:aws:iam::123:role/a"},
		{name: "a-role", arn: "arn:aws:iam::123:role/a"},
	}
	sortItems(items)
	if items[0].name != "a-role" || items[1].name != "b-role" || items[2].name != "z-role" {
		t.Fatalf("sortItems order = %+v, want [a-role b-role z-role]", items)
	}
}

func TestCloudTrailAttributePrincipalAndParseEventTimeP42(t *testing.T) {
	t.Parallel()

	p1, c1 := attributePrincipal(ctUserIdentity{Type: "IAMUser", ARN: "arn:aws:iam::123:user/alice"})
	if p1 != "arn:aws:iam::123:user/alice" || c1 != model.ConfidenceAttributed {
		t.Errorf("IAMUser = (%q, %v), want attributed", p1, c1)
	}

	p2, c2 := attributePrincipal(ctUserIdentity{Type: "assumedrole", ARN: "arn:aws:sts::123:assumed-role/r/s"})
	if p2 != "arn:aws:sts::123:assumed-role/r/s" || c2 != model.ConfidenceApproximate {
		t.Errorf("AssumedRole = (%q, %v), want approximate", p2, c2)
	}

	var uiIssuer ctUserIdentity
	uiIssuer.SessionContext.SessionIssuer.ARN = "arn:aws:iam::123:role/issuer"
	p3, c3 := attributePrincipal(uiIssuer)
	if p3 != "arn:aws:iam::123:role/issuer" || c3 != model.ConfidenceApproximate {
		t.Errorf("SessionIssuer = (%q, %v), want approximate", p3, c3)
	}

	p4, c4 := attributePrincipal(ctUserIdentity{Type: "AWSService"})
	if p4 != "AWSService" || c4 != model.ConfidenceApproximate {
		t.Errorf("Type fallback = (%q, %v), want AWSService/approximate", p4, c4)
	}

	p5, c5 := attributePrincipal(ctUserIdentity{})
	if p5 != "unknown" || c5 != model.ConfidenceApproximate {
		t.Errorf("empty identity = (%q, %v), want unknown/approximate", p5, c5)
	}

	fallback := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	if got := parseEventTime("2026-06-01T12:00:00+02:00", 1700000000, fallback); !got.Equal(fallback) || got.Location() != time.UTC {
		t.Errorf("RFC3339 with offset = %v, want %v UTC", got, fallback)
	}
	if got := parseEventTime("not-rfc3339", 1700000000.5, fallback); got.Unix() != 1700000000 || got.Nanosecond() != 500000000 {
		t.Errorf("unix fallback = %v, want 1700000000.5s", got)
	}
	if got := parseEventTime("", 0, fallback); !got.Equal(fallback) {
		t.Errorf("zero unix fallback = %v, want %v", got, fallback)
	}
}

func TestMapCloudTrailEventEdgeCasesP42(t *testing.T) {
	t.Parallel()

	fb := time.Date(2026, 6, 2, 0, 0, 0, 0, time.UTC)

	if _, ok := mapCloudTrailEvent(lookupEvent{CloudTrailEvent: "{bad"}, fb); ok {
		t.Error("invalid JSON should be skipped")
	}
	if _, ok := mapCloudTrailEvent(lookupEvent{CloudTrailEvent: `{"eventSource":"s3.amazonaws.com","eventName":"GetObject","eventCategory":"data"}`}, fb); ok {
		t.Error("Data-category event should be skipped")
	}
	if _, ok := mapCloudTrailEvent(lookupEvent{CloudTrailEvent: `{"eventSource":"","eventName":"ListBuckets"}`}, fb); ok {
		t.Error("missing eventSource should be skipped")
	}
	if _, ok := mapCloudTrailEvent(lookupEvent{CloudTrailEvent: `{"eventSource":"s3.amazonaws.com","eventName":""}`}, fb); ok {
		t.Error("missing eventName should be skipped")
	}

	eUnknown, ok := mapCloudTrailEvent(lookupEvent{
		CloudTrailEvent: `{"eventSource":"iam.amazonaws.com","eventName":"ListRoles","userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::123:user/u"}}`,
	}, fb)
	if !ok || eUnknown.Mode != model.ModeUnknown {
		t.Errorf("omitted readOnly: ok=%v mode=%v, want ModeUnknown", ok, eUnknown.Mode)
	}

	eRead, ok := mapCloudTrailEvent(lookupEvent{
		CloudTrailEvent: `{"eventSource":"iam.amazonaws.com","eventName":"GetRole","readOnly":true,"userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::123:user/u"}}`,
	}, fb)
	if !ok || eRead.Mode != model.ModeRead {
		t.Errorf("readOnly=true: ok=%v mode=%v, want ModeRead", ok, eRead.Mode)
	}

	eWrite, ok := mapCloudTrailEvent(lookupEvent{
		CloudTrailEvent: `{"eventSource":"iam.amazonaws.com","eventName":"CreateRole","readOnly":false,"userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::123:user/u"}}`,
	}, fb)
	if !ok || eWrite.Mode != model.ModeWrite {
		t.Errorf("readOnly=false: ok=%v mode=%v, want ModeWrite", ok, eWrite.Mode)
	}
}

func TestBedrockGuardrailHelpersAndReqPathP42(t *testing.T) {
	t.Parallel()

	c, tp, w, pii, g := guardrailPolicyCounts(getGuardrailResponse{})
	if c != 0 || tp != 0 || w != 0 || pii != 0 || g != 0 {
		t.Errorf("empty guardrail counts = (%d,%d,%d,%d,%d), want all 0", c, tp, w, pii, g)
	}
	if guardrailHasPromptAttack(getGuardrailResponse{}) {
		t.Error("empty guardrail should not report PROMPT_ATTACK")
	}

	gr := getGuardrailResponse{
		Status: "READY",
		ContentPolicy: &struct {
			Filters []struct {
				Type string `json:"type"`
			} `json:"filters"`
		}{
			Filters: []struct {
				Type string `json:"type"`
			}{{Type: "HATE"}, {Type: "prompt_attack"}},
		},
		TopicPolicy: &struct {
			Topics []struct {
				Name string `json:"name"`
			} `json:"topics"`
		}{
			Topics: []struct {
				Name string `json:"name"`
			}{{Name: "finance"}},
		},
		WordPolicy: &struct {
			Words            []struct{} `json:"words"`
			ManagedWordLists []struct{} `json:"managedWordLists"`
		}{
			Words:            make([]struct{}, 2),
			ManagedWordLists: make([]struct{}, 1),
		},
		SensitiveInformationPolicy: &struct {
			PiiEntities []struct{} `json:"piiEntities"`
			Regexes     []struct{} `json:"regexes"`
		}{
			PiiEntities: make([]struct{}, 3),
			Regexes:     make([]struct{}, 2),
		},
		ContextualGroundingPolicy: &struct {
			Filters []struct{} `json:"filters"`
		}{
			Filters: make([]struct{}, 1),
		},
	}

	c, tp, w, pii, g = guardrailPolicyCounts(gr)
	if c != 2 || tp != 1 || w != 3 || pii != 5 || g != 1 {
		t.Errorf("populated counts = (%d,%d,%d,%d,%d), want (2,1,3,5,1)", c, tp, w, pii, g)
	}
	if !guardrailHasPromptAttack(gr) {
		t.Error("case-insensitive prompt_attack filter should be detected")
	}

	if got := reqPathForError("/guardrails?maxResults=100&nextToken=secret-cursor"); got != "/guardrails" {
		t.Errorf("reqPathForError with query = %q, want /guardrails", got)
	}
	if got := reqPathForError("/logging/modelinvocations"); got != "/logging/modelinvocations" {
		t.Errorf("reqPathForError without query = %q", got)
	}
}

func TestIAMCallErrorPathsP42(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("Action") {
		case "ListRoles":
			http.Error(w, "denied", http.StatusForbidden)
		case "ListUsers":
			_, _ = w.Write([]byte(`<not-valid-xml`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	src := &Source{
		cfg: config{
			iamEndpoint: srv.URL,
			creds:       awsCreds{akid: "AKIA" + "IOSFODNN7EXAMPLE", secret: "test-secret-key"},
			policyScope: "Local",
		},
		client: srv.Client(),
	}

	if _, err := src.listRoles(context.Background()); err == nil || !strings.Contains(err.Error(), "status 403") {
		t.Errorf("listRoles 403 err = %v, want status 403", err)
	}
	if _, err := src.listUsers(context.Background()); err == nil || !strings.Contains(err.Error(), "decode ListUsers") {
		t.Errorf("listUsers bad XML err = %v, want decode error", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := src.listPolicies(ctx); err == nil {
		t.Error("listPolicies with canceled ctx should fail")
	}
}
