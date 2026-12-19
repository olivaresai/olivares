// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type fakeNetfolderHostDouble struct {
	statuses       map[string]NetfolderHostStatus
	installed      []NetfolderInstallParams
	removed        []string
	installErr     error
	removeErr      error
	capturedPWCopy []byte
}

func (f *fakeNetfolderHostDouble) Status(_ context.Context) (map[string]NetfolderHostStatus, error) {
	out := make(map[string]NetfolderHostStatus, len(f.statuses))
	for k, v := range f.statuses {
		out[k] = v
	}
	return out, nil
}

func (f *fakeNetfolderHostDouble) Install(_ context.Context, p NetfolderInstallParams) error {
	if len(p.SMBPassword) > 0 {
		f.capturedPWCopy = append([]byte(nil), p.SMBPassword...)
	}
	f.installed = append(f.installed, p)
	if f.installErr != nil {
		return f.installErr
	}
	if f.statuses == nil {
		f.statuses = map[string]NetfolderHostStatus{}
	}
	f.statuses[p.Name] = NetfolderHostStatus{Name: p.Name, State: "unmounted"}
	return nil
}

func (f *fakeNetfolderHostDouble) Remove(_ context.Context, name string) error {
	f.removed = append(f.removed, name)
	if f.removeErr != nil {
		return f.removeErr
	}
	delete(f.statuses, name)
	return nil
}

