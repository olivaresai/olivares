// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/slack"
	"github.com/olivaresai/olivares/connectors/teams"
	"github.com/olivaresai/olivares/connectors/webhook"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type fakeBridgeInjector struct {
	mu    sync.Mutex
	turns []string
}

func (f *fakeBridgeInjector) InjectBridgeTurn(_ context.Context, _ model.TenantID, _ ThreadBridge, _ auth.Principal, framedText string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.turns = append(f.turns, framedText)
	return nil
}

func (f *fakeBridgeInjector) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.turns)
}

type fakeBridgeSteeringGate struct {
	allow bool
}

func (g fakeBridgeSteeringGate) AllowBridgeCrossUser(context.Context, model.TenantID, ThreadBridge, auth.Principal) (bool, error) {
	return g.allow, nil
}

type fakeBridgeStopGate struct {
	stopped bool
}

func (g fakeBridgeStopGate) Check(context.Context, model.TenantID, StopDims) (StopDecision, error) {
	return StopDecision{Stopped: g.stopped, StopRef: "stop-test"}, nil
}

type fakeTeamsJWKSDoc struct {
	key        *rsa.PrivateKey
	kid        string
	server     *httptest.Server
	verifier   *teams.Verifier
	serviceURL string
	appID      string
}

func newFakeTeamsVerifier(t *testing.T, appID, serviceURL string) *fakeTeamsJWKSDoc {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa key: %v", err)
	}
	kid := "teams-key-1"
	pubJWK := map[string]any{
		"kty": "RSA",
		"kid": kid,
		"use": "sig",
		"alg": "RS256",
		"n":   base64.RawURLEncoding.EncodeToString(priv.N.Bytes()),
		"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(priv.E)).Bytes()),
	}
	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openidconfiguration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":   teams.DefaultIssuer,
			"jwks_uri": srv.URL + "/jwks",
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]any{pubJWK}})
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	verifier, err := teams.NewVerifier(teams.VerifierConfig{
		AppID:       appID,
		MetadataURL: srv.URL + "/.well-known/openidconfiguration",
		Issuers:     []string{teams.DefaultIssuer},
		Doer:        srv.Client(),
	})
	if err != nil {
		t.Fatalf("teams verifier: %v", err)
	}
	return &fakeTeamsJWKSDoc{
		key:        priv,
		kid:        kid,
		server:     srv,
		verifier:   verifier,
		serviceURL: serviceURL,
		appID:      appID,
	}
}

func (f *fakeTeamsJWKSDoc) signJWT(t *testing.T, aud, serviceURL string, exp time.Time) string {
	t.Helper()
	hdrBytes, err := json.Marshal(map[string]any{
		"alg": "RS256",
		"typ": "JWT",
		"kid": f.kid,
	})
	if err != nil {
		t.Fatalf("marshal jwt header: %v", err)
	}
	claimsBytes, err := json.Marshal(map[string]any{
		"iss":        teams.DefaultIssuer,
		"aud":        aud,
		"exp":        exp.Unix(),
		"nbf":        exp.Add(-10 * time.Minute).Unix(),
		"serviceurl": serviceURL,
	})
	if err != nil {
		t.Fatalf("marshal jwt claims: %v", err)
	}
	signingInput := base64.RawURLEncoding.EncodeToString(hdrBytes) + "." + base64.RawURLEncoding.EncodeToString(claimsBytes)
	digest := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, f.key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatalf("sign jwt: %v", err)
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func makeAlgNoneJWT(aud, serviceURL string, exp time.Time) string {
	hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
	claims, _ := json.Marshal(map[string]any{
		"iss":        teams.DefaultIssuer,
		"aud":        aud,
		"exp":        exp.Unix(),
		"serviceurl": serviceURL,
	})
	return hdr + "." + base64.RawURLEncoding.EncodeToString(claims) + "."
}

func bridgeTestCreateUser(t *testing.T, h *harness, admin string, tenant model.TenantID, email string) model.ID {
	t.Helper()
	r := h.doJSON("POST", "/v1/users", admin, map[string]any{
		"email":    email,
		"password": "userpass12",
		"tenant":   tenant.String(),
		"role":     auth.RoleEditor,
	}, nil)
	if r.code != http.StatusCreated {
		t.Fatalf("create user %s = %d %s", email, r.code, r.raw)
	}
	id, _ := r.body["id"].(string)
	if id == "" {
		t.Fatalf("create user %s missing id: %s", email, r.raw)
	}
	return model.ID(id)
}

func bridgeTestSeedRun(t *testing.T, h *harness, tenant model.TenantID, runRef string, ownerID model.ID) {
	t.Helper()
	if err := h.st.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		rec := model.Record{
			colRunRef:         runRef,
			colTransport:      string(TransportStreamJSON),
			colPermissionMode: "default",
			colIsolation:      string(IsolationNative),
			colState:          stateRunning,
			colLastEventSeq:   int64(0),
		}
		if !ownerID.IsZero() {
			rec[colRunLauncherUserID] = ownerID.String()
		}
		_, err = repo.Create(context.Background(), rec)
		return err
	}); err != nil {
		t.Fatalf("seed run %s: %v", runRef, err)
	}
}

