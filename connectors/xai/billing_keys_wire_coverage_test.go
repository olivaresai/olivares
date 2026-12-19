// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package xai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/sdk/model"
)

type covXAIDoer func(*http.Request) (*http.Response, error)

func (f covXAIDoer) Do(r *http.Request) (*http.Response, error) { return f(r) }

type covXAISink struct {
	obs []model.Observation
}

func (s *covXAISink) Emit(_ context.Context, o model.Observation) error {
	s.obs = append(s.obs, o)
	return nil
}

func covXAIResp(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestCoverage_XAIWireFlexTypesAndACLs(t *testing.T) {
	var b flexBool
	for _, tc := range []struct {
		raw  string
		want bool
	}{
		{`true`, true},
		{`"true"`, true},
		{`false`, false},
		{`"false"`, false},
		{`"not-a-bool"`, false},
	} {
		if err := json.Unmarshal([]byte(tc.raw), &b); err != nil {
			t.Fatalf("flexBool(%s): %v", tc.raw, err)
		}
		if bool(b) != tc.want {
			t.Errorf("flexBool(%s) = %v, want %v", tc.raw, bool(b), tc.want)
		}
	}

	var n flexInt
	for _, tc := range []struct {
		raw  string
		want int
	}{
		{`1200`, 1200},
		{`"600"`, 600},
		{`null`, 0},
		{`""`, 0},
		{`"bad"`, 0},
	} {
		if err := json.Unmarshal([]byte(tc.raw), &n); err != nil {
			t.Fatalf("flexInt(%s): %v", tc.raw, err)
		}
		if int(n) != tc.want {
			t.Errorf("flexInt(%s) = %d, want %d", tc.raw, int(n), tc.want)
		}
	}

	k := xaiAPIKey{
		ACLSnake: []string{"api-key:model:grok-3", ""},
		ACLCamel: []string{"api-key:model:grok-3", "api-key:endpoint:*"},
		ACLPlain: []string{"api-key:endpoint:*", "api-key:model:*"},
	}
	acls := k.acls()
	if len(acls) != 3 || acls[0] != "api-key:model:grok-3" || acls[1] != "api-key:endpoint:*" || acls[2] != "api-key:model:*" {
		t.Errorf("merged acls = %v", acls)
	}
}

func TestCoverage_XAIDecimalParsingAndKeyHelpers(t *testing.T) {
	if f, ok := decimalStringToFloat(" 12.34 "); !ok || f != 12.34 {
		t.Errorf("decimalStringToFloat valid = %v, %v", f, ok)
	}
	for _, bad := range []string{"", "   ", "-1.0", "NaN", "abc"} {
		if _, ok := decimalStringToFloat(bad); ok {
			t.Errorf("decimalStringToFloat(%q) should fail", bad)
		}
	}
	if got := decimalStringToMicroUSD("1.234567"); got != 1_234_567 {
		t.Errorf("decimalStringToMicroUSD = %d, want 1234567", got)
	}
	if got := decimalStringToMicroUSD("-5"); got != 0 {
		t.Errorf("negative decimalStringToMicroUSD = %d, want 0", got)
	}

	now := time.Date(2026, 7, 15, 0, 0, 0, 0, time.UTC)
	s := New()
	s.now = func() time.Time { return now }
	s.keyMaxAge = 30 * 24 * time.Hour

	oldKey := xaiAPIKey{
		APIKeyID:    "key-old",
		Name:        "legacy",
		RedactedKey: "xai-a**z",
		UserID:      "usr-1",
		TeamID:      "team-1",
		CreateTime:  "2026-05-01T00:00:00Z",
		ExpireTime:  "2027-05-01T00:00:00Z",
		ACLCamel:    []string{"api-key:endpoint:*"},
		TPM:         10000,
		QPS:         10,
		QPM:         600,
	}
	if rf, ok := s.rotationFinding(oldKey, now); !ok || rf.Kind != "governance" || rf.Severity != model.SeverityMedium {
		t.Errorf("expected rotationFinding for old key: ok=%v f=%+v", ok, rf)
	}
	if _, ok := s.rotationFinding(xaiAPIKey{CreateTime: "2026-07-10T00:00:00Z"}, now); ok {
		t.Error("fresh key must not emit rotationFinding")
	}
	if _, ok := s.rotationFinding(xaiAPIKey{CreateTime: "2026-08-01T00:00:00Z"}, now); ok {
		t.Error("future CreateTime must not emit rotationFinding")
	}
	if bf, ok := s.broadACLFinding(oldKey, now); !ok || bf.Kind != "posture" || bf.SubjectKind != subjectACL {
		t.Errorf("expected broadACLFinding: ok=%v f=%+v", ok, bf)
	}
	if _, ok := s.broadACLFinding(xaiAPIKey{ACLSnake: []string{"api-key:model:grok-3"}}, now); ok {
		t.Error("scoped ACL must not emit broadACLFinding")
	}
	if q := oldKey.quotaDetail(); q != "tpm=10000 qps=10 qpm=600" {
		t.Errorf("quotaDetail = %q", q)
	}

	unavail := s.keysUnavailableFinding("team-1")
	if unavail.Kind != "posture" || unavail.SubjectKind != subjectAPIKey {
		t.Errorf("keysUnavailableFinding = %+v", unavail)
	}

	inv := keyInventory([]xaiAPIKey{
		oldKey,
		{APIKeyID: "key-dis", Disabled: true},
	})
	if len(inv) != 2 || inv[0].Status != "active" || inv[0].Hint != "xai-a**z" || inv[1].Status != "disabled" {
		t.Errorf("keyInventory = %+v", inv)
	}
}

func TestCoverage_XAIGatherBillingAndKeyPosture(t *testing.T) {
	now := time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC)
	s := New()
	s.now = func() time.Time { return now }
	s.lowBalanceUSD = 50.0
	s.keyMaxAge = 30 * 24 * time.Hour
	s.mgmtClient = modelprovider.NewClient("https://mgmt.example.test", covXAIDoer(func(r *http.Request) (*http.Response, error) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/invoices"):
			return covXAIResp(http.StatusOK, `{"invoices":[
				{"invoiceNumber":"INV-PEND","invoiceStatus":"PENDING","lines":[{"amount":"5.00"}]},
				{"invoiceNumber":"INV-001","invoiceStatus":"PAID","createTime":"2026-06-30T00:00:00Z","lines":[{"amount":"0"},{"amount":"12.50"}]}
			]}`), nil
		case strings.HasSuffix(r.URL.Path, "/postpaid/invoice/preview"):
			return covXAIResp(http.StatusOK, `{"coreInvoice":{"lines":[{"amount":"3.25"}]}}`), nil
		case strings.HasSuffix(r.URL.Path, "/prepaid/balance"):
			return covXAIResp(http.StatusOK, `{"total":{"val":"10.00"}}`), nil
		case strings.HasSuffix(r.URL.Path, "/postpaid/spending-limits"):
			return covXAIResp(http.StatusOK, `{"spendingLimits":{"effectiveSl":{"val":"0"},"effectiveHardSl":{"val":""}}}`), nil
		case strings.HasSuffix(r.URL.Path, "/api-keys"):
			if r.URL.Query().Get("paginationToken") == "" {
				return covXAIResp(http.StatusOK, `{"apiKeys":[{"apiKeyId":"k1","disabled":"true"}],"paginationToken":"p2"}`), nil
			}
			return covXAIResp(http.StatusOK, `{"apiKeys":[{"apiKeyId":"k2","createTime":"2026-01-01T00:00:00Z","acl_strings":["api-key:model:*"]}],"paginationToken":""}`), nil
		default:
			return covXAIResp(http.StatusNotFound, `{}`), nil
		}
	}), modelprovider.AuthBearer, "mgmt-tok", nil)

	sink := &covXAISink{}
	if err := s.gatherBilling(context.Background(), sink, "team-1"); err != nil {
		t.Fatalf("gatherBilling: %v", err)
	}
	// Expect: 1 billed invoice sample + 1 estimated preview sample + 1 low-balance posture + 1 no-limit posture = 4.
	if len(sink.obs) != 4 {
		t.Fatalf("expected 4 billing observations, got %d: %+v", len(sink.obs), sink.obs)
	}
	billed := sink.obs[0].(model.CostSample)
	if billed.Provenance != model.ProvenanceBilled || billed.CostMicroUSD != 12_500_000 || billed.SessionRef != "INV-001" {
		t.Errorf("unexpected billed sample: %+v", billed)
	}
	est := sink.obs[1].(model.CostSample)
	if est.Provenance != model.ProvenanceEstimated || est.CostMicroUSD != 3_250_000 || est.SessionRef != "preview" {
		t.Errorf("unexpected preview sample: %+v", est)
	}
	bal := sink.obs[2].(model.FindingReport)
	if bal.Kind != "posture" || bal.Severity != model.SeverityMedium || bal.SubjectKind != subjectBalance {
		t.Errorf("unexpected low-balance finding: %+v", bal)
	}
	lim := sink.obs[3].(model.FindingReport)
	if lim.Kind != "posture" || lim.Severity != model.SeverityLow || lim.SubjectKind != subjectSpendCap {
		t.Errorf("unexpected spending-limit finding: %+v", lim)
	}

	keySink := &covXAISink{}
	if err := s.gatherKeyPosture(context.Background(), keySink, "team-1"); err != nil {
		t.Fatalf("gatherKeyPosture: %v", err)
	}
	// k1 is disabled (skipped); k2 emits rotation + broad ACL = 2 findings.
	if len(keySink.obs) != 2 {
		t.Fatalf("expected 2 key posture findings, got %d: %+v", len(keySink.obs), keySink.obs)
	}

	// 403 on api-keys degrades to keysUnavailableFinding.
	sUnavail := New()
	sUnavail.now = func() time.Time { return now }
	sUnavail.mgmtClient = modelprovider.NewClient("https://mgmt.example.test", covXAIDoer(func(r *http.Request) (*http.Response, error) {
		return covXAIResp(http.StatusForbidden, `{"error":"forbidden"}`), nil
	}), modelprovider.AuthBearer, "mgmt-tok", nil)
	unavailSink := &covXAISink{}
	if err := sUnavail.gatherKeyPosture(context.Background(), unavailSink, "team-1"); err != nil {
		t.Fatalf("gatherKeyPosture 403: %v", err)
	}
	if len(unavailSink.obs) != 1 || unavailSink.obs[0].(model.FindingReport).SubjectKind != subjectAPIKey {
		t.Errorf("expected keysUnavailableFinding, got %+v", unavailSink.obs)
	}
}