func TestNetfolderAPI_CRUDAndZeroCredentialLeakage(t *testing.T) {
	hostDouble := &fakeNetfolderHostDouble{}
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	m := New(WithNetfolderHost(hostDouble))
	m.log = logger
	h := newHarness(t, m, func(o *api.Options) {
		o.Logger = logger
		o.EditionRouteGate = func(method, pattern string) error {
			return api.EditionRouteRefusal(license.EditionEngineer, method, pattern)
		}
	})
	admin := h.adminLogin()
	tenantA := h.createOrg(admin, "nf-acme")
	tenantB := h.createOrg(admin, "nf-globex")
	viewer := h.viewerToken(admin, tenantA, "viewer@nf-acme.test")

	const secretPassword = "ultra-secret-smb-password-canary-8472"
	ownerID := model.NewID().String()

	// Empty list serializes items as [] and never null.
	emptyList := h.do(http.MethodGet, "/v1/m/sessions/network-folders", viewer, tenantHdr(tenantA))
	if emptyList.code != http.StatusOK {
		t.Fatalf("empty GET list = %d %s", emptyList.code, emptyList.raw)
	}
	if !strings.Contains(emptyList.raw, `"items":[]`) {
		t.Fatalf("empty GET list must serialize items as []: %s", emptyList.raw)
	}

	// Create SMB network folder.
	createSMB := h.doJSON(http.MethodPost, "/v1/m/sessions/network-folders", admin, map[string]any{
		"name":          "projects",
		"protocol":      "cifs",
		"source":        "//fileserver.lan/projects",
		"mount_mode":    "write_no_delete",
		"mount_options": "vers=3.1.1,soft,echo_interval=5",
		"smb_username":  "svc-projects",
		"smb_password":  secretPassword,
		"owner_user_id": ownerID,
	}, tenantHdr(tenantA))
	if createSMB.code != http.StatusCreated {
		t.Fatalf("POST SMB = %d %s", createSMB.code, createSMB.raw)
	}
	if strings.Contains(createSMB.raw, secretPassword) {
		t.Fatalf("POST response leaked SMB password: %s", createSMB.raw)
	}
	if got := createSMB.header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("POST Cache-Control = %q, want no-store", got)
	}
	if createSMB.body["name"] != "projects" || createSMB.body["protocol"] != "cifs" ||
		createSMB.body["mount_point"] != "/srv/olivares/mnt/projects" || createSMB.body["mount_mode"] != "write_no_delete" {
		t.Fatalf("unexpected SMB DTO: %+v", createSMB.body)
	}
	// Verify the host helper received the password and that the handler zeroed the slice afterwards.
	if string(hostDouble.capturedPWCopy) != secretPassword {
		t.Fatalf("host helper did not receive SMB password")
	}
	if len(hostDouble.installed) != 1 {
		t.Fatalf("host installs = %d, want 1", len(hostDouble.installed))
	}
	for i, b := range hostDouble.installed[0].SMBPassword {
		if b != 0 {
			t.Fatalf("SMBPassword byte[%d] = 0x%02x after handler return, want 0x00 (zeroed)", i, b)
		}
	}

	// Create NFS network folder (protocol inferred from source).
	createNFS := h.doJSON(http.MethodPost, "/v1/m/sessions/network-folders", admin, map[string]any{
		"name":          "exports",
		"source":        "nas.lan:/srv/exports/team",
		"mount_options": "vers=4.2,soft,timeo=50,retrans=2",
	}, tenantHdr(tenantA))
	if createNFS.code != http.StatusCreated {
		t.Fatalf("POST NFS = %d %s", createNFS.code, createNFS.raw)
	}
	if createNFS.body["protocol"] != "nfs4" || createNFS.body["mount_mode"] != "rw" {
		t.Fatalf("unexpected NFS DTO: %+v", createNFS.body)
	}

	// Duplicate name returns 409 Conflict.
	dup := h.doJSON(http.MethodPost, "/v1/m/sessions/network-folders", admin, map[string]any{
		"name":   "exports",
		"source": "nas.lan:/srv/other",
	}, tenantHdr(tenantA))
	if dup.code != http.StatusConflict {
		t.Fatalf("duplicate POST = %d %s, want 409", dup.code, dup.raw)
	}

	// Viewer may list and read, never create or delete.
	listResp := h.do(http.MethodGet, "/v1/m/sessions/network-folders", viewer, tenantHdr(tenantA))
	if listResp.code != http.StatusOK {
		t.Fatalf("viewer GET list = %d %s", listResp.code, listResp.raw)
	}
	if strings.Contains(listResp.raw, secretPassword) {
		t.Fatalf("GET list leaked SMB password: %s", listResp.raw)
	}
	if listResp.body["helper_available"] != true {
		t.Errorf("helper_available = %v, want true", listResp.body["helper_available"])
	}
	items, _ := listResp.body["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("list items = %d, want 2: %s", len(items), listResp.raw)
	}
	if r := h.doJSON(http.MethodPost, "/v1/m/sessions/network-folders", viewer, map[string]any{
		"name": "denied", "source": "nas.lan:/export",
	}, tenantHdr(tenantA)); r.code != http.StatusForbidden {
		t.Errorf("viewer POST = %d, want 403", r.code)
	}
	if r := h.do(http.MethodDelete, "/v1/m/sessions/network-folders/projects", viewer, tenantHdr(tenantA)); r.code != http.StatusForbidden {
		t.Errorf("viewer DELETE = %d, want 403", r.code)
	}

	// Get single item + cross-tenant isolation + unauthenticated refusal.
	getResp := h.do(http.MethodGet, "/v1/m/sessions/network-folders/projects", viewer, tenantHdr(tenantA))
	if getResp.code != http.StatusOK || strings.Contains(getResp.raw, secretPassword) {
		t.Fatalf("GET projects = %d %s", getResp.code, getResp.raw)
	}
	if r := h.do(http.MethodGet, "/v1/m/sessions/network-folders/projects", admin, tenantHdr(tenantB)); r.code != http.StatusNotFound {
		t.Errorf("cross-tenant GET = %d, want 404", r.code)
	}
	if r := h.do(http.MethodGet, "/v1/m/sessions/network-folders", "", tenantHdr(tenantA)); r.code != http.StatusUnauthorized {
		t.Errorf("unauthenticated GET = %d, want 401", r.code)
	}

	// Verify stored row contains zero password bytes before deleting.
	if err := h.st.View(context.Background(), tenantA, func(sc store.Scope) error {
		row, err := findNetfolderByName(context.Background(), sc, "projects")
		if err != nil {
			return err
		}
		rawRow, _ := json.Marshal(row)
		if strings.Contains(string(rawRow), secretPassword) {
			t.Errorf("stored network folder row leaked SMB password: %s", string(rawRow))
		}
		return nil
	}); err != nil {
		t.Fatalf("read stored row: %v", err)
	}

	// Delete SMB folder.
	delResp := h.do(http.MethodDelete, "/v1/m/sessions/network-folders/projects", admin, tenantHdr(tenantA))
	if delResp.code != http.StatusOK || delResp.body["deleted"] != true {
		t.Fatalf("DELETE projects = %d %s", delResp.code, delResp.raw)
	}
	if r := h.do(http.MethodGet, "/v1/m/sessions/network-folders/projects", admin, tenantHdr(tenantA)); r.code != http.StatusNotFound {
		t.Errorf("GET after DELETE = %d, want 404", r.code)
	}
	if strings.Contains(logBuf.String(), secretPassword) {
		t.Errorf("server logs leaked SMB password")
	}

	// Verify signed audit trail contains create & delete events with ZERO password bytes.
	var actions []string
	err := h.st.View(context.Background(), tenantA, func(sc store.Scope) error {
		return sc.Audit().Walk(context.Background(), 0, func(ev model.AuditEvent) error {
			if strings.HasPrefix(ev.Action, "sessions.netfolder.") {
				actions = append(actions, ev.Action)
				rawMeta, _ := json.Marshal(ev.Meta)
				if strings.Contains(string(rawMeta), secretPassword) {
					t.Errorf("audit event %s leaked SMB password in meta: %s", ev.Action, string(rawMeta))
				}
			}
			return nil
		})
	})
	if err != nil {
		t.Fatalf("walk audit log: %v", err)
	}
	hasCreate, hasDelete := false, false
	for _, a := range actions {
		if a == "sessions.netfolder.create" {
			hasCreate = true
		}
		if a == "sessions.netfolder.delete" {
			hasDelete = true
		}
	}
	if !hasCreate || !hasDelete {
		t.Fatalf("audit actions = %v, want sessions.netfolder.create and sessions.netfolder.delete", actions)
	}
}