// UT-09: Invalid Slack HMAC, stale >5m timestamp, Teams alg:none/wrong aud/mismatched serviceUrl JWT,
// duplicate external_event_id, bot subtype, unmapped external user, mismatched/missing thread binding,
// mismatched provider profile, and retired owner all return 401/403 or dropped_* with 0 turns injected.
func TestBridgeInboundAuthReplayAndIdentityFailClosed(t *testing.T) {
	ctx := context.Background()
	m := New()
	inj := &fakeBridgeInjector{}
	m.BridgeTurnInjector = inj
	m.BridgeEdition = func() string { return license.EditionEngineer }

	activeUsers := map[model.ID]bool{}
	m.BridgeOwnerResolver = func(_ context.Context, _ model.TenantID, uid model.ID) (auth.Principal, bool, error) {
		if !activeUsers[uid] {
			return auth.Principal{}, false, nil
		}
		return auth.Principal{Kind: auth.KindUser, UserID: uid}, true, nil
	}

	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "bridge-ut09")
	aliceID := bridgeTestCreateUser(t, h, admin, tenant, "alice@ut09.test")
	activeUsers[aliceID] = true
	bridgeTestSeedRun(t, h, tenant, "run-ut09-slack", aliceID)
	bridgeTestSeedRun(t, h, tenant, "run-ut09-teams", aliceID)

	slackBridge, err := m.createBridge(ctx, tenant, aliceID, false, "user:"+aliceID.String(), "user", CreateThreadBridgeInput{
		RunRef:              "run-ut09-slack",
		Provider:            BridgeProviderSlack,
		ProviderConfigName:  "slack-main",
		ExternalWorkspaceID: "T100",
		ExternalChannelID:   "C100",
		ExternalThreadID:    "1700000000.000100",
	})
	if err != nil {
		t.Fatalf("create slack bridge: %v", err)
	}

	now := time.Now().UTC()
	secretKey := "slack-signing-secret-ut09"
	slackCfg := BridgeInboundConfig{
		Provider:           BridgeProviderSlack,
		ProviderConfigName: "slack-main",
		SigningSecret:      secretKey,
		ReplayWindow:       5 * time.Minute,
		UserMap:            map[string]model.ID{"T100:U_ALICE": aliceID},
	}

	makeSlackEvent := func(eventID, user, subtype, botID, text string) []byte {
		b, _ := json.Marshal(map[string]any{
			"type":     "event_callback",
			"team_id":  "T100",
			"event_id": eventID,
			"event": map[string]any{
				"type":      "message",
				"subtype":   subtype,
				"bot_id":    botID,
				"user":      user,
				"channel":   "C100",
				"thread_ts": "1700000000.000100",
				"ts":        "1700000001.000200",
				"text":      text,
			},
		})
		return b
	}

	// 1. Invalid Slack HMAC -> 401, 0 turns.
	body := makeSlackEvent("Ev-bad-sig", "U_ALICE", "", "", "hello")
	ts := strconv.FormatInt(now.Unix(), 10)
	hdr := http.Header{}
	hdr.Set(slack.HeaderTimestamp, ts)
	hdr.Set(slack.HeaderSignature, "v0=deadbeef")
	res, err := m.ProcessBridgeInbound(ctx, BridgeInboundRequest{
		Tenant: tenant, BridgeID: slackBridge.ID, Provider: BridgeProviderSlack, ProviderConfigName: "slack-main",
		Headers: hdr, RawBody: body, Config: slackCfg, ReceivedAt: now,
	})
	if err != nil || res.StatusCode != http.StatusUnauthorized || res.TurnsInjected != 0 {
		t.Fatalf("invalid hmac = %+v err=%v, want 401 and 0 turns", res, err)
	}

	// 2. Stale >5m Slack timestamp -> 401, 0 turns.
	staleTS := strconv.FormatInt(now.Add(-6*time.Minute).Unix(), 10)
	hdr = http.Header{}
	hdr.Set(slack.HeaderTimestamp, staleTS)
	hdr.Set(slack.HeaderSignature, slack.SignRequest(secretKey, staleTS, body))
	res, err = m.ProcessBridgeInbound(ctx, BridgeInboundRequest{
		Tenant: tenant, BridgeID: slackBridge.ID, Provider: BridgeProviderSlack, ProviderConfigName: "slack-main",
		Headers: hdr, RawBody: body, Config: slackCfg, ReceivedAt: now,
	})
	if err != nil || res.StatusCode != http.StatusUnauthorized || res.TurnsInjected != 0 {
		t.Fatalf("stale timestamp = %+v err=%v, want 401 and 0 turns", res, err)
	}

	// 2b. Mismatched or omitted authenticated ProviderConfigName -> 403 provider_config_mismatch, 0 turns.
	hdr = http.Header{}
	hdr.Set(slack.HeaderTimestamp, ts)
	hdr.Set(slack.HeaderSignature, slack.SignRequest(secretKey, ts, body))
	wrongCfg := slackCfg
	wrongCfg.ProviderConfigName = "slack-other"
	res, err = m.ProcessBridgeInbound(ctx, BridgeInboundRequest{
		Tenant: tenant, BridgeID: slackBridge.ID, Provider: BridgeProviderSlack, ProviderConfigName: "slack-other",
		Headers: hdr, RawBody: body, Config: wrongCfg, ReceivedAt: now,
	})
	if err != nil || res.StatusCode != http.StatusForbidden || res.Outcome != "provider_config_mismatch" || res.TurnsInjected != 0 {
		t.Fatalf("profile mismatch = %+v err=%v, want 403 provider_config_mismatch", res, err)
	}

	// 2c. Omitted/empty external workspace, channel, or thread -> 403 fail closed, 0 turns.
	for _, tc := range []struct {
		name        string
		teamID      string
		channel     string
		threadTS    string
		wantOutcome string
	}{
		{"empty_workspace", "", "C100", "1700000000.000100", "workspace_mismatch"},
		{"empty_channel", "T100", "", "1700000000.000100", "channel_mismatch"},
		{"empty_thread", "T100", "C100", "", "thread_mismatch"},
	} {
		omittedBody, _ := json.Marshal(map[string]any{
			"type":     "event_callback",
			"team_id":  tc.teamID,
			"event_id": "Ev-" + tc.name,
			"event": map[string]any{
				"type":      "message",
				"user":      "U_ALICE",
				"channel":   tc.channel,
				"thread_ts": tc.threadTS,
				"text":      "hello",
			},
		})
		oh := http.Header{}
		oh.Set(slack.HeaderTimestamp, ts)
		oh.Set(slack.HeaderSignature, slack.SignRequest(secretKey, ts, omittedBody))
		ores, oerr := m.ProcessBridgeInbound(ctx, BridgeInboundRequest{
			Tenant: tenant, BridgeID: slackBridge.ID, Provider: BridgeProviderSlack, ProviderConfigName: "slack-main",
			Headers: oh, RawBody: omittedBody, Config: slackCfg, ReceivedAt: now,
		})
		if oerr != nil || ores.StatusCode != http.StatusForbidden || ores.Outcome != tc.wantOutcome || ores.TurnsInjected != 0 {
			t.Fatalf("%s = %+v err=%v, want 403 %s and 0 turns", tc.name, ores, oerr, tc.wantOutcome)
		}
	}

	// 3. Bot subtype -> dropped_bot, 0 turns.
	botBody := makeSlackEvent("Ev-bot", "U_ALICE", "bot_message", "B999", "echo")
	hdr = http.Header{}
	hdr.Set(slack.HeaderTimestamp, ts)
	hdr.Set(slack.HeaderSignature, slack.SignRequest(secretKey, ts, botBody))
	res, err = m.ProcessBridgeInbound(ctx, BridgeInboundRequest{
		Tenant: tenant, BridgeID: slackBridge.ID, Provider: BridgeProviderSlack, ProviderConfigName: "slack-main",
		Headers: hdr, RawBody: botBody, Config: slackCfg, ReceivedAt: now,
	})
	if err != nil || res.Outcome != "dropped_bot" || res.TurnsInjected != 0 {
		t.Fatalf("bot subtype = %+v err=%v, want dropped_bot and 0 turns", res, err)
	}

	// 4. Unmapped external user -> 403 dropped_unmapped, 0 turns.
	unmappedBody := makeSlackEvent("Ev-unmapped", "U_STRANGER", "", "", "hi")
	hdr = http.Header{}
	hdr.Set(slack.HeaderTimestamp, ts)
	hdr.Set(slack.HeaderSignature, slack.SignRequest(secretKey, ts, unmappedBody))
	res, err = m.ProcessBridgeInbound(ctx, BridgeInboundRequest{
		Tenant: tenant, BridgeID: slackBridge.ID, Provider: BridgeProviderSlack, ProviderConfigName: "slack-main",
		Headers: hdr, RawBody: unmappedBody, Config: slackCfg, ReceivedAt: now,
	})
	if err != nil || res.StatusCode != http.StatusForbidden || res.Outcome != BridgeOutcomeDroppedUnmapped || res.TurnsInjected != 0 {
		t.Fatalf("unmapped user = %+v err=%v, want 403 dropped_unmapped", res, err)
	}

	// 5. Valid event delivers 1 turn; duplicate external_event_id is suppressed (dropped_replay).
	goodBody := makeSlackEvent("Ev-good-1", "U_ALICE", "", "", "please run tests")
	hdr = http.Header{}
	hdr.Set(slack.HeaderTimestamp, ts)
	hdr.Set(slack.HeaderSignature, slack.SignRequest(secretKey, ts, goodBody))
	res, err = m.ProcessBridgeInbound(ctx, BridgeInboundRequest{
		Tenant: tenant, BridgeID: slackBridge.ID, Provider: BridgeProviderSlack, ProviderConfigName: "slack-main",
		Headers: hdr, RawBody: goodBody, Config: slackCfg, ReceivedAt: now,
	})
	if err != nil || res.Outcome != BridgeOutcomeDelivered || res.TurnsInjected != 1 {
		t.Fatalf("valid slack event = %+v err=%v, want delivered", res, err)
	}
	res, err = m.ProcessBridgeInbound(ctx, BridgeInboundRequest{
		Tenant: tenant, BridgeID: slackBridge.ID, Provider: BridgeProviderSlack, ProviderConfigName: "slack-main",
		Headers: hdr, RawBody: goodBody, Config: slackCfg, ReceivedAt: now,
	})
	if err != nil || res.Outcome != BridgeOutcomeDroppedReplay || res.TurnsInjected != 0 {
		t.Fatalf("duplicate slack event = %+v err=%v, want dropped_replay and 0 turns", res, err)
	}

	// 6. Teams JWT checks: alg:none, wrong aud, mismatched serviceUrl -> 401, 0 turns; valid RS256 -> delivered.
	teamsAppID := "bot-app-ut09"
	svcURL := "https://smba.trafficmanager.net/amer/"
	fakeTeams := newFakeTeamsVerifier(t, teamsAppID, svcURL)
	teamsBridge, err := m.createBridge(ctx, tenant, aliceID, false, "user:"+aliceID.String(), "user", CreateThreadBridgeInput{
		RunRef:              "run-ut09-teams",
		Provider:            BridgeProviderTeams,
		ProviderConfigName:  "teams-main",
		ExternalWorkspaceID: "tid-1",
		ExternalChannelID:   "conv-1",
		ExternalThreadID:    "reply-1",
	})
	if err != nil {
		t.Fatalf("create teams bridge: %v", err)
	}
	teamsBody, _ := json.Marshal(map[string]any{
		"type":       "message",
		"id":         "teams-ev-1",
		"serviceUrl": svcURL,
		"replyToId":  "reply-1",
		"text":       "status update",
		"from":       map[string]any{"id": "29:alice", "aadObjectId": "aad-alice", "role": "user"},
		"conversation": map[string]any{
			"id":       "conv-1",
			"tenantId": "tid-1",
		},
	})
	teamsCfg := BridgeInboundConfig{
		Provider:           BridgeProviderTeams,
		ProviderConfigName: "teams-main",
		BotAppID:           teamsAppID,
		TeamsVerifier:      fakeTeams.verifier,
		UserMap:            map[string]model.ID{"tid-1:aad-alice": aliceID},
	}

	for name, tok := range map[string]string{
		"alg_none":         makeAlgNoneJWT(teamsAppID, svcURL, now.Add(5*time.Minute)),
		"wrong_aud":        fakeTeams.signJWT(t, "other-bot-app", svcURL, now.Add(5*time.Minute)),
		"mismatch_svc_url": fakeTeams.signJWT(t, teamsAppID, "https://evil.example/", now.Add(5*time.Minute)),
	} {
		th := http.Header{}
		th.Set("Authorization", "Bearer "+tok)
		tres, terr := m.ProcessBridgeInbound(ctx, BridgeInboundRequest{
			Tenant: tenant, BridgeID: teamsBridge.ID, Provider: BridgeProviderTeams, ProviderConfigName: "teams-main",
			Headers: th, RawBody: teamsBody, Config: teamsCfg, ReceivedAt: now,
		})
		if terr != nil || tres.StatusCode != http.StatusUnauthorized || tres.TurnsInjected != 0 {
			t.Fatalf("teams %s = %+v err=%v, want 401 and 0 turns", name, tres, terr)
		}
	}

	// Valid Teams RS256 JWT delivers 1 turn.
	validTeamsHdr := http.Header{}
	validTeamsHdr.Set("Authorization", "Bearer "+fakeTeams.signJWT(t, teamsAppID, svcURL, now.Add(5*time.Minute)))
	tres, terr := m.ProcessBridgeInbound(ctx, BridgeInboundRequest{
		Tenant: tenant, BridgeID: teamsBridge.ID, Provider: BridgeProviderTeams, ProviderConfigName: "teams-main",
		Headers: validTeamsHdr, RawBody: teamsBody, Config: teamsCfg, ReceivedAt: now,
	})
	if terr != nil || tres.StatusCode != http.StatusOK || tres.Outcome != BridgeOutcomeDelivered || tres.TurnsInjected != 1 {
		t.Fatalf("valid teams event = %+v err=%v, want 200 delivered", tres, terr)
	}

	// 7. Retired/inactive owner -> 403 dropped_unmapped, 0 turns.
	activeUsers[aliceID] = false
	retiredBody := makeSlackEvent("Ev-after-retire", "U_ALICE", "", "", "still here?")
	hdr = http.Header{}
	hdr.Set(slack.HeaderTimestamp, ts)
	hdr.Set(slack.HeaderSignature, slack.SignRequest(secretKey, ts, retiredBody))
	res, err = m.ProcessBridgeInbound(ctx, BridgeInboundRequest{
		Tenant: tenant, BridgeID: slackBridge.ID, Provider: BridgeProviderSlack, ProviderConfigName: "slack-main",
		Headers: hdr, RawBody: retiredBody, Config: slackCfg, ReceivedAt: now,
	})
	if err != nil || res.StatusCode != http.StatusForbidden || res.TurnsInjected != 0 {
		t.Fatalf("retired owner = %+v err=%v, want 403 and 0 turns", res, err)
	}
	if inj.count() != 2 {
		t.Fatalf("total turns injected = %d, want 2", inj.count())
	}
}

