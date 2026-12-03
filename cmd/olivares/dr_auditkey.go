// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"crypto/ed25519"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/envconfig"
)

// A signing key whose custody is outside the data directory (an operator file or
// value, or a CMEK envelope) is the key the engine signs with, and the data
// directory's file of the same name is not: the package's first boot mints one there
// before the postgres-prod profile hands the server the operator's key.
// A bundle carries only the keys in effect, as it does the sealer keys, and its
// manifest names the operator's audit key by fingerprint (dr.Manifest.OperatorKeys),
// which a restore must then be given.

// externallyHeldSigningKeys are the data-directory signing key files the engine does
// not read, because the key in effect comes from outside it.
func externallyHeldSigningKeys() map[string]bool {
	held := map[string]bool{}
	if externalKeyCustodyConfigured() {
		held[dr.LedgerKeyFile] = true
	}
	// The catalog and policy keys fall back to the data directory when their file is
	// configured but absent (loadCatalogSigningKey): only a source in effect counts.
	for name, env := range map[string][3]string{
		"catalog-signing.key": {envCatalogKey, envCatalogKeyFile, envCatalogWrapped},
		"policy-signing.key":  {envPolicyKey, envPolicyKeyFile, envPolicyWrapped},
	} {
		inline, file, wrapped := strings.TrimSpace(envconfig.Get(env[0])), strings.TrimSpace(envconfig.Get(env[1])), strings.TrimSpace(envconfig.Get(env[2]))
		if inline != "" || wrapped != "" || (file != "" && fileExistsAt(file)) {
			held[name] = true
		}
	}
	return held
}

// auditKeySource names the variable that supplies the audit key, or "" for the data
// directory's own.
func auditKeySource() string {
	for _, env := range []string{envAuditWrapped, envAuditKey, envAuditKeyFile} {
		if strings.TrimSpace(envconfig.Get(env)) != "" {
			return env
		}
	}
	return ""
}

// operatorAuditKeyNote is what a backup says when the ledger's key is the operator's.
func operatorAuditKeyNote(m *dr.Manifest) string {
	k, carried, ok := m.AuditSigningKey()
	if !ok || carried {
		return ""
	}
	return fmt.Sprintf("note: the record is signed with the audit key the operator holds (%s, sha256 %s); the bundle does not carry it. Keep that key with the bundles: a restore is given it through %s",
		auditKeySource(), k.PubSHA256, envAuditKeyFile)
}

// checkRestoreAuditKey refuses, before a restore or a drill writes anything, a target
// that would verify the ledger under another key than the one that signed it: the
// operator's key the bundle names and does not carry, or the bundle's own key
// shadowed by a variable.
func checkRestoreAuditKey(m *dr.Manifest) error {
	want, carried, ok := m.AuditSigningKey()
	if !ok || (carried && !externalKeyCustodyConfigured()) {
		return nil
	}
	if !externalKeyCustodyConfigured() {
		return fmt.Errorf("this backup's record is signed with the audit key the operator holds (sha256 %s), and the bundle does not carry it: "+
			"give this command the same key with %s=<file> (on a package install it is the line in /etc/olivares/olivares.env), and run it again; nothing was restored",
			want.PubSHA256, envAuditKeyFile)
	}
	source := auditKeySource()
	k, err := loadAuditSigningKey("", slog.New(slog.NewTextHandler(io.Discard, nil)), withoutMinting())
	if err != nil {
		return fmt.Errorf("the audit key given through %s cannot be loaded: %w; nothing was restored", source, err)
	}
	got := dr.PubFingerprint(k.priv.Public().(ed25519.PublicKey))
	if got == want.PubSHA256 {
		return nil
	}
	if carried {
		return fmt.Errorf("this backup carries its audit key (sha256 %s), and %s gives this command another (sha256 %s): run it without %s, or with the key the source signed with; nothing was restored",
			want.PubSHA256, source, got, source)
	}
	return fmt.Errorf("this backup's record is signed with the audit key the operator holds (sha256 %s), and %s gives this command another (sha256 %s): "+
		"give it the key the source server signed with (%s); nothing was restored", want.PubSHA256, source, got, envAuditKeyFile)
}