func TestNetfolderAPI_InputValidation(t *testing.T) {
	m := New()
	h := newHarness(t, m, func(o *api.Options) {
		o.EditionRouteGate = func(method, pattern string) error {
			return api.EditionRouteRefusal(license.EditionEngineer, method, pattern)
		}
	})
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "nf-validate")

	cases := []struct {
		name string
		body map[string]any
	}{
		{
			name: "empty name",
			body: map[string]any{"name": "", "source": "nas:/export"},
		},
		{
			name: "path traversal in name",
			body: map[string]any{"name": "../etc", "source": "nas:/export"},
		},
		{
			name: "uppercase and hyphen in name",
			body: map[string]any{"name": "My-Share", "source": "nas:/export"},
		},
		{
			name: "name longer than 32 chars",
			body: map[string]any{"name": strings.Repeat("a", 33), "source": "nas:/export"},
		},
		{
			name: "invalid protocol",
			body: map[string]any{"name": "data", "protocol": "sshfs", "source": "nas:/export"},
		},
		{
			name: "protocol source mismatch nfs4 with smb source",
			body: map[string]any{"name": "data", "protocol": "nfs4", "source": "//fileserver/share"},
		},
		{
			name: "protocol source mismatch cifs with nfs source",
			body: map[string]any{"name": "data", "protocol": "cifs", "source": "fileserver:/export"},
		},
		{
			name: "path traversal in SMB source",
			body: map[string]any{"name": "data", "source": "//fileserver/../etc"},
		},
		{
			name: "path traversal in NFS source",
			body: map[string]any{"name": "data", "source": "fileserver:/export/../../etc"},
		},
		{
			name: "newline injection in source",
			body: map[string]any{"name": "data", "source": "fileserver:/export\nExecStart=/bin/sh"},
		},
		{
			name: "userinfo credential in source",
			body: map[string]any{"name": "data", "source": "//user:pass@fileserver/share"},
		},
		{
			name: "comma option injection in source",
			body: map[string]any{"name": "data", "source": "//fileserver/share,exec"},
		},
		{
			name: "path traversal in mount_point",
			body: map[string]any{"name": "data", "source": "fileserver:/export", "mount_point": "/srv/olivares/mnt/../etc"},
		},
		{
			name: "arbitrary host mount_point outside mount root",
			body: map[string]any{"name": "data", "source": "fileserver:/export", "mount_point": "/etc/data"},
		},
		{
			name: "relative mount_point",
			body: map[string]any{"name": "data", "source": "fileserver:/export", "mount_point": "srv/olivares/mnt/data"},
		},
		{
			name: "invalid mount_mode",
			body: map[string]any{"name": "data", "source": "fileserver:/export", "mount_mode": "unrestricted"},
		},
		{
			name: "forbidden password in mount_options",
			body: map[string]any{"name": "data", "source": "//fileserver/share", "mount_options": "password=leaked"},
		},
		{
			name: "forbidden credentials file override in mount_options",
			body: map[string]any{"name": "data", "source": "//fileserver/share", "mount_options": "credentials=/etc/shadow"},
		},
		{
			name: "forbidden exec option in mount_options",
			body: map[string]any{"name": "data", "source": "fileserver:/export", "mount_options": "exec"},
		},
		{
			name: "forbidden suid option in mount_options",
			body: map[string]any{"name": "data", "source": "fileserver:/export", "mount_options": "suid"},
		},
		{
			name: "forbidden uid option in mount_options",
			body: map[string]any{"name": "data", "source": "//fileserver/share", "mount_options": "uid=0"},
		},
		{
			name: "forbidden context override in mount_options",
			body: map[string]any{"name": "data", "source": "fileserver:/export", "mount_options": "context=unconfined_t"},
		},
		{
			name: "unsupported SMB protocol version",
			body: map[string]any{"name": "data", "source": "//fileserver/share", "mount_options": "vers=1.0"},
		},
		{
			name: "nfs4 rejects smb_username",
			body: map[string]any{"name": "data", "source": "fileserver:/export", "smb_username": "alice"},
		},
		{
			name: "nfs4 rejects smb_password",
			body: map[string]any{"name": "data", "source": "fileserver:/export", "smb_password": "secret"},
		},
		{
			name: "nfs4 rejects owner_user_id",
			body: map[string]any{"name": "data", "source": "fileserver:/export", "owner_user_id": model.NewID().String()},
		},
		{
			name: "cifs invalid owner_user_id",
			body: map[string]any{"name": "data", "source": "//fileserver/share", "owner_user_id": "not-a-uuid"},
		},
		{
			name: "multiline smb_password",
			body: map[string]any{"name": "data", "source": "//fileserver/share", "smb_username": "alice", "smb_password": "line1\nline2"},
		},
		{
			name: "unknown JSON field rejected",
			body: map[string]any{"name": "data", "source": "fileserver:/export", "unexpected_field": true},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := h.doJSON(http.MethodPost, "/v1/m/sessions/network-folders", admin, tc.body, tenantHdr(tenant))
			if r.code != http.StatusBadRequest {
				t.Errorf("%s: POST status = %d %s, want 400", tc.name, r.code, r.raw)
			}
		})
	}

	// Path traversal and invalid names in GET / DELETE path params are rejected.
	if r := h.do(http.MethodGet, "/v1/m/sessions/network-folders/..%2Fetc", admin, tenantHdr(tenant)); r.code != http.StatusBadRequest && r.code != http.StatusNotFound {
		t.Errorf("GET traversal param = %d %s, want 400 or 404", r.code, r.raw)
	}
	if r := h.do(http.MethodGet, "/v1/m/sessions/network-folders/Bad-Name", admin, tenantHdr(tenant)); r.code != http.StatusBadRequest {
		t.Errorf("GET invalid name = %d %s, want 400", r.code, r.raw)
	}
	if r := h.do(http.MethodDelete, "/v1/m/sessions/network-folders/Bad-Name", admin, tenantHdr(tenant)); r.code != http.StatusBadRequest {
		t.Errorf("DELETE invalid name = %d %s, want 400", r.code, r.raw)
	}
}