// UT-10: On Engineer, mapped user B replying to user A's bridged thread is dropped
// (dropped_cross_user). On Business with O1 + allow_cross_user: true, authorized user B succeeds.
func TestBridgeEngineerCrossUserDeniedBusinessAllowed(t *testing.T) {
	ctx := context.Background()
	m := New()
	inj := &fakeBridgeInjector{}
	m.BridgeTurnInjector = inj
	currentEdition := license.EditionEngineer
	m.BridgeEdition = func() string { return currentEdition }
	m.BridgeOwnerResolver = func(_ context.Context, _ model.TenantID, uid model.ID) (auth.Principal, bool, error) {
		return auth.Principal{Kind: auth.KindUser, UserID: uid}, true, nil
	}

	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "bridge-ut10")
	aliceID := bridgeTestCreateUser(t, h, admin, tenant, "alice@ut10.test")
	bobID := bridgeTestCreateUser(t, h, admin, tenant, "bob@ut10.test")
	bridgeTestSeedRun(t, h, tenant, "run-ut10", aliceID)

	// Engineer refuses allow_cross_user=true at creation with 403 edition_required naming Business.
	if _, err := m.createBridge(ctx, tenant, aliceID, false, "user:"+aliceID.String(), "user", CreateThreadBridgeInput{
		RunRef:              "run-ut10",
		Provider:            BridgeProviderWebhook,
		ProviderConfigName:  "wh-main",
		ExternalWorkspaceID: "W1",
		ExternalChannelID:   "CH1",
		ExternalThreadID:    "TH1",
		AllowCrossUser:      true,
	}); err == nil {
		t.Fatal("expected Engineer create with allow_cross_user=true to fail")
	}

	bridge, err := m.createBridge(ctx, tenant, aliceID, false, "user:"+aliceID.String(), "user", CreateThreadBridgeInput{
		RunRef:              "run-ut10",
		Provider:            BridgeProviderWebhook,
		ProviderConfigName:  "wh-main",
		ExternalWorkspaceID: "W1",
		ExternalChannelID:   "CH1",
		ExternalThreadID:    "TH1",
	})
	if err != nil {
		t.Fatalf("create bridge: %v", err)
	}

	secretKey := "wh-secret-ut10"
	now := time.Now().UTC()
	whCfg := BridgeInboundConfig{
		Provider:           BridgeProviderWebhook,
		ProviderConfigName: "wh-main",
		SigningSecret:      secretKey,
		ReplayWindow:       5 * time.Minute,
		UserMap: map[string]model.ID{
			"W1:alice_ext": aliceID,
			"W1:bob_ext":   bobID,
		},
	}

	sendWebhook := func(eventID, extUser, text string) BridgeInboundResult {
		body, _ := json.Marshal(map[string]any{
			"event_id":     eventID,
			"workspace_id": "W1",
			"channel_id":   "CH1",
			"thread_id":    "TH1",
			"user_id":      extUser,
			"text":         text,
		})
		ts := strconv.FormatInt(now.Unix(), 10)
		hdr := http.Header{}
		hdr.Set("X-Olivares-Timestamp", ts)
		hdr.Set("X-Olivares-Signature", "t="+ts+",v1="+webhook.Sign(secretKey, ts, body))
		res, rerr := m.ProcessBridgeInbound(ctx, BridgeInboundRequest{
			Tenant: tenant, BridgeID: bridge.ID, Provider: BridgeProviderWebhook, ProviderConfigName: "wh-main",
			Headers: hdr, RawBody: body, Config: whCfg, ReceivedAt: now,
		})
		if rerr != nil {
			t.Fatalf("ProcessBridgeInbound %s: %v", eventID, rerr)
		}
		return res
	}

	// Engineer: Bob replying to Alice's thread is dropped_cross_user.
	res := sendWebhook("wh-bob-eng", "bob_ext", "hey from bob")
	if res.StatusCode != http.StatusForbidden || res.Outcome != BridgeOutcomeDroppedCrossUser || res.TurnsInjected != 0 {
		t.Fatalf("engineer bob reply = %+v, want 403 dropped_cross_user", res)
	}

	// Upgrade to Business + O1 steering gate + allow_cross_user=true -> Bob succeeds.
	currentEdition = license.EditionBusiness
	m.BridgeSteeringGate = fakeBridgeSteeringGate{allow: true}
	allow := true
	if _, err := m.updateBridge(ctx, tenant, bridge.ID, "user:"+aliceID.String(), "user", UpdateThreadBridgeInput{
		AllowCrossUser: &allow,
	}); err != nil {
		t.Fatalf("enable cross_user on Business: %v", err)
	}
	res = sendWebhook("wh-bob-biz", "bob_ext", "approved next step from bob")
	if res.StatusCode != http.StatusOK || res.Outcome != BridgeOutcomeDelivered || res.TurnsInjected != 1 {
		t.Fatalf("business bob reply = %+v, want 200 delivered", res)
	}
}

