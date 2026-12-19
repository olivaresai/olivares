// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

const wantDefaultK8sSATokenPath = "/var/run/secrets/kubernetes.io/serviceaccount/token"

// Every file variable the engine is configured with — whether listed in
// exactConfigEnvKeys or accepted by a registered prefix in non-test sources —
// names a secret it protects, except policy files and public X.509 CA/certificate
// files: any *_FILE key added to the registry or read via loadEnvToken must be
// classified here, and every protected name must be accepted by the config registry.
func TestEveryConfiguredSecretFileIsProtected(t *testing.T) {
	notSecret := []string{
		"OLIVARES_PDP_CEDAR_FILE",
		// Public X.509 CA bundles and client certificates (not private keys or bearer
		// credentials); a CA bundle may also point at a shared system trust store.
		"OLIVARES_KEY_WRAP_KMIP_CA_FILE",
		"OLIVARES_KEY_WRAP_KMIP_CLIENT_CERT_FILE",
		"OLIVARES_KEY_WRAP_VAULT_CA_FILE",
		"OLIVARES_KEY_WRAP_VAULT_CLIENT_CERT_FILE",
		"OLIVARES_SECRETREF_K8S_CA_FILE",
	}
	candidates := map[string]string{}
	for _, key := range exactConfigEnvKeys {
		if strings.HasSuffix(key, "_FILE") {
			candidates[key] = "exactConfigEnvKeys"
		}
	}
	// Also scan non-test core sources so prefix-accepted keys (such as
	// OLIVARES_SECRETREF_*_TOKEN_FILE) cannot bypass this check.
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, dir := range []string{"cmd", "core", "modules", "connectors"} {
		root := filepath.Join(repoRoot, dir)
		if err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				name := d.Name()
				if name == "testdata" || name == "vendor" || name == "node_modules" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			file, perr := parser.ParseFile(fset, path, nil, 0)
			if perr != nil {
				return perr
			}
			rel, _ := filepath.Rel(repoRoot, path)
			ast.Inspect(file, func(n ast.Node) bool {
				switch node := n.(type) {
				case *ast.BasicLit:
					if node.Kind != token.STRING {
						return true
					}
					val, uerr := strconv.Unquote(node.Value)
					if uerr == nil && strings.HasPrefix(val, "OLIVARES_") && strings.HasSuffix(val, "_FILE") && !strings.ContainsAny(val, " \t\n%$") {
						if _, ok := candidates[val]; !ok {
							candidates[val] = rel
						}
					}
				case *ast.CallExpr:
					ident, ok := node.Fun.(*ast.Ident)
					if !ok || ident.Name != "loadEnvToken" || len(node.Args) < 2 {
						return true
					}
					lit, ok := node.Args[1].(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						t.Errorf("%s: loadEnvToken second argument must be a string literal", rel)
						return true
					}
					prefix, uerr := strconv.Unquote(lit.Value)
					if uerr == nil && strings.HasPrefix(prefix, "OLIVARES_") {
						name := prefix + "_FILE"
						if _, ok := candidates[name]; !ok {
							candidates[name] = rel + " (loadEnvToken)"
						}
					}
				}
				return true
			})
			return nil
		}); err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}

	for key, where := range candidates {
		if !slices.Contains(notSecret, key) && !slices.Contains(serverSecretFileEnv, key) {
			t.Errorf("%s (from %s) names a file the engine reads and is not in serverSecretFileEnv: protect it, or say why it is no secret", key, where)
		}
	}
	for _, key := range serverSecretFileEnv {
		mode := configEnvKeyMode(key)
		if mode != configKeyExact && mode != configKeyPrefix {
			t.Errorf("%s is protected but is not a registered configuration key or prefix", key)
		}
	}
}

// The files the sessions module is told to protect are the engine's configured secrets,
// wherever they live: a DSN kept in a file, the SQLite database with its journal files,
// the TLS key, the default Kubernetes service-account token path, and every file variable
// that is set, a relative one where the engine opens it. A DSN given inline or through the
// environment, and PostgreSQL, name no file.
func TestServerSecretFilesAreTheConfiguredOnes(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{envAuditKeyFile: filepath.Join(dir, "keys", "audit.key"), "OLIVARES_DR_PASSPHRASE_FILE": "relative/passphrase", envSessionTokenFile: " " + filepath.Join(dir, "run", "token") + " "}
	getenv := func(name string) string { return env[name] }
	db := filepath.Join(dir, "store", "olivares.db")
	tls := filepath.Join(dir, "tls", "key.pem")
	got := serverSecretFiles(getenv, []string{"file:" + filepath.Join(dir, "secrets", "db.dsn"), "env:DATABASE_URL", ""}, store.EngineSQLite, db, tls)
	want := []string{
		filepath.Join(dir, "secrets", "db.dsn"),
		db, db + "-wal", db + "-shm", db + "-journal",
		tls,
		wantDefaultK8sSATokenPath,
		filepath.Join(dir, "keys", "audit.key"),
		filepath.Join(dir, "run", "token"),
		filepath.Join(wd, "relative", "passphrase"),
	}
	for _, path := range want {
		if !slices.Contains(got, path) {
			t.Errorf("serverSecretFiles = %v, missing %s", got, path)
		}
	}
	if len(got) != len(want) {
		t.Errorf("serverSecretFiles = %v, want exactly %v", got, want)
	}
	if got := serverSecretFiles(getenv, []string{"postgres://olivares@db/olivares"}, store.EnginePostgres, "postgres://olivares@db/olivares", ""); len(got) != 4 {
		t.Errorf("a PostgreSQL engine with no TLS key = %v, want only the three configured key files plus the default Kubernetes token path", got)
	}
}