// TestNetfolderAPI_Rule25EditionGate proves the edition downgrade rule end-to-end through api.Server:
// below Engineer (e.g. Community or a lapsed license), POST returns 403 edition_required naming
// Olivares AI Engineer and capability network-folders, while GET and DELETE on stored network
// folders remain open.
func TestNetfolderAPI_Rule25EditionGate(t *testing.T) {
	currentEdition := license.EditionEngineer
	m := New()
	h := newHarness(t, m, func(o *api.Options) {
		o.EditionRouteGate = func(method, pattern string) error {
			return api.EditionRouteRefusal(currentEdition, method, pattern)
		}
	})
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "nf-rule25")

	// Under Engineer: registering an already-mounted network folder succeeds.
	created := h.doJSON(http.MethodPost, "/v1/m/sessions/network-folders", admin, map[string]any{
		"name":                 "archive",
		"source":               "fileserver:/export/archive",
		"host_already_mounted": true,
	}, tenantHdr(tenant))
	if created.code != http.StatusCreated {
		t.Fatalf("POST under Engineer = %d %s", created.code, created.raw)
	}

	// Simulate license lapse / downgrade to Community.
	currentEdition = license.EditionCommunity

	// POST must be refused with 403 edition_required naming Olivares AI Engineer & network-folders.
	refused := h.doJSON(http.MethodPost, "/v1/m/sessions/network-folders", admin, map[string]any{
		"name":   "second",
		"source": "fileserver:/export/second",
	}, tenantHdr(tenant))
	if refused.code != http.StatusForbidden {
		t.Fatalf("POST under Community = %d %s, want 403", refused.code, refused.raw)
	}
	errObj, _ := refused.body["error"].(map[string]any)
	if errObj["code"] != "edition_required" || errObj["edition"] != license.EditionEngineer || errObj["capability"] != "network-folders" {
		t.Fatalf("POST refusal envelope = %+v, want edition_required / engineer / network-folders", errObj)
	}
	if msg, _ := errObj["message"].(string); !strings.Contains(msg, "Olivares AI Engineer") {
		t.Errorf("POST refusal message = %q, want Olivares AI Engineer", msg)
	}

	// GET list, GET single, and DELETE remain OPEN below Engineer (Rule 2.5).
	listResp := h.do(http.MethodGet, "/v1/m/sessions/network-folders", admin, tenantHdr(tenant))
	if listResp.code != http.StatusOK {
		t.Fatalf("GET list under Community = %d %s, want 200", listResp.code, listResp.raw)
	}
	getResp := h.do(http.MethodGet, "/v1/m/sessions/network-folders/archive", admin, tenantHdr(tenant))
	if getResp.code != http.StatusOK || getResp.body["name"] != "archive" {
		t.Fatalf("GET single under Community = %d %s, want 200", getResp.code, getResp.raw)
	}
	delResp := h.do(http.MethodDelete, "/v1/m/sessions/network-folders/archive", admin, tenantHdr(tenant))
	if delResp.code != http.StatusOK || delResp.body["deleted"] != true {
		t.Fatalf("DELETE under Community = %d %s, want 200", delResp.code, delResp.raw)
	}
}