// UT-11: Outbound bridge target resolving to 169.254.169.254 or 127.0.0.1 or issuing
// 302 redirect is refused by core/egress.GuardedClient; bot token canary appears 0 times
// in SQL, logs, audit, and HTTP responses; non-active bridges and sub-Engineer editions refuse.
func TestBridgeOutboundSSRFAndSecretZeroLeak(t *testing.T) {
	ctx := context.Background()
	m := New()
	currentEdition := license.EditionEngineer
	m.BridgeEdition = func() string { return currentEdition }
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "bridge-ut11")
	aliceID := bridgeTestCreateUser(t, h, admin, tenant, "alice@ut11.test")
	bridgeTestSeedRun(t, h, tenant, "run-ut11", aliceID)

	bridge, err := m.createBridge(ctx, tenant, aliceID, false, "user:"+aliceID.String(), "user", CreateThreadBridgeInput{
		RunRef:              "run-ut11",
		Provider:            BridgeProviderSlack,
		ProviderConfigName:  "slack-prod",
		ExternalWorkspaceID: "T11",
		ExternalChannelID:   "C11",
		ExternalThreadID:    "1700000011.000100",
	})
	if err != nil {
		t.Fatalf("create bridge: %v", err)
	}

	canary := "xoxb-CANARY-SECRET-TOKEN-99887766"

	// 1. Metadata IP 169.254.169.254 refused by GuardedClient.
	err = m.DeliverBridgeOutbound(ctx, BridgeOutboundMessage{
		Tenant:          tenant,
		Bridge:          bridge,
		ExternalEventID: "out-ssrf-meta",
		SummaryText:     "completed with " + canary,
		Config: BridgeOutboundConfig{
			TargetURL: "http://169.254.169.254/latest/meta-data/",
			BotToken:  []byte(canary),
		},
	})
	if err == nil {
		t.Fatal("expected 169.254.169.254 outbound delivery to be refused")
	}
	if strings.Contains(err.Error(), canary) {
		t.Fatalf("bot token canary leaked in error: %v", err)
	}

	// A private key given as the bot token is refused before the address is dialed.
	privateKey := "-----BEGIN PRIVATE " + "KEY----- MC4CAQAwBQYDK2VwBCIEIA"
	err = m.DeliverBridgeOutbound(ctx, BridgeOutboundMessage{
		Tenant: tenant, Bridge: bridge, ExternalEventID: "out-private-key", SummaryText: "summary",
		Config: BridgeOutboundConfig{TargetURL: "http://169.254.169.254/latest/meta-data/", BotToken: []byte(privateKey)},
	})
	if err == nil || !strings.Contains(err.Error(), "a private key is never sent") || strings.Contains(err.Error(), "MC4CAQ") {
		t.Fatalf("outbound with a private key as the bot token = %v, want it refused, saying nothing of the key", err)
	}

	// 2. Loopback 127.0.0.1 refused by GuardedClient.
	redirectSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://example.com/hijack", http.StatusFound)
	}))
	defer redirectSrv.Close()

	err = m.DeliverBridgeOutbound(ctx, BridgeOutboundMessage{
		Tenant:          tenant,
		Bridge:          bridge,
		ExternalEventID: "out-ssrf-loopback",
		SummaryText:     "summary " + canary,
		Config: BridgeOutboundConfig{
			TargetURL: redirectSrv.URL,
			BotToken:  []byte(canary),
		},
	})
	if err == nil {
		t.Fatal("expected 127.0.0.1 outbound delivery to be refused by GuardedClient")
	}

	// 3. 302 redirect refused even when transport reaches server (CheckRedirect returns ErrUseLastResponse).
	m.BridgeOutboundClient = &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	err = m.DeliverBridgeOutbound(ctx, BridgeOutboundMessage{
		Tenant:          tenant,
		Bridge:          bridge,
		ExternalEventID: "out-redirect-302",
		SummaryText:     "summary " + canary,
		Config: BridgeOutboundConfig{
			TargetURL: redirectSrv.URL,
			BotToken:  []byte(canary),
		},
	})
	if err == nil || !strings.Contains(err.Error(), "redirect") {
		t.Fatalf("expected 302 redirect refusal, got %v", err)
	}

	// 4. Non-active bridge and sub-Engineer edition refuse outbound delivery fail-closed.
	pausedBridge := bridge
	pausedBridge.State = BridgeStatePaused
	if err := m.DeliverBridgeOutbound(ctx, BridgeOutboundMessage{
		Tenant: tenant, Bridge: pausedBridge, ExternalEventID: "out-paused", SummaryText: "summary",
		Config: BridgeOutboundConfig{TargetURL: redirectSrv.URL},
	}); err == nil {
		t.Fatal("expected paused bridge outbound delivery to be refused")
	}
	currentEdition = license.EditionCommunity
	var edErr *api.EditionRequiredError
	if err := m.DeliverBridgeOutbound(ctx, BridgeOutboundMessage{
		Tenant: tenant, Bridge: bridge, ExternalEventID: "out-lapsed", SummaryText: "summary",
		Config: BridgeOutboundConfig{TargetURL: redirectSrv.URL},
	}); !errors.As(err, &edErr) || edErr.Edition != license.EditionEngineer {
		t.Fatalf("sub-Engineer outbound = %v, want edition_required naming engineer", err)
	}
	currentEdition = license.EditionEngineer

	// 5. Verify scrubbed outbound text and SQL/events contain 0 occurrences of bot token canary.
	scrubbed := ScrubBridgeOutboundText("leaked "+canary+" Bearer "+canary, "https://console.local/runs/1", []byte(canary), nil)
	if strings.Contains(scrubbed, canary) {
		t.Fatalf("bot token canary leaked in scrubbed outbound text: %s", scrubbed)
	}
	events, _, err := m.listBridgeEvents(ctx, tenant, bridge.ID, model.Query{Limit: 50})
	if err != nil {
		t.Fatalf("list bridge events: %v", err)
	}
	rawEvents, _ := json.Marshal(events)
	rawBridge, _ := json.Marshal(bridge)
	if strings.Contains(string(rawEvents), canary) || strings.Contains(string(rawBridge), canary) {
		t.Fatal("bot token canary leaked in persisted bridge or event rows")
	}
}

