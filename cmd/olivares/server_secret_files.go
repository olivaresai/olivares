// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"path/filepath"
	"strings"

	"github.com/olivaresai/olivares/core/dr/opgate"
	"github.com/olivaresai/olivares/core/secret"
	"github.com/olivaresai/olivares/core/store"
)

// serverSecretFileEnv are the variables naming a file this engine reads a secret from: a
// signing key and its wrapped form, a keyring, a key-service or ledger-signer credential
// or client key, a credential the session plane is handed, the target binding key, the
// disaster-recovery secrets, the activation key, the instance identity a license is
// bound to and the setup token of the deployment. They are the registry's *_FILE keys
// (config_registry.go) minus non-secret policy and public X.509 certificate files;
// TestEveryConfiguredSecretFileIsProtected holds the two lists together.
var serverSecretFileEnv = []string{
	envAuditKeyFile, envAuditWrapped,
	envCatalogKeyFile, envCatalogWrapped,
	envPolicyKeyFile, envPolicyWrapped,
	envCommunicationContentKeyringFile, envCommunicationCursorKeyringFile,
	"OLIVARES_KEY_WRAP_AZURE_TOKEN_FILE", "OLIVARES_LEDGER_KMS_AZURE_TOKEN_FILE",
	"OLIVARES_KEY_WRAP_GCP_TOKEN_FILE", "OLIVARES_LEDGER_KMS_GCP_TOKEN_FILE",
	"OLIVARES_KEY_WRAP_VAULT_TOKEN_FILE",
	"OLIVARES_KEY_WRAP_VAULT_SECRET_ID_FILE",
	"OLIVARES_KEY_WRAP_VAULT_K8S_JWT_FILE",
	"OLIVARES_KEY_WRAP_VAULT_JWT_FILE",
	"OLIVARES_KEY_WRAP_VAULT_CLIENT_KEY_FILE",
	"OLIVARES_KEY_WRAP_KMIP_CLIENT_KEY_FILE",
	"OLIVARES_KEY_WRAP_OLD_AZURE_TOKEN_FILE",
	"OLIVARES_KEY_WRAP_OLD_GCP_TOKEN_FILE",
	"OLIVARES_KEY_WRAP_OLD_VAULT_TOKEN_FILE",
	"OLIVARES_KEY_WRAP_OLD_VAULT_SECRET_ID_FILE",
	"OLIVARES_KEY_WRAP_OLD_VAULT_K8S_JWT_FILE",
	"OLIVARES_KEY_WRAP_OLD_VAULT_JWT_FILE",
	"OLIVARES_KEY_WRAP_OLD_VAULT_CLIENT_KEY_FILE",
	"OLIVARES_KEY_WRAP_OLD_KMIP_CLIENT_KEY_FILE",
	"OLIVARES_SECRETREF_VAULT_TOKEN_FILE",
	"OLIVARES_SECRETREF_GCP_TOKEN_FILE",
	"OLIVARES_SECRETREF_AZURE_TOKEN_FILE",
	"OLIVARES_SECRETREF_INFISICAL_TOKEN_FILE",
	"OLIVARES_SECRETREF_K8S_TOKEN_FILE",
	envSessionPEPTokenFile, envSessionTokenFile,
	"OLIVARES_TARGET_BINDING_KEY_FILE",
	"OLIVARES_DR_KEK_FILE", "OLIVARES_DR_PASSPHRASE_FILE",
	"OLIVARES_DR_OFFSITE_ACCESS_KEY_ID_FILE", "OLIVARES_DR_OFFSITE_SECRET_ACCESS_KEY_FILE", "OLIVARES_DR_OFFSITE_SESSION_TOKEN_FILE",
	"OLIVARES_BRIDGE_CONFIG",
	envActivationKeyFile, envInstanceIDFile,
	envSetupTokenFile,
}

// serverSecretFiles are the files this engine reads a secret from, by its configuration,
// wherever they live: a database reference kept in a file (--dsn file:/etc/olivares/...,
// as `olivares setup` writes it), the SQLite database and its journal files, the TLS
// private key and every file serverSecretFileEnv names. The sessions module protects them
// as it protects the data directory (sessions.ProtectServerFiles); those inside the data
// directory are protected with it already. dsnRefs are the database references as
// configured, before a file: or env: reference was resolved; dsn is the resolved one.
// A relative value names the file the engine opens from its working directory, so it is
// made absolute against that directory: the composition root calls this once at start.
func serverSecretFiles(getenv func(string) string, dsnRefs []string, engine store.Engine, dsn, tlsKey string) []string {
	var out []string
	add := func(path string) {
		if path = strings.TrimSpace(path); path == "" {
			return
		}
		abs, err := filepath.Abs(path)
		if err != nil {
			return
		}
		out = append(out, abs)
	}
	for _, value := range dsnRefs {
		// The same reading as resolveDSNRef: a file: reference is a file holding the DSN.
		if ref, ok := secret.ParseReference(value); ok && ref.Scheme == secret.SchemeFile {
			add(ref.Locator)
		}
	}
	if engine == store.EngineSQLite {
		db := ""
		if target, err := opgate.ResolveSQLiteTarget(dsn); err == nil && !target.Memory() {
			db = target.CanonicalPath()
		} else if err != nil && !strings.ContainsRune(dsn, '?') {
			db = dsn
		}
		if db != "" {
			for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
				add(db + suffix)
			}
		}
	}
	add(tlsKey)
	// Both OLIVARES_KEY_WRAP_VAULT_K8S_JWT_FILE and OLIVARES_SECRETREF_K8S_TOKEN_FILE
	// default to this path when unset; protect it unconditionally (Landlock skips it
	// when absent).
	add("/var/run/secrets/kubernetes.io/serviceaccount/token")
	for _, name := range serverSecretFileEnv {
		add(getenv(name))
	}
	return out
}