func TestNetfolderAPI_ActiveSessionBlocksDeleteUntilForce(t *testing.T) {
	m := New()
	h := newHarness(t, m, func(o *api.Options) {
		o.EditionRouteGate = func(method, pattern string) error {
			return api.EditionRouteRefusal(license.EditionEngineer, method, pattern)
		}
	})
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "nf-active-run")

	// Register a workspace and link a network folder to it.
	wsResp := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{
		"root_path": t.TempDir(), "name": "shared",
	}, tenantHdr(tenant))
	if wsResp.code != http.StatusCreated {
		t.Fatalf("POST workspace = %d %s", wsResp.code, wsResp.raw)
	}
	wsRef := wsResp.body["workspace_ref"].(string)

	createResp := h.doJSON(http.MethodPost, "/v1/m/sessions/network-folders", admin, map[string]any{
		"name":                 "shared",
		"source":               "nas.lan:/export/shared",
		"workspace_ref":        wsRef,
		"host_already_mounted": true,
	}, tenantHdr(tenant))
	if createResp.code != http.StatusCreated {
		t.Fatalf("POST netfolder = %d %s", createResp.code, createResp.raw)
	}

	// Seed an active running session referencing wsRef.
	if err := h.st.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(context.Background(), model.Record{
			colRunRef:         "run-active-nf",
			colRunName:        "active-nf-run",
			colWorkspaceRef:   wsRef,
			colTransport:      string(TransportStreamJSON),
			colPermissionMode: "default",
			colIsolation:      string(IsolationNative),
			colState:          stateRunning,
			colLastEventSeq:   int64(0),
		})
		return err
	}); err != nil {
		t.Fatalf("seed active run: %v", err)
	}

	// GET reports active_session_count == 1.
	getResp := h.do(http.MethodGet, "/v1/m/sessions/network-folders/shared", admin, tenantHdr(tenant))
	if getResp.code != http.StatusOK || getResp.body["active_session_count"] != float64(1) {
		t.Fatalf("GET active_session_count = %v (code=%d), want 1", getResp.body["active_session_count"], getResp.code)
	}

	// DELETE without force returns 409 active_sessions.
	blocked := h.do(http.MethodDelete, "/v1/m/sessions/network-folders/shared", admin, tenantHdr(tenant))
	if blocked.code != http.StatusConflict {
		t.Fatalf("DELETE with active session = %d %s, want 409", blocked.code, blocked.raw)
	}
	errObj, _ := blocked.body["error"].(map[string]any)
	if errObj["code"] != "active_sessions" {
		t.Errorf("409 error code = %v, want active_sessions", errObj["code"])
	}

	// DELETE with ?force=true succeeds and also deregisters linked workspace.
	forced := h.do(http.MethodDelete, "/v1/m/sessions/network-folders/shared?force=true", admin, tenantHdr(tenant))
	if forced.code != http.StatusOK || forced.body["deleted"] != true {
		t.Fatalf("DELETE ?force=true = %d %s, want 200", forced.code, forced.raw)
	}
	if r := h.do(http.MethodGet, "/v1/m/sessions/workspaces/"+wsRef, admin, tenantHdr(tenant)); r.code != http.StatusNotFound {
		t.Errorf("linked workspace still exists after DELETE: %d %s", r.code, r.raw)
	}
}