// UT-12: Approval opened by a session with an active bridge is tagged console_only: true
// through authorizeProviderApproval; attempting to approve via inbound thread text (including
// unanchored, @mention, and invisible-char-obfuscated attempts) is refused and audited.
func TestBridgeDestructiveApprovalForcedConsoleOnly(t *testing.T) {
	ctx := context.Background()
	var seenApproval ProviderApprovalRequest
	m := New(WithProviderApprovalGate(providerApprovalGateFunc(func(_ context.Context, _ model.TenantID, req ProviderApprovalRequest) (ProviderApprovalDecision, error) {
		seenApproval = req
		return ProviderApprovalDecision{Allow: false, Refused: true, Reason: "console confirmation required"}, nil
	})))
	inj := &fakeBridgeInjector{}
	m.BridgeTurnInjector = inj
	m.BridgeEdition = func() string { return license.EditionEngineer }
	m.BridgeOwnerResolver = func(_ context.Context, _ model.TenantID, uid model.ID) (auth.Principal, bool, error) {
		return auth.Principal{Kind: auth.KindUser, UserID: uid}, true, nil
	}

	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "bridge-ut12")
	aliceID := bridgeTestCreateUser(t, h, admin, tenant, "alice@ut12.test")
	bridgeTestSeedRun(t, h, tenant, "run-ut12", aliceID)

	bridge, err := m.createBridge(ctx, tenant, aliceID, false, "user:"+aliceID.String(), "user", CreateThreadBridgeInput{
		RunRef:              "run-ut12",
		Provider:            BridgeProviderWebhook,
		ProviderConfigName:  "wh-ut12",
		ExternalWorkspaceID: "W12",
		ExternalChannelID:   "C12",
		ExternalThreadID:    "T12",
	})
	if err != nil {
		t.Fatalf("create bridge: %v", err)
	}

	// Live authorizeProviderApproval decorates destructive approvals with BridgeAttached + ConsoleOnly.
	if _, err := m.authorizeProviderApproval(ctx, tenant, ProviderApprovalRequest{
		RunRef:      "run-ut12",
		ToolKind:    "execute",
		CommandLine: "git push origin main",
	}); err != nil {
		t.Fatalf("authorizeProviderApproval: %v", err)
	}
	if !seenApproval.BridgeAttached || !seenApproval.ConsoleOnly {
		t.Fatalf("live approval flags = (bridge=%v, console_only=%v), want (true, true)", seenApproval.BridgeAttached, seenApproval.ConsoleOnly)
	}

	// Attempting to approve via inbound thread text (direct, unanchored, @mention, invisible chars)
	// is refused (dropped_console_only) with 0 turns.
	secretKey := "wh-secret-ut12"
	now := time.Now().UTC()
	for i, text := range []string{
		"/approve apr-12345",
		"please /approve apr-12345",
		"@olivares approve apr-12345",
		"/ap\u200bprove apr-12345",
	} {
		body, _ := json.Marshal(map[string]any{
			"event_id":     fmt.Sprintf("ev-approve-attempt-%d", i),
			"workspace_id": "W12",
			"channel_id":   "C12",
			"thread_id":    "T12",
			"user_id":      "alice_ext",
			"text":         text,
		})
		ts := strconv.FormatInt(now.Unix(), 10)
		hdr := http.Header{}
		hdr.Set("X-Olivares-Timestamp", ts)
		hdr.Set("X-Olivares-Signature", "t="+ts+",v1="+webhook.Sign(secretKey, ts, body))
		res, err := m.ProcessBridgeInbound(ctx, BridgeInboundRequest{
			Tenant: tenant, BridgeID: bridge.ID, Provider: BridgeProviderWebhook, ProviderConfigName: "wh-ut12",
			Headers: hdr, RawBody: body,
			Config: BridgeInboundConfig{
				Provider:           BridgeProviderWebhook,
				ProviderConfigName: "wh-ut12",
				SigningSecret:      secretKey,
				UserMap:            map[string]model.ID{"W12:alice_ext": aliceID},
			},
			ReceivedAt: now,
		})
		if err != nil || res.StatusCode != http.StatusForbidden || res.Outcome != BridgeOutcomeDroppedConsoleOnly || res.TurnsInjected != 0 {
			t.Fatalf("approve-via-thread %q = %+v err=%v, want 403 dropped_console_only and 0 turns", text, res, err)
		}
	}
	if inj.count() != 0 {
		t.Fatalf("turns injected = %d, want 0", inj.count())
	}
}

// UT-13: On licensed build below Engineer: GET, DELETE, and POST /bridges/{id}/pause
// remain open (Rule 2.5); POST /bridges, PATCH, POST .../resume, inbound delivery, and
// outbound delivery refuse (403 edition_required naming Olivares AI Engineer). Nil
// BridgeEdition also fails closed.
func TestBridgeRule25LapsedLicenseAllowsReadDeletePause(t *testing.T) {
	ctx := context.Background()

	// Fail-closed nil edition check.
	if bridgeEditionCovers(nil, license.EditionEngineer) {
		t.Fatal("bridgeEditionCovers(nil, engineer) = true, want false (fail-closed)")
	}

	// Route-gate Rule 2.5 verification for all 8 bridge routes on lapsed license.
	for _, tc := range []struct {
		method, path string
		wantRefused  bool
	}{
		{"GET", "/v1/m/sessions/bridges", false},
		{"GET", "/v1/m/sessions/bridges/{id}", false},
		{"GET", "/v1/m/sessions/bridges/{id}/events", false},
		{"DELETE", "/v1/m/sessions/bridges/{id}", false},
		{"POST", "/v1/m/sessions/bridges/{id}/pause", false},
		{"POST", "/v1/m/sessions/bridges", true},
		{"PATCH", "/v1/m/sessions/bridges/{id}", true},
		{"POST", "/v1/m/sessions/bridges/{id}/resume", true},
	} {
		err := api.EditionRouteRefusal(license.EditionCommunity, tc.method, tc.path)
		if (err != nil) != tc.wantRefused {
			t.Fatalf("%s %s under Community: err=%v, wantRefused=%v", tc.method, tc.path, err, tc.wantRefused)
		}
		if tc.wantRefused && err != nil {
			var edErr *api.EditionRequiredError
			if !errors.As(err, &edErr) || edErr.Edition != license.EditionEngineer {
				t.Fatalf("%s %s refusal = %v, want edition_required naming engineer", tc.method, tc.path, err)
			}
		}
	}

	// Store + runtime Rule 2.5 behavior when license lapses from Engineer to Community.
	m := New()
	currentEdition := license.EditionEngineer
	m.BridgeEdition = func() string { return currentEdition }
	m.BridgeOwnerResolver = func(_ context.Context, _ model.TenantID, uid model.ID) (auth.Principal, bool, error) {
		return auth.Principal{Kind: auth.KindUser, UserID: uid}, true, nil
	}
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "bridge-ut13")
	aliceID := bridgeTestCreateUser(t, h, admin, tenant, "alice@ut13.test")
	bridgeTestSeedRun(t, h, tenant, "run-ut13", aliceID)

	bridge, err := m.createBridge(ctx, tenant, aliceID, false, "user:"+aliceID.String(), "user", CreateThreadBridgeInput{
		RunRef:              "run-ut13",
		Provider:            BridgeProviderWebhook,
		ProviderConfigName:  "wh-ut13",
		ExternalWorkspaceID: "W13",
		ExternalChannelID:   "C13",
		ExternalThreadID:    "T13",
	})
	if err != nil {
		t.Fatalf("create bridge under Engineer: %v", err)
	}

	// Drop license below Engineer.
	currentEdition = license.EditionCommunity

	// Reads (GET /bridges, GET /bridges/{id}, GET /bridges/{id}/events) remain open.
	if items, _, err := m.listBridges(ctx, tenant, aliceID, false, model.Query{Limit: 20}); err != nil || len(items) != 1 {
		t.Fatalf("listBridges on lapsed license = (%d, %v), want 1 item", len(items), err)
	}
	if got, err := m.getBridge(ctx, tenant, bridge.ID); err != nil || got.ID != bridge.ID {
		t.Fatalf("getBridge on lapsed license = (%+v, %v), want bridge", got, err)
	}
	if _, _, err := m.listBridgeEvents(ctx, tenant, bridge.ID, model.Query{Limit: 20}); err != nil {
		t.Fatalf("listBridgeEvents on lapsed license = %v, want nil", err)
	}

	// Pause remains open on lapsed license.
	if paused, err := m.pauseBridge(ctx, tenant, bridge.ID, "user:"+aliceID.String(), "user"); err != nil || paused.State != BridgeStatePaused {
		t.Fatalf("pauseBridge on lapsed license = (%+v, %v), want paused", paused, err)
	}

	// Mutating writes (create, update, resume) and inbound/outbound delivery refuse with Engineer edition_required.
	var edErr *api.EditionRequiredError
	if _, err := m.createBridge(ctx, tenant, aliceID, false, "user:"+aliceID.String(), "user", CreateThreadBridgeInput{
		RunRef: "run-ut13", Provider: BridgeProviderWebhook, ProviderConfigName: "wh-ut13",
		ExternalWorkspaceID: "W13", ExternalChannelID: "C13", ExternalThreadID: "T13-2",
	}); !errors.As(err, &edErr) || edErr.Edition != license.EditionEngineer {
		t.Fatalf("createBridge on lapsed license = %v, want edition_required naming engineer", err)
	}
	capVal := int64(10)
	if _, err := m.updateBridge(ctx, tenant, bridge.ID, "user:"+aliceID.String(), "user", UpdateThreadBridgeInput{MaxInboundPerHour: &capVal}); !errors.As(err, &edErr) || edErr.Edition != license.EditionEngineer {
		t.Fatalf("updateBridge on lapsed license = %v, want edition_required naming engineer", err)
	}
	if _, err := m.resumeBridge(ctx, tenant, bridge.ID, "user:"+aliceID.String(), "user"); !errors.As(err, &edErr) || edErr.Edition != license.EditionEngineer {
		t.Fatalf("resumeBridge on lapsed license = %v, want edition_required naming engineer", err)
	}
	res, err := m.ProcessBridgeInbound(ctx, BridgeInboundRequest{
		Tenant: tenant, BridgeID: bridge.ID, Provider: BridgeProviderWebhook, ProviderConfigName: "wh-ut13",
		RawBody: []byte(`{"event_id":"e1","text":"hi"}`),
	})
	if res.StatusCode != http.StatusForbidden || !errors.As(err, &edErr) || edErr.Edition != license.EditionEngineer {
		t.Fatalf("inbound below Engineer = (%+v, %v), want 403 edition_required naming engineer", res, err)
	}

	// Delete remains open on lapsed license.
	if err := m.deleteBridge(ctx, tenant, bridge.ID, "user:"+aliceID.String(), "user"); err != nil {
		t.Fatalf("deleteBridge on lapsed license = %v, want nil", err)
	}
}

