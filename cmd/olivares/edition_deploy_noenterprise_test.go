// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	schema "github.com/olivaresai/olivares/modules/schema/catalog"
)

// deployRefusal is the body the engine answers every Community deploy route with.
const deployRefusal = `{"error":{"code":"module_error","message":"Deployment is an Olivares AI Business feature: https://olivares.ai/pricing"}}`

func TestCommunityHelpHidesDeploy(t *testing.T) {
	if withheldInThisBuild([]string{"deploy"}) {
		// The Community export withholds cmd_deploy.go: the build holds no node at all, and
		// TestEveryWithheldCommandRefusesNamingItsEdition holds its refusal.
		if command, _, err := newRootCmd().Find([]string{"deploy"}); err == nil && command != nil && command.Name() == "deploy" {
			t.Fatal("a build without cmd_deploy.go holds a deploy node")
		}
		return
	}
	command, _, err := newRootCmd().Find([]string{"deploy"})
	if err != nil || command == nil || command.Name() != "deploy" {
		t.Fatalf("published command deploy disappeared: %v", err)
	}
	if !command.Hidden {
		t.Error("Community advertises deploy in help")
	}
}

// TestCommunityDeployCommandsExplainEditionRefusal pins the CLI answer to the
// engine's 501: the Business sentence and exit 9, for a read and for a mutation.
func TestCommunityDeployCommandsExplainEditionRefusal(t *testing.T) {
	// Where the build withholds deploy, it holds no node (TestEveryWithheldCommandRefusesNamingItsEdition).
	skipWithheldCommand(t, "deploy")
	for _, args := range [][]string{
		{"deploy", "definitions", "ls"}, {"deploy", "apply", "dep-1"}, {"deploy", "retire", "dep-1", "--yes"},
		{"deploy", "definitions", "rm", "dep-1", "--yes"}, {"deploy", "wirings"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			server := newLot3Server(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusNotImplemented)
				_, _ = w.Write([]byte(deployRefusal))
			})
			stdout, _, err := execRoot(t, lot3Args(server.URL, args...)...)
			if exitcode.From(err) != exitcode.Edition || err == nil || !strings.Contains(err.Error(), "Deployment is part of Olivares AI Business: "+pricingURL) {
				t.Fatalf("deploy refusal = %v; want the Business sentence and exit 9", err)
			}
			if strings.TrimSpace(stdout) != "" {
				t.Errorf("a refused command printed %q", stdout)
			}
		})
	}
}

// TestCommunityDeployRoutesAnswerBusiness runs the real composition: every published
// route answers one documented status, 501, with the Business sentence.
func TestCommunityDeployRoutesAnswerBusiness(t *testing.T) {
	h := newHarness(t)
	id := model.NewID().String()
	def := "/v1/m/deploy/definitions/" + id
	for _, route := range []struct{ method, path string }{
		{"GET", "/v1/m/deploy/definitions"},
		{"POST", "/v1/m/deploy/definitions"},
		{"GET", def},
		{"PUT", def},
		{"DELETE", def},
		{"GET", def + "/revisions"},
		{"POST", def + "/rollback"},
		{"POST", def + "/plan"},
		{"POST", def + "/verify"},
		{"POST", def + "/apply"},
		{"POST", def + "/retire"},
		{"GET", "/v1/m/deploy/wirings"},
		{"GET", "/v1/m/deploy/operations"},
		{"GET", "/v1/m/deploy/executor"},
		{"GET", "/v1/m/deploy/executor/config"},
		{"PUT", "/v1/m/deploy/executor/config"},
		{"POST", "/v1/m/deploy/executor/test"},
	} {
		code, raw := h.req(route.method, route.path, h.adminToken, h.tenantA, map[string]any{})
		if code != http.StatusNotImplemented || strings.TrimSpace(string(raw)) != deployRefusal {
			t.Errorf("%s %s = %d %s; want 501 %s", route.method, route.path, code, raw, deployRefusal)
		}
		// The permission check still runs first: no token, no answer about the edition.
		if code, _ := h.req(route.method, route.path, "", h.tenantA, map[string]any{}); code != http.StatusUnauthorized {
			t.Errorf("%s %s without a token = %d; want 401", route.method, route.path, code)
		}
	}
}