// A relative value names the file the engine opens from its working directory at start, so
// it is protected there: a TLS key, a DSN file reference and a key file variable given
// relative to the directory the engine was started in.
func TestARelativeSecretFileIsProtectedWhereTheEngineOpensIt(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	env := map[string]string{"OLIVARES_DR_PASSPHRASE_FILE": "secrets/passphrase"}
	getenv := func(name string) string { return env[name] }
	got := serverSecretFiles(getenv, []string{"file:secrets/db.dsn"}, store.EnginePostgres, "postgres://olivares@db/olivares", "certs/key.pem")
	for _, path := range []string{filepath.Join(dir, "secrets", "db.dsn"), filepath.Join(dir, "certs", "key.pem"), filepath.Join(dir, "secrets", "passphrase")} {
		if !slices.Contains(got, path) {
			t.Errorf("serverSecretFiles = %v, missing %s", got, path)
		}
	}
}

func TestKeyWrapAndLedgerSecretFilesAreProtected(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	vars := []string{
		"OLIVARES_KEY_WRAP_AZURE_TOKEN_FILE",
		"OLIVARES_LEDGER_KMS_AZURE_TOKEN_FILE",
		"OLIVARES_KEY_WRAP_GCP_TOKEN_FILE",
		"OLIVARES_LEDGER_KMS_GCP_TOKEN_FILE",
		"OLIVARES_KEY_WRAP_VAULT_TOKEN_FILE",
		"OLIVARES_KEY_WRAP_VAULT_SECRET_ID_FILE",
		"OLIVARES_KEY_WRAP_VAULT_K8S_JWT_FILE",
		"OLIVARES_KEY_WRAP_VAULT_JWT_FILE",
		"OLIVARES_KEY_WRAP_VAULT_CLIENT_KEY_FILE",
		"OLIVARES_KEY_WRAP_KMIP_CLIENT_KEY_FILE",
		// Migration source namespace (OLIVARES_KEY_WRAP_OLD_*).
		"OLIVARES_KEY_WRAP_OLD_AZURE_TOKEN_FILE",
		"OLIVARES_KEY_WRAP_OLD_GCP_TOKEN_FILE",
		"OLIVARES_KEY_WRAP_OLD_VAULT_TOKEN_FILE",
		"OLIVARES_KEY_WRAP_OLD_VAULT_SECRET_ID_FILE",
		"OLIVARES_KEY_WRAP_OLD_VAULT_K8S_JWT_FILE",
		"OLIVARES_KEY_WRAP_OLD_VAULT_JWT_FILE",
		"OLIVARES_KEY_WRAP_OLD_VAULT_CLIENT_KEY_FILE",
		"OLIVARES_KEY_WRAP_OLD_KMIP_CLIENT_KEY_FILE",
		// External secret-store token files (Community and paid).
		"OLIVARES_SECRETREF_VAULT_TOKEN_FILE",
		"OLIVARES_SECRETREF_GCP_TOKEN_FILE",
		"OLIVARES_SECRETREF_AZURE_TOKEN_FILE",
		"OLIVARES_SECRETREF_INFISICAL_TOKEN_FILE",
		"OLIVARES_SECRETREF_K8S_TOKEN_FILE",
	}
	env := make(map[string]string, len(vars))
	for _, name := range vars {
		env[name] = filepath.Join(dir, strings.ToLower(name))
	}
	got := serverSecretFiles(func(name string) string { return env[name] }, nil, store.EnginePostgres, "postgres://olivares@db/olivares", "")
	for _, name := range vars {
		want := env[name]
		if !slices.Contains(got, want) {
			t.Errorf("%s (%s) missing from serverSecretFiles", name, want)
		}
	}
	// Default Kubernetes service-account token path must be protected even when no variable names it.
	gotUnset := serverSecretFiles(func(string) string { return "" }, nil, store.EnginePostgres, "postgres://olivares@db/olivares", "")
	if !slices.Contains(gotUnset, wantDefaultK8sSATokenPath) {
		t.Errorf("default Kubernetes service-account token path %s missing when env is unset: %v", wantDefaultK8sSATokenPath, gotUnset)
	}
}