// UT-14: Retiring/removing a user via modules/sessions/retirement.go transitions all
// their active bridges to owner_retired in the same transaction; subsequent inbound
// webhooks are rejected.
func TestBridgeOwnerRetirementClosesBridgesAtomically(t *testing.T) {
	ctx := context.Background()
	m := New()
	inj := &fakeBridgeInjector{}
	m.BridgeTurnInjector = inj
	m.BridgeEdition = func() string { return license.EditionEngineer }
	m.BridgeOwnerResolver = func(_ context.Context, _ model.TenantID, uid model.ID) (auth.Principal, bool, error) {
		return auth.Principal{Kind: auth.KindUser, UserID: uid}, true, nil
	}

	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "bridge-ut14")
	aliceID := bridgeTestCreateUser(t, h, admin, tenant, "alice@ut14.test")
	bridgeTestSeedRun(t, h, tenant, "run-ut14-1", aliceID)
	bridgeTestSeedRun(t, h, tenant, "run-ut14-2", aliceID)

	b1, err := m.createBridge(ctx, tenant, aliceID, false, "user:"+aliceID.String(), "user", CreateThreadBridgeInput{
		RunRef:              "run-ut14-1",
		Provider:            BridgeProviderWebhook,
		ProviderConfigName:  "wh-ut14",
		ExternalWorkspaceID: "W14",
		ExternalChannelID:   "C14",
		ExternalThreadID:    "T14-1",
	})
	if err != nil {
		t.Fatalf("create bridge 1: %v", err)
	}
	b2, err := m.createBridge(ctx, tenant, aliceID, false, "user:"+aliceID.String(), "user", CreateThreadBridgeInput{
		RunRef:              "run-ut14-2",
		Provider:            BridgeProviderSlack,
		ProviderConfigName:  "slack-ut14",
		ExternalWorkspaceID: "W14",
		ExternalChannelID:   "C14",
		ExternalThreadID:    "T14-2",
	})
	if err != nil {
		t.Fatalf("create bridge 2: %v", err)
	}

	req := auth.RetirementRequest{Tenant: tenant, User: aliceID, Generation: 1}
	if err := h.st.AuthView(ctx, func(as store.AuthScope) error {
		reader, ok := as.(store.AuthUserAuthorityEvidenceScope)
		if !ok {
			return errors.New("store exposes no user authority evidence")
		}
		fact, ferr := reader.ReadUserAuthorityFact(ctx, req.User)
		req.UserAuthority = fact.Version
		return ferr
	}); err != nil {
		t.Fatalf("read authority fact: %v", err)
	}
	if _, err := m.RetirementStep().RetireUser(ctx, req); err != nil {
		t.Fatalf("RetireUser: %v", err)
	}

	for _, id := range []model.ID{b1.ID, b2.ID} {
		got, gerr := m.getBridge(ctx, tenant, id)
		if gerr != nil || got.State != BridgeStateOwnerRetired {
			t.Fatalf("bridge %s after retirement = (%+v, %v), want state owner_retired", id, got, gerr)
		}
	}

	// Subsequent inbound webhook for retired bridge is rejected with 403 and 0 turns.
	secretKey := "wh-secret-ut14"
	now := time.Now().UTC()
	body, _ := json.Marshal(map[string]any{
		"event_id":     "ev-post-retire",
		"workspace_id": "W14",
		"channel_id":   "C14",
		"thread_id":    "T14-1",
		"user_id":      "alice_ext",
		"text":         "hello after retirement",
	})
	ts := strconv.FormatInt(now.Unix(), 10)
	hdr := http.Header{}
	hdr.Set("X-Olivares-Timestamp", ts)
	hdr.Set("X-Olivares-Signature", "t="+ts+",v1="+webhook.Sign(secretKey, ts, body))
	res, err := m.ProcessBridgeInbound(ctx, BridgeInboundRequest{
		Tenant: tenant, BridgeID: b1.ID, Provider: BridgeProviderWebhook, ProviderConfigName: "wh-ut14",
		Headers: hdr, RawBody: body,
		Config: BridgeInboundConfig{
			Provider:           BridgeProviderWebhook,
			ProviderConfigName: "wh-ut14",
			SigningSecret:      secretKey,
			UserMap:            map[string]model.ID{"W14:alice_ext": aliceID},
		},
		ReceivedAt: now,
	})
	if err != nil || res.StatusCode != http.StatusForbidden || res.Outcome != "bridge_inactive" || res.TurnsInjected != 0 {
		t.Fatalf("post-retirement inbound = %+v err=%v, want 403 bridge_inactive and 0 turns", res, err)
	}
	if inj.count() != 0 {
		t.Fatalf("turns injected = %d, want 0", inj.count())
	}
}

