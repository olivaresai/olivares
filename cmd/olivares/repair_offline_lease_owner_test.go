// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestRepairLicenseEntriesIncludesOfflineLeaseFiles(t *testing.T) {
	byRel := map[string]repairLicenseEntry{}
	for _, entry := range repairLicenseEntries {
		rel := entry.name
		if entry.subdir != "" {
			rel = entry.subdir + "/" + entry.name
		}
		byRel[rel] = entry
	}

	want := []string{
		connectDirName + "/offline-lease.json",
		connectDirName + "/offline-lease-pending.json",
		connectDirName + "/offline-courier-counter.json",
	}
	for _, rel := range want {
		entry, ok := byRel[rel]
		if !ok {
			t.Errorf("repairLicenseEntries is missing %s", rel)
			continue
		}
		if entry.emptyOnly || entry.maxBytes <= 0 || entry.validate == nil {
			t.Errorf("entry %s must be a non-empty bounded validated file: %+v", rel, entry)
		}
	}

	manifest := []byte(`{"schema":"olivares.ai/local-install/v2","package":"olivares","version":"1.0.2"}` + "\n")

	if entry, ok := byRel[connectDirName+"/offline-lease.json"]; ok && entry.validate != nil {
		claims, err := json.Marshal(map[string]any{
			"schema":        "olivares.enterprise.offline-lease.v1",
			"deployment_id": "dep-1",
		})
		if err != nil {
			t.Fatal(err)
		}
		blob := base64.RawURLEncoding.EncodeToString(claims) + "." + base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0x5a}, ed25519.SignatureSize))
		validLease, err := json.Marshal(map[string]any{
			"lease":       blob,
			"anchor_type": "tpm2_nv",
			"seal":        "abc123",
		})
		if err != nil {
			t.Fatal(err)
		}
		if !entry.validate(validLease) {
			t.Errorf("offline-lease.json validator rejected a valid record")
		}
		for name, bad := range map[string][]byte{
			"install-manifest": manifest,
			"empty":            []byte(`{}`),
			"missing-seal":     []byte(`{"lease":"` + blob + `","anchor_type":"tpm2_nv"}`),
			"bad-anchor":       []byte(`{"lease":"` + blob + `","anchor_type":"bogus","seal":"abc123"}`),
			"plain-json-lease": []byte(`{"lease":"not-an-envelope","anchor_type":"tpm2_nv","seal":"abc123"}`),
		} {
			if entry.validate(bad) {
				t.Errorf("offline-lease.json validator accepted %s", name)
			}
		}
	}

	if entry, ok := byRel[connectDirName+"/offline-lease-pending.json"]; ok && entry.validate != nil {
		validPending := []byte(`{"schema":"olivares.enterprise.offline-lease-request.v1","deployment_id":"dep-1","nonce":"n1"}` + "\n")
		if !entry.validate(validPending) {
			t.Errorf("offline-lease-pending.json validator rejected a valid pending request")
		}
		for name, bad := range map[string][]byte{
			"install-manifest": manifest,
			"wrong-schema":     []byte(`{"schema":"other.v1"}`),
			"invalid-json":     []byte(`{bad`),
		} {
			if entry.validate(bad) {
				t.Errorf("offline-lease-pending.json validator accepted %s", name)
			}
		}
	}

	if entry, ok := byRel[connectDirName+"/offline-courier-counter.json"]; ok && entry.validate != nil {
		for _, valid := range []string{`{"counter":0}`, `{"counter":42}` + "\n"} {
			if !entry.validate([]byte(valid)) {
				t.Errorf("offline-courier-counter.json validator rejected %s", valid)
			}
		}
		for name, bad := range map[string][]byte{
			"install-manifest": manifest,
			"empty-object":     []byte(`{}`),
			"extra-field":      []byte(`{"counter":1,"extra":true}`),
			"negative-counter": []byte(`{"counter":-1}`),
			"invalid-json":     []byte(`not-json`),
		} {
			if entry.validate(bad) {
				t.Errorf("offline-courier-counter.json validator accepted %s", name)
			}
		}
	}
}

func TestRepairLicenseOwnershipSilentNoOpWithoutOfflineLeaseFiles(t *testing.T) {
	// Community server: no connect/ directory at all.
	communityDir := t.TempDir()
	var stderr bytes.Buffer
	if err := repairLicenseOwnership(communityDir, &stderr); err != nil {
		t.Fatalf("repairLicenseOwnership(communityDir): %v", err)
	}
	if stderr.Len() != 0 {
		t.Fatalf("expected silent no-op on Community data dir, got stderr: %q", stderr.String())
	}

	// Connected server without any offline-lease files.
	connectedDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(connectedDir, connectDirName), 0o700); err != nil {
		t.Fatal(err)
	}
	stderr.Reset()
	if err := repairLicenseOwnership(connectedDir, &stderr); err != nil {
		t.Fatalf("repairLicenseOwnership(connectedDir): %v", err)
	}
	if stderr.Len() != 0 {
		t.Fatalf("expected silent no-op without offline-lease files, got stderr: %q", stderr.String())
	}
}