func TestConfinementCarvesKeyServiceSecretFilesFromReadOnlyDir(t *testing.T) {
	if confine.Probe().Mode != confine.ModeLandlock {
		t.Skip("host has no Landlock confinement")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	etcDir := filepath.Join(root, "etc-external")
	wsDir := filepath.Join(root, "workspace")
	if err := os.MkdirAll(etcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		envKey   string
		fileName string
		sentinel string
	}{
		{"OLIVARES_KEY_WRAP_VAULT_TOKEN_FILE", "vault-token", "VAULT-TOKEN-SENTINEL"},
		{"OLIVARES_KEY_WRAP_VAULT_SECRET_ID_FILE", "vault-secret-id", "VAULT-SECRET-ID-SENTINEL"},
		{"OLIVARES_KEY_WRAP_KMIP_CLIENT_KEY_FILE", "kmip-client.key", "KMIP-CLIENT-KEY-SENTINEL"},
		{"OLIVARES_KEY_WRAP_AZURE_TOKEN_FILE", "azure-token", "AZURE-TOKEN-SENTINEL"},
		{"OLIVARES_LEDGER_KMS_AZURE_TOKEN_FILE", "ledger-azure-token", "LEDGER-AZURE-TOKEN-SENTINEL"},
		{"OLIVARES_KEY_WRAP_OLD_VAULT_TOKEN_FILE", "old-vault-token", "OLD-VAULT-TOKEN-SENTINEL"},
		{"OLIVARES_SECRETREF_VAULT_TOKEN_FILE", "secretref-vault-token", "SECRETREF-VAULT-TOKEN-SENTINEL"},
		{"OLIVARES_SECRETREF_K8S_TOKEN_FILE", "secretref-k8s-token", "SECRETREF-K8S-TOKEN-SENTINEL"},
	}
	env := make(map[string]string, len(cases))
	for _, tc := range cases {
		p := filepath.Join(etcDir, tc.fileName)
		if err := os.WriteFile(p, []byte(tc.sentinel+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		env[tc.envKey] = p
	}
	protected := serverSecretFiles(func(name string) string { return env[name] }, nil, store.EnginePostgres, "postgres://olivares@db/olivares", "")
	policy := confine.Policy{
		ReadWrite: []string{wsDir},
		ReadOnly:  []string{etcDir},
		Protect:   protected,
	}
	for _, tc := range cases {
		p := env[tc.envKey]
		cmd, _, err := confine.Command(context.Background(), policy, "/bin/cat", p)
		if err != nil {
			t.Fatalf("confine.Command(%s): %v", tc.envKey, err)
		}
		out, runErr := cmd.CombinedOutput()
		if runErr == nil || strings.Contains(string(out), tc.sentinel) {
			t.Errorf("confined child read %s (%s): err=%v out=%q", tc.envKey, p, runErr, string(out))
		}
	}
}

func TestFolderHoldingKeyServiceOrSecretRefFileIsRefused(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	secretRefDir := filepath.Join(base, "run-vault-agent")
	oldWrapDir := filepath.Join(base, "run-old-wrap")
	beside := filepath.Join(base, "project")
	for _, d := range []string{secretRefDir, oldWrapDir, beside} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	srToken := filepath.Join(secretRefDir, "token")
	oldToken := filepath.Join(oldWrapDir, "old-token")
	if err := os.WriteFile(srToken, []byte("sr-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldToken, []byte("old-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OLIVARES_SECRETREF_VAULT_TOKEN_FILE", srToken)
	t.Setenv("OLIVARES_KEY_WRAP_OLD_VAULT_TOKEN_FILE", oldToken)

	h, _ := folderServerDataEngine(t, t.TempDir(), filepath.Join(t.TempDir(), "olivares.db"), true)
	h.tenantA = createOrganizationFixture(t, h.st, "SecretFiles", "secretfiles").TenantID.String()

	for what, dir := range map[string]string{
		"secretref vault token folder": secretRefDir,
		"old key-wrap token folder":    oldWrapDir,
	} {
		code, out := h.registerFolder(dir)
		raw, _ := json.Marshal(out)
		if code != http.StatusBadRequest || !strings.Contains(string(raw), "where this server keeps its own data") {
			t.Errorf("registering %s (%s) = %d %s, want 400 naming server's own data", what, dir, code, raw)
		}
	}
	if code, out := h.registerFolder(beside); code != http.StatusCreated {
		raw, _ := json.Marshal(out)
		t.Fatalf("registering sibling folder beside secret dirs = %d %s, want 201", code, raw)
	}
}