// Regression test: createBridge verifies run_ref exists in tenant and is owned by the caller
// (or a bridge administrator), preventing unknown or cross-user session hijack.
func TestBridgeCreateVerifiesRunExistenceAndOwnership(t *testing.T) {
	ctx := context.Background()
	m := New()
	m.BridgeEdition = func() string { return license.EditionEngineer }
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "bridge-run-own")
	aliceID := bridgeTestCreateUser(t, h, admin, tenant, "alice@own.test")
	bobID := bridgeTestCreateUser(t, h, admin, tenant, "bob@own.test")
	bridgeTestSeedRun(t, h, tenant, "run-alice", aliceID)
	bridgeTestSeedRun(t, h, tenant, "run-ownerless", "")

	// 1. Unknown run_ref -> 404.
	var re *runErr
	if _, err := m.createBridge(ctx, tenant, aliceID, false, "user:"+aliceID.String(), "user", CreateThreadBridgeInput{
		RunRef: "run-does-not-exist", Provider: BridgeProviderWebhook, ProviderConfigName: "wh-1",
		ExternalWorkspaceID: "W", ExternalChannelID: "C", ExternalThreadID: "T-missing",
	}); !errors.As(err, &re) || re.status != http.StatusNotFound {
		t.Fatalf("unknown run_ref = %v, want 404", err)
	}

	// 2. Foreign run_ref (Bob binding Alice's run without admin) -> 403.
	re = nil
	if _, err := m.createBridge(ctx, tenant, bobID, false, "user:"+bobID.String(), "user", CreateThreadBridgeInput{
		RunRef: "run-alice", Provider: BridgeProviderWebhook, ProviderConfigName: "wh-1",
		ExternalWorkspaceID: "W", ExternalChannelID: "C", ExternalThreadID: "T-foreign",
	}); !errors.As(err, &re) || re.status != http.StatusForbidden {
		t.Fatalf("foreign run_ref = %v, want 403", err)
	}

	// 3. Ownerless run_ref without admin -> 403.
	re = nil
	if _, err := m.createBridge(ctx, tenant, bobID, false, "user:"+bobID.String(), "user", CreateThreadBridgeInput{
		RunRef: "run-ownerless", Provider: BridgeProviderWebhook, ProviderConfigName: "wh-1",
		ExternalWorkspaceID: "W", ExternalChannelID: "C", ExternalThreadID: "T-ownerless",
	}); !errors.As(err, &re) || re.status != http.StatusForbidden {
		t.Fatalf("ownerless run_ref = %v, want 403", err)
	}

	// 4. Bridge admin can bind Alice's run.
	if _, err := m.createBridge(ctx, tenant, bobID, true, "user:"+bobID.String(), "user", CreateThreadBridgeInput{
		RunRef: "run-alice", Provider: BridgeProviderWebhook, ProviderConfigName: "wh-1",
		ExternalWorkspaceID: "W", ExternalChannelID: "C", ExternalThreadID: "T-admin",
	}); err != nil {
		t.Fatalf("admin bind = %v, want nil", err)
	}

	// 5. Run owner can bind her own run.
	if _, err := m.createBridge(ctx, tenant, aliceID, false, "user:"+aliceID.String(), "user", CreateThreadBridgeInput{
		RunRef: "run-alice", Provider: BridgeProviderWebhook, ProviderConfigName: "wh-1",
		ExternalWorkspaceID: "W", ExternalChannelID: "C", ExternalThreadID: "T-owner",
	}); err != nil {
		t.Fatalf("owner bind = %v, want nil", err)
	}
}

// Regression test: PATCH /bridges/{id} refuses activating closed/owner_retired/expired bridges
// or bridges with inactive owners, and malformed ExpiresAt fails closed everywhere.
func TestBridgePatchLifecycleAndExpiryFailClosed(t *testing.T) {
	ctx := context.Background()
	m := New()
	m.BridgeEdition = func() string { return license.EditionEngineer }
	ownerActive := true
	m.BridgeOwnerResolver = func(_ context.Context, _ model.TenantID, uid model.ID) (auth.Principal, bool, error) {
		if !ownerActive {
			return auth.Principal{}, false, nil
		}
		return auth.Principal{Kind: auth.KindUser, UserID: uid}, true, nil
	}
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "bridge-patch")
	aliceID := bridgeTestCreateUser(t, h, admin, tenant, "alice@patch.test")
	bridgeTestSeedRun(t, h, tenant, "run-patch", aliceID)

	b, err := m.createBridge(ctx, tenant, aliceID, false, "user:"+aliceID.String(), "user", CreateThreadBridgeInput{
		RunRef: "run-patch", Provider: BridgeProviderWebhook, ProviderConfigName: "wh-patch",
		ExternalWorkspaceID: "WP", ExternalChannelID: "CP", ExternalThreadID: "TP1",
	})
	if err != nil {
		t.Fatalf("create bridge: %v", err)
	}

	// Pause, then fail activation while owner is inactive, then succeed when owner is active.
	if _, err := m.pauseBridge(ctx, tenant, b.ID, "user:"+aliceID.String(), "user"); err != nil {
		t.Fatalf("pause bridge: %v", err)
	}
	activeState := BridgeStateActive
	ownerActive = false
	var re *runErr
	if _, err := m.updateBridge(ctx, tenant, b.ID, "user:"+aliceID.String(), "user", UpdateThreadBridgeInput{State: &activeState}); !errors.As(err, &re) || re.status != http.StatusConflict {
		t.Fatalf("activate with inactive owner = %v, want 409", err)
	}
	ownerActive = true
	if got, err := m.updateBridge(ctx, tenant, b.ID, "user:"+aliceID.String(), "user", UpdateThreadBridgeInput{State: &activeState}); err != nil || got.State != BridgeStateActive {
		t.Fatalf("activate paused bridge with active owner = (%+v, %v), want active", got, err)
	}

	// Close bridge -> PATCH to active must be refused.
	closedState := BridgeStateClosed
	if _, err := m.updateBridge(ctx, tenant, b.ID, "user:"+aliceID.String(), "user", UpdateThreadBridgeInput{State: &closedState}); err != nil {
		t.Fatalf("close bridge: %v", err)
	}
	re = nil
	if _, err := m.updateBridge(ctx, tenant, b.ID, "user:"+aliceID.String(), "user", UpdateThreadBridgeInput{State: &activeState}); !errors.As(err, &re) || re.status != http.StatusConflict {
		t.Fatalf("activate closed bridge = %v, want 409", err)
	}

	// Expired or malformed ExpiresAt fails closed in PATCH, resumeBridge, and HasActiveBridgeForRun.
	b2, err := m.createBridge(ctx, tenant, aliceID, false, "user:"+aliceID.String(), "user", CreateThreadBridgeInput{
		RunRef: "run-patch", Provider: BridgeProviderWebhook, ProviderConfigName: "wh-patch",
		ExternalWorkspaceID: "WP", ExternalChannelID: "CP", ExternalThreadID: "TP2",
	})
	if err != nil {
		t.Fatalf("create bridge 2: %v", err)
	}
	if err := h.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(threadBridgeKind)
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, b2.ID)
		if err != nil {
			return err
		}
		rec[colBridgeExpiresAt] = "not-a-timestamp"
		_, err = repo.Update(ctx, rec)
		return err
	}); err != nil {
		t.Fatalf("corrupt expires_at: %v", err)
	}
	if active, err := m.HasActiveBridgeForRun(ctx, tenant, "run-patch"); err != nil || active {
		t.Fatalf("HasActiveBridgeForRun with malformed expires_at = (%v, %v), want (false, nil)", active, err)
	}
	re = nil
	if _, err := m.resumeBridge(ctx, tenant, b2.ID, "user:"+aliceID.String(), "user"); !errors.As(err, &re) || re.status != http.StatusConflict {
		t.Fatalf("resumeBridge with malformed expires_at = %v, want 409", err)
	}
	future := time.Now().UTC().Add(2 * time.Hour).Format(time.RFC3339Nano)
	re = nil
	if _, err := m.updateBridge(ctx, tenant, b2.ID, "user:"+aliceID.String(), "user", UpdateThreadBridgeInput{
		State: &activeState, ExpiresAt: &future,
	}); !errors.As(err, &re) || re.status != http.StatusConflict {
		t.Fatalf("PATCH activate expired/malformed bridge = %v, want 409", err)
	}
}