// An installation may already have an approved instance when it starts in Community.
func TestCommunityCatalogActivationStopsAtTheBusinessRefusal(t *testing.T) {
	h, arm := communityGateHarness(t)
	arm()
	ctx, tenant := t.Context(), model.TenantID(h.tenantA)
	entry := model.NewID()
	var instance model.ID
	err := h.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(schema.InstanceKind)
		if err != nil {
			return err
		}
		rec, err := repo.Create(ctx, model.Record{
			schema.ColEntryID: entry.String(), schema.ColEntryKind: "agent",
			schema.ColEntrySlug: "catalog-agent", schema.ColEntryVersion: "1.0.0",
			schema.ColInstName: "catalog-agent", schema.ColInstStatus: "approved",
			schema.ColTargetRef: "deployment:" + model.NewID().String(),
		})
		if err == nil {
			instance = model.ID(rec.String(model.ColID))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range []struct {
		method, path string
		body         any
	}{
		{"POST", "/entries", map[string]any{"kind": "agent", "name": "catalog agent", "slug": "catalog-agent", "version": "1.0.0", "spec": map[string]string{"image": "catalog-agent:1"}}},
		{"POST", "/entries/" + entry.String() + "/approve", nil},
		{"POST", "/entries/" + entry.String() + "/instantiate", map[string]string{"name": "catalog-agent"}},
		{"GET", "/instances/" + instance.String(), nil},
		{"POST", "/instances/" + instance.String() + "/transition", map[string]string{"status": "active"}},
	} {
		code, raw := h.req(op.method, "/v1/m/catalog"+op.path, h.adminToken, h.tenantA, op.body)
		var got routeRefusal
		if err := json.Unmarshal(raw, &got); err != nil || code != http.StatusForbidden || got.Error.Code != "edition_required" || got.Error.Edition != "business" {
			t.Errorf("%s %s = %d %s; want the Business catalog refusal", op.method, op.path, code, raw)
		}
	}
	if err := h.st.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(schema.InstanceKind)
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, instance)
		if err == nil {
			assertEq(t, "instance retained", rec.String(schema.ColInstStatus), "approved")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// TestCommunityCatalogActivationCommandExplainsEditionRefusal: the CLI turns the same
// 501 into the Business sentence and exit 9, not a server failure. A build that withholds
// the catalog command (EDITIONS R29, Business) refuses it first, with the catalog's own
// Business sentence and exit 9, and sends nothing to the server.
func TestCommunityCatalogActivationCommandExplainsEditionRefusal(t *testing.T) {
	var requests atomic.Int32
	server := newLot3Server(t, func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotImplemented)
		_, _ = w.Write([]byte(deployRefusal))
	})
	args := []string{"catalog", "instances", "transition", "ci_1", "--status", "active", "--yes"}
	_, _, err := execRoot(t, lot3Args(server.URL, args...)...)
	if withheldInThisBuild(args) {
		if exitcode.From(err) != exitcode.Edition || err == nil || err.Error() != "The catalog is part of Olivares AI Business." || requests.Load() != 0 {
			t.Fatalf("catalog activation in a build without the catalog = %v after %d request(s); want the catalog's Business refusal, exit 9 and no request", err, requests.Load())
		}
		return
	}
	if exitcode.From(err) != exitcode.Edition || err == nil || !strings.Contains(err.Error(), "Deploying a catalog entry is part of Olivares AI Business: "+pricingURL) {
		t.Fatalf("catalog activation refusal = %v; want the Business sentence and exit 9", err)

	}
}

// TestCommunityIgnoresADeployExecutorFile: a Community build reads no deploy executor
// file and builds no executor, binder or drift loop; an operator who set one is told at
// Error level why it has no effect, and an unset variable says nothing.
func TestCommunityIgnoresADeployExecutorFile(t *testing.T) {
	t.Setenv("OLIVARES_DEPLOY_EXECUTOR_CONFIG", "/etc/olivares/deploy.json")
	var logged bytes.Buffer
	if _, err := loadDeployWiringConfig(slog.New(slog.NewTextHandler(&logged, nil))); err != nil {
		t.Fatalf("a Community build failed on a deploy executor file it does not read: %v", err)
	}
	if !strings.Contains(logged.String(), "level=ERROR") || !strings.Contains(logged.String(), "Business capability") {
		t.Errorf("log %q; want one Error that names the Business capability", logged.String())
	}
	t.Setenv("OLIVARES_DEPLOY_EXECUTOR_CONFIG", "")
	logged.Reset()
	if _, err := loadDeployWiringConfig(slog.New(slog.NewTextHandler(&logged, nil))); err != nil || logged.Len() != 0 {
		t.Errorf("an unset variable = %v, log %q; want nothing", err, logged.String())
	}
}