func TestNetfolderAPI_HostRemoveFailurePreservesStoredRow(t *testing.T) {
	hostDouble := &fakeNetfolderHostDouble{}
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	m := New(WithNetfolderHost(hostDouble))
	m.log = logger
	h := newHarness(t, m, func(o *api.Options) {
		o.Logger = logger
		o.EditionRouteGate = func(method, pattern string) error {
			return api.EditionRouteRefusal(license.EditionEngineer, method, pattern)
		}
	})
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "nf-host-err")

	if r := h.doJSON(http.MethodPost, "/v1/m/sessions/network-folders", admin, map[string]any{
		"name": "sticky", "source": "nas.lan:/export/sticky",
	}, tenantHdr(tenant)); r.code != http.StatusCreated {
		t.Fatalf("POST = %d %s", r.code, r.raw)
	}

	hostDouble.removeErr = errors.New("device or resource busy")
	if r := h.do(http.MethodDelete, "/v1/m/sessions/network-folders/sticky", admin, tenantHdr(tenant)); r.code != http.StatusBadGateway {
		t.Fatalf("DELETE when host fails = %d %s, want 502", r.code, r.raw)
	} else if strings.Contains(r.raw, "device or resource busy") {
		t.Errorf("DELETE 502 leaked raw host error: %s", r.raw)
	}
	// Stored metadata row must remain intact so the operator can retry.
	if r := h.do(http.MethodGet, "/v1/m/sessions/network-folders/sticky", admin, tenantHdr(tenant)); r.code != http.StatusOK {
		t.Fatalf("GET after failed host remove = %d %s, want 200", r.code, r.raw)
	}
}