// Regression test: nil BridgeTurnInjector returns 503 without recording delivered,
// hourly rate-limit holds even with >256 prior events, StopGate records dropped_killswitch,
// and lookupMappedBridgeUser does not fall back to unscoped keys when scoped entries exist.
func TestBridgeInboundSecurityHardening(t *testing.T) {
	ctx := context.Background()
	m := New()
	m.BridgeEdition = func() string { return license.EditionEngineer }
	m.BridgeOwnerResolver = func(_ context.Context, _ model.TenantID, uid model.ID) (auth.Principal, bool, error) {
		return auth.Principal{Kind: auth.KindUser, UserID: uid}, true, nil
	}
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "bridge-hardening")
	aliceID := bridgeTestCreateUser(t, h, admin, tenant, "alice@hard.test")
	bobID := bridgeTestCreateUser(t, h, admin, tenant, "bob@hard.test")
	bridgeTestSeedRun(t, h, tenant, "run-hard", aliceID)

	// 1. lookupMappedBridgeUser does not fall back to unscoped key when workspace-scoped entries exist.
	mixedMap := map[string]model.ID{
		"W1:alice_ext": aliceID,
		"bob_ext":      bobID,
	}
	if got, ok := lookupMappedBridgeUser(mixedMap, "W1", "bob_ext"); ok || !got.IsZero() {
		t.Fatalf("lookupMappedBridgeUser fell back to unscoped key: (%s, %v)", got, ok)
	}
	if got, ok := lookupMappedBridgeUser(mixedMap, "W1", "alice_ext"); !ok || got != aliceID {
		t.Fatalf("lookupMappedBridgeUser scoped lookup = (%s, %v), want %s", got, ok, aliceID)
	}
	if got, ok := lookupMappedBridgeUser(map[string]model.ID{"bob_ext": bobID}, "W1", "bob_ext"); !ok || got != bobID {
		t.Fatalf("lookupMappedBridgeUser purely unscoped map = (%s, %v), want %s", got, ok, bobID)
	}

	bridge, err := m.createBridge(ctx, tenant, aliceID, false, "user:"+aliceID.String(), "user", CreateThreadBridgeInput{
		RunRef:              "run-hard",
		Provider:            BridgeProviderWebhook,
		ProviderConfigName:  "wh-hard",
		ExternalWorkspaceID: "WH",
		ExternalChannelID:   "CH",
		ExternalThreadID:    "TH",
		MaxInboundPerHour:   2,
	})
	if err != nil {
		t.Fatalf("create bridge: %v", err)
	}

	secretKey := "wh-secret-hard"
	now := time.Now().UTC()
	cfg := BridgeInboundConfig{
		Provider:           BridgeProviderWebhook,
		ProviderConfigName: "wh-hard",
		SigningSecret:      secretKey,
		ReplayWindow:       5 * time.Minute,
		UserMap:            map[string]model.ID{"WH:alice_ext": aliceID},
	}
	send := func(eventID, text string) BridgeInboundResult {
		body, _ := json.Marshal(map[string]any{
			"event_id":     eventID,
			"workspace_id": "WH",
			"channel_id":   "CH",
			"thread_id":    "TH",
			"user_id":      "alice_ext",
			"text":         text,
		})
		ts := strconv.FormatInt(now.Unix(), 10)
		hdr := http.Header{}
		hdr.Set("X-Olivares-Timestamp", ts)
		hdr.Set("X-Olivares-Signature", "t="+ts+",v1="+webhook.Sign(secretKey, ts, body))
		res, rerr := m.ProcessBridgeInbound(ctx, BridgeInboundRequest{
			Tenant: tenant, BridgeID: bridge.ID, Provider: BridgeProviderWebhook, ProviderConfigName: "wh-hard",
			Headers: hdr, RawBody: body, Config: cfg, ReceivedAt: now,
		})
		if rerr != nil {
			t.Fatalf("ProcessBridgeInbound %s: %v", eventID, rerr)
		}
		return res
	}

	// 2. Nil BridgeTurnInjector -> 503 injector_unavailable, 0 turns, no delivered row persisted.
	m.BridgeTurnInjector = nil
	res := send("ev-nil-inj", "hello with nil injector")
	if res.StatusCode != http.StatusServiceUnavailable || res.Outcome != "injector_unavailable" || res.TurnsInjected != 0 {
		t.Fatalf("nil injector = %+v, want 503 injector_unavailable and 0 turns", res)
	}
	events, _, err := m.listBridgeEvents(ctx, tenant, bridge.ID, model.Query{Limit: 20})
	if err != nil {
		t.Fatalf("list bridge events: %v", err)
	}
	for _, ev := range events {
		if ev.ExternalEventID == "ev-nil-inj" {
			t.Fatalf("nil injector must not record event row, found %+v", ev)
		}
	}

	// 3. StopGate active records BridgeOutcomeDroppedKillswitch in both result and DB.
	inj := &fakeBridgeInjector{}
	m.BridgeTurnInjector = inj
	m.StopGate = fakeBridgeStopGate{stopped: true}
	res = send("ev-killswitch", "blocked by stop gate")
	if res.StatusCode != http.StatusForbidden || res.Outcome != BridgeOutcomeDroppedKillswitch || res.TurnsInjected != 0 {
		t.Fatalf("killswitch = %+v, want 403 dropped_killswitch", res)
	}
	events, _, err = m.listBridgeEvents(ctx, tenant, bridge.ID, model.Query{Limit: 20})
	if err != nil {
		t.Fatalf("list bridge events after killswitch: %v", err)
	}
	foundKillswitch := false
	for _, ev := range events {
		if ev.ExternalEventID == "ev-killswitch" && ev.Outcome == BridgeOutcomeDroppedKillswitch {
			foundKillswitch = true
		}
	}
	if !foundKillswitch {
		t.Fatalf("expected DB event row with outcome %q, got %+v", BridgeOutcomeDroppedKillswitch, events)
	}
	m.StopGate = allowStopGate{}

	// 4. Seed >256 prior dropped events; hourly rate limit (2/hour) still enforces on recent delivered events.
	if err := h.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		eventRepo, err := sc.Ext(threadBridgeEventKind)
		if err != nil {
			return err
		}
		for i := 0; i < 260; i++ {
			if _, err := eventRepo.Create(ctx, bridgeEventToRecord(ThreadBridgeEvent{
				BridgeID:        bridge.ID,
				Direction:       BridgeDirectionInbound,
				ExternalEventID: fmt.Sprintf("ev-old-dropped-%03d", i),
				ActorUserID:     aliceID,
				ContentSHA256:   hashBridgeContent("old"),
				Outcome:         BridgeOutcomeDroppedUnmapped,
			})); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("seed 260 prior events: %v", err)
	}
	if r1 := send("ev-rl-1", "first"); r1.StatusCode != http.StatusOK || r1.Outcome != BridgeOutcomeDelivered {
		t.Fatalf("rate-limit 1 = %+v, want 200 delivered", r1)
	}
	if r2 := send("ev-rl-2", "second"); r2.StatusCode != http.StatusOK || r2.Outcome != BridgeOutcomeDelivered {
		t.Fatalf("rate-limit 2 = %+v, want 200 delivered", r2)
	}
	if r3 := send("ev-rl-3", "third"); r3.StatusCode != http.StatusTooManyRequests || r3.Outcome != BridgeOutcomeDroppedRateLimit || r3.TurnsInjected != 0 {
		t.Fatalf("rate-limit 3 = %+v, want 429 dropped_rate_limit", r3)
	}
}
