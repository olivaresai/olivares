// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

//go:build !enterprise

package main

import (
	"encoding/json"
	"os"
	"sync"
	"testing"
)

// The private edition supplies this optional method. Community has no renewal client.
var testRenewalDiagnostics sync.Map

func (h *licenseHolder) LicenseRenewalDiagnostic() string {
	src, _, _ := h.snapshot()
	v, _ := testRenewalDiagnostics.Load(src.Path)
	s, _ := v.(string)
	return s
}

func TestLicenseRenewalDiagnosticReachesOfflineStatus(t *testing.T) {
	dir := t.TempDir()
	path := licenseDataDirPath(dir)
	if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	const message = "License renewal could not reach the service; restore the connection so automatic renewal can retry."
	testRenewalDiagnostics.Store(path, message)
	t.Cleanup(func() { testRenewalDiagnostics.Delete(path) })
	code, stdout, stderr, err := runCLIExit(t, "license", "status", "--data-dir", dir, "-o", "json")
	if code != 0 || err != nil {
		t.Fatalf("status: %d %v %s", code, err, stderr)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatal(err)
	}
	if got["message"] != message {
		t.Fatalf("renewal message = %v", got["message"])
	}
}

func TestLicenseRenewalDiagnosticReachesConsoleStatus(t *testing.T) {
	svc, _, _ := newTestLicenseService(t)
	path := licenseDataDirPath(svc.dataDir)
	svc.holder.set(licenseSource{Kind: licenseSourceDataDir, Path: path})
	const message = "License renewal was refused; review the connected license account."
	testRenewalDiagnostics.Store(path, message)
	t.Cleanup(func() { testRenewalDiagnostics.Delete(path) })
	status, err := svc.LicenseStatus(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got["renewal_diagnostic"] != message {
		t.Fatalf("renewal diagnostic = %v", got["renewal_diagnostic"])
	}
	testRenewalDiagnostics.Delete(path)
	status, err = svc.LicenseStatus(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = json.Marshal(status)
	got = nil
	json.Unmarshal(raw, &got)
	if _, ok := got["renewal_diagnostic"]; ok {
		t.Fatal("empty diagnostic must be omitted")
	}
}