func TestNetfolderAPI_WithoutHelperRefusesMountAndSMBPassword(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	m := New()
	m.log = logger
	h := newHarness(t, m, func(o *api.Options) {
		o.Logger = logger
		o.EditionRouteGate = func(method, pattern string) error {
			return api.EditionRouteRefusal(license.EditionEngineer, method, pattern)
		}
	})
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "nf-no-helper")

	const secretPassword = "no-helper-smb-secret-canary-9137"

	// NFS POST without host_already_mounted is refused with 501 naming the host CLI command.
	nfsRefused := h.doJSON(http.MethodPost, "/v1/m/sessions/network-folders", admin, map[string]any{
		"name":   "exports",
		"source": "nas.lan:/srv/exports",
	}, tenantHdr(tenant))
	if nfsRefused.code != http.StatusNotImplemented {
		t.Fatalf("NFS POST without helper = %d %s, want 501", nfsRefused.code, nfsRefused.raw)
	}
	if !strings.Contains(nfsRefused.raw, "sudo olivares netfolder add") || !strings.Contains(nfsRefused.raw, "host_already_mounted=true") {
		t.Errorf("NFS refusal must name host command and host_already_mounted=true: %s", nfsRefused.raw)
	}

	// SMB POST without host_already_mounted and without password is refused with 501 naming the SMB host CLI command.
	smbMountRefused := h.doJSON(http.MethodPost, "/v1/m/sessions/network-folders", admin, map[string]any{
		"name":         "projects",
		"source":       "//fileserver.lan/projects",
		"smb_username": "svc-projects",
	}, tenantHdr(tenant))
	if smbMountRefused.code != http.StatusNotImplemented {
		t.Fatalf("SMB POST without helper = %d %s, want 501", smbMountRefused.code, smbMountRefused.raw)
	}
	if !strings.Contains(smbMountRefused.raw, "sudo olivares netfolder add") || !strings.Contains(smbMountRefused.raw, "--password-stdin") {
		t.Errorf("SMB refusal must name host SMB command: %s", smbMountRefused.raw)
	}

	// SMB POST carrying smb_password is refused whether host_already_mounted is false or true,
	// and never leaks the password into response, logs, rows, or audit entries.
	for _, alreadyMounted := range []bool{false, true} {
		resp := h.doJSON(http.MethodPost, "/v1/m/sessions/network-folders", admin, map[string]any{
			"name":                 "secretshare",
			"source":               "//fileserver.lan/secret",
			"smb_username":         "svc-secret",
			"smb_password":         secretPassword,
			"host_already_mounted": alreadyMounted,
		}, tenantHdr(tenant))
		if resp.code != http.StatusNotImplemented {
			t.Fatalf("SMB POST with password (host_already_mounted=%v) = %d %s, want 501", alreadyMounted, resp.code, resp.raw)
		}
		if !strings.Contains(resp.raw, "sudo olivares netfolder add") || !strings.Contains(resp.raw, "smb_password") {
			t.Errorf("SMB password refusal (host_already_mounted=%v) must name host command and smb_password: %s", alreadyMounted, resp.raw)
		}
		if strings.Contains(resp.raw, secretPassword) {
			t.Fatalf("SMB password refusal leaked password in response body")
		}
	}

	// No rows or audit entries were created by any refused request.
	assertNoNetfolderSecretOrUnexpectedRows(t, h, tenant, secretPassword, 0, &logBuf)

	// Registration of already-mounted folders (without smb_password) succeeds for NFS and SMB.
	nfsCreated := h.doJSON(http.MethodPost, "/v1/m/sessions/network-folders", admin, map[string]any{
		"name":                 "exports",
		"source":               "nas.lan:/srv/exports",
		"host_already_mounted": true,
	}, tenantHdr(tenant))
	if nfsCreated.code != http.StatusCreated {
		t.Fatalf("already-mounted NFS POST = %d %s, want 201", nfsCreated.code, nfsCreated.raw)
	}
	if nfsCreated.body["state"] != "registered" {
		t.Errorf("already-mounted NFS state = %v, want registered", nfsCreated.body["state"])
	}

	smbCreated := h.doJSON(http.MethodPost, "/v1/m/sessions/network-folders", admin, map[string]any{
		"name":                 "projects",
		"source":               "//fileserver.lan/projects",
		"smb_username":         "svc-projects",
		"host_already_mounted": true,
	}, tenantHdr(tenant))
	if smbCreated.code != http.StatusCreated {
		t.Fatalf("already-mounted SMB POST = %d %s, want 201", smbCreated.code, smbCreated.raw)
	}
	if smbCreated.body["state"] != "registered" {
		t.Errorf("already-mounted SMB state = %v, want registered", smbCreated.body["state"])
	}

	// GET list reports helper_available=false and state=registered for both folders.
	listResp := h.do(http.MethodGet, "/v1/m/sessions/network-folders", admin, tenantHdr(tenant))
	if listResp.code != http.StatusOK {
		t.Fatalf("GET list = %d %s", listResp.code, listResp.raw)
	}
	if listResp.body["helper_available"] != false {
		t.Errorf("helper_available = %v, want false", listResp.body["helper_available"])
	}
	items, _ := listResp.body["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("GET list items = %d, want 2: %s", len(items), listResp.raw)
	}
	for _, rawItem := range items {
		it, _ := rawItem.(map[string]any)
		if it["state"] != "registered" {
			t.Errorf("item %v state = %v, want registered", it["name"], it["state"])
		}
	}

	// GET single reports state=registered, and DELETE removes the stored metadata row.
	getResp := h.do(http.MethodGet, "/v1/m/sessions/network-folders/projects", admin, tenantHdr(tenant))
	if getResp.code != http.StatusOK || getResp.body["state"] != "registered" {
		t.Fatalf("GET single = %d %s, want 200 with state=registered", getResp.code, getResp.raw)
	}
	delResp := h.do(http.MethodDelete, "/v1/m/sessions/network-folders/projects", admin, tenantHdr(tenant))
	if delResp.code != http.StatusOK || delResp.body["deleted"] != true {
		t.Fatalf("DELETE = %d %s, want 200", delResp.code, delResp.raw)
	}
	if r := h.do(http.MethodGet, "/v1/m/sessions/network-folders/projects", admin, tenantHdr(tenant)); r.code != http.StatusNotFound {
		t.Fatalf("GET after DELETE = %d, want 404", r.code)
	}

	// Verify canary password never appears in stored rows, audit trail, or logs.
	assertNoNetfolderSecretOrUnexpectedRows(t, h, tenant, secretPassword, 1, &logBuf)
}

func TestNetfolderAPI_WithHelperAlreadyMountedSkipsInstallAndRefusesPassword(t *testing.T) {
	hostDouble := &fakeNetfolderHostDouble{}
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	m := New(WithNetfolderHost(hostDouble))
	m.log = logger
	h := newHarness(t, m, func(o *api.Options) {
		o.Logger = logger
		o.EditionRouteGate = func(method, pattern string) error {
			return api.EditionRouteRefusal(license.EditionEngineer, method, pattern)
		}
	})
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "nf-helper-already")

	const secretPassword = "helper-already-mounted-secret-canary-4412"

	// Sending smb_password with host_already_mounted=true is refused even when a helper is configured.
	refused := h.doJSON(http.MethodPost, "/v1/m/sessions/network-folders", admin, map[string]any{
		"name":                 "badcombo",
		"source":               "//fileserver.lan/projects",
		"smb_username":         "svc-projects",
		"smb_password":         secretPassword,
		"host_already_mounted": true,
	}, tenantHdr(tenant))
	if refused.code != http.StatusBadRequest {
		t.Fatalf("POST with host_already_mounted=true + smb_password = %d %s, want 400", refused.code, refused.raw)
	}
	if strings.Contains(refused.raw, secretPassword) {
		t.Fatalf("400 response leaked smb_password")
	}
	if len(hostDouble.installed) != 0 {
		t.Fatalf("host Install called %d times on refused request, want 0", len(hostDouble.installed))
	}

	// Registering an already-mounted folder without smb_password skips host Install.
	created := h.doJSON(http.MethodPost, "/v1/m/sessions/network-folders", admin, map[string]any{
		"name":                 "existing",
		"source":               "nas.lan:/srv/existing",
		"host_already_mounted": true,
	}, tenantHdr(tenant))
	if created.code != http.StatusCreated {
		t.Fatalf("POST with host_already_mounted=true = %d %s, want 201", created.code, created.raw)
	}
	if len(hostDouble.installed) != 0 {
		t.Fatalf("host Install called %d times when host_already_mounted=true, want 0", len(hostDouble.installed))
	}

	assertNoNetfolderSecretOrUnexpectedRows(t, h, tenant, secretPassword, 1, &logBuf)
}

func assertNoNetfolderSecretOrUnexpectedRows(t *testing.T, h *harness, tenant model.TenantID, secret string, wantRows int, logBuf *bytes.Buffer) {
	t.Helper()
	if strings.Contains(logBuf.String(), secret) {
		t.Errorf("captured logs leaked smb_password")
	}
	err := h.st.View(context.Background(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(netfolderKind)
		if err != nil {
			return err
		}
		rows, _, err := repo.List(context.Background(), model.Query{Limit: 100})
		if err != nil {
			return err
		}
		if len(rows) != wantRows {
			t.Errorf("stored network folder rows = %d, want %d", len(rows), wantRows)
		}
		for _, row := range rows {
			raw, _ := json.Marshal(row)
			if strings.Contains(string(raw), secret) {
				t.Errorf("stored network folder row leaked smb_password")
			}
		}
		return sc.Audit().Walk(context.Background(), 0, func(ev model.AuditEvent) error {
			rawMeta, _ := json.Marshal(ev.Meta)
			if strings.Contains(string(rawMeta), secret) {
				t.Errorf("audit event %s leaked smb_password", ev.Action)
			}
			return nil
		})
	})
	if err != nil {
		t.Fatalf("inspect store and audit trail: %v", err)
	}
}
