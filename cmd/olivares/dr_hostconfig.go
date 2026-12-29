// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bufio"
	"cmp"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/localinstall"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/store"
)

// The service of a package install takes its configuration from the env file its unit
// names (EnvironmentFile=/etc/olivares/olivares.env), and a command IT runs on that
// host by hand did not: `olivares dr backup` of a postgres-prod server read the data
// directory's stale audit key instead of the operator's key the server signs with, and
// called the healthy ledger «did not verify». A command that works on the installation
// now takes the server's OLIVARES_* values from that file, for every variable its own
// environment does not set, as systemd gives them to the service.

// installConfigFor names the env file of the installation whose data directory is
// dataDir, or "" when dataDir is not a package or service install. It is the root-owned
// install manifest that names it (localinstall.Load, the record uninstall trusts). A
// variable so a test can stand an installation up.
var installConfigFor = func(dataDir string) string {
	abs, err := filepath.Abs(dataDir)
	if err != nil {
		return ""
	}
	m, err := localinstall.Load(filepath.Join(abs, "install-manifest.json"), true)
	if err != nil || filepath.Clean(m.DataDir) != abs {
		return ""
	}
	return m.Config
}

// serverOnlyVariables are read by the service's unit, not by a command: the flags it
// appends to `olivares serve`.
var serverOnlyVariables = map[string]bool{"OLIVARES_EXTRA_ARGS": true}

// useServerConfiguration applies the server's env file to this command (see above) and
// says on stderr which file and variables it took. A file it cannot trust (not owned by
// root or by this account, or writable by others) is named and not used.
func useServerConfiguration(cmd *cobra.Command, dataDir string) error {
	path := installConfigFor(dataDir)
	if path == "" {
		return nil
	}
	values, err := readServerEnvFile(path)
	if err != nil {
		drNote(cmd, fmt.Sprintf("note: the server's configuration %s was not used: %v; give this command the variables the server runs with", path, err))
		return nil
	}
	var taken []string
	for key, value := range values {
		if serverOnlyVariables[key] || os.Getenv(key) != "" {
			continue
		}
		if err := os.Setenv(key, value); err != nil {
			return err
		}
		taken = append(taken, key)
	}
	if len(taken) > 0 {
		sort.Strings(taken)
		drNote(cmd, fmt.Sprintf("using the server's configuration from %s: %s", path, strings.Join(taken, ", ")))
	}
	return nil
}

// useServerConfigurationToChange is useServerConfiguration for a command that changes the store or
// its keys. Where the server's env file is there and not trusted, or this account cannot read it,
// such a command does not know the store and the keys of the server: it would change the SQLite file
// of the data directory, or sign with the wrong key. It is refused, unless its flags name the store.
// So is `olivares admin address` with nothing to change, and any other command that opens the store
// as a change does. A file that is not there says nothing about the server, and refuses nothing.
func useServerConfigurationToChange(cmd *cobra.Command, dataDir string) error {
	if path := installConfigFor(dataDir); path != "" && !cmd.Flags().Changed("engine") && !cmd.Flags().Changed("dsn") {
		if _, err := readServerEnvFile(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			fault, remedy := "cannot be read", "Let the account that runs this command read it (a package installs it as root:olivares, mode 0640)"
			var untrusted untrustedEnvFile
			if errors.As(err, &untrusted) {
				fault, remedy = "is not trusted", "Make it a regular file that root owns and only root can write"
			}
			return exitcode.New(exitcode.Conflict, fmt.Errorf("the server's configuration %s %s: %w; nothing was changed. The file names the store and the keys the server runs with. "+
				"%s, and run this command again; "+
				"or name the store with --engine and --dsn, and set the OLIVARES_* variables the server runs with", path, fault, err, remedy))
		}
	}
	return useServerConfiguration(cmd, dataDir)
}

// serverPostgresStore is the PostgreSQL store the service of the installation at dataDir
// runs on: the flags its unit gives `olivares serve`, --dsn among them (OLIVARES_EXTRA_ARGS
// in the env file the install manifest names, as `olivares setup` writes it for the
// postgres-prod profile), with the file that says so. ok is false for an installation
// whose service runs on SQLite, has no env file this account can trust, or names no
// --dsn: a command then opens the store the data directory holds, as before.
func serverPostgresStore(dataDir string) (config string, flags map[string]string, ok bool) {
	config = installConfigFor(dataDir)
	if config == "" {
		return "", nil, false
	}
	values, err := readServerEnvFile(config)
	if err != nil {
		return "", nil, false
	}
	flags = serveFlagValues(values["OLIVARES_EXTRA_ARGS"])
	if flags["engine"] != "postgres" || flags["dsn"] == "" {
		return "", nil, false
	}
	return config, flags, true
}

// serviceStore gives a command on a package install what the service runs with: its
// configuration, which names the keys that sign the audit ledger and seal the stored secrets,
// and, when the command names no store, the PostgreSQL store of the service with every role it is
// opened with. The data directory of such a server can still hold the store and the key of its
// first start: a change made there changes nothing, and an audit event signed with that key fails
// verification. A store its flags name (addServiceStoreFlags) stays as named.
func serviceStore(cmd *cobra.Command, cfg bootConfig) (bootConfig, error) {
	cfg.storeEngineExplicit = cmd.Flags().Changed("engine")
	// Empty for a command without the flag.
	cfg.OwnerDSN, _ = cmd.Flags().GetString("owner-dsn")
	cfg.AdminDSN, _ = cmd.Flags().GetString("admin-dsn")
	dir, err := resolveExistingDataDir(cfg.DataDir)
	if err != nil {
		return cfg, err
	}
	use := useServerConfigurationToChange
	if cfg.ReadOnly {
		use = useServerConfiguration
	}
	if err := use(cmd, dir); err != nil {
		return cfg, err
	}
	if cfg.DSN != "" || cfg.storeEngineExplicit && cfg.Engine != string(store.EnginePostgres) {
		return cfg, nil
	}
	if config, flags, ok := serverPostgresStore(dir); ok {
		cfg.Engine, cfg.DSN = string(store.EnginePostgres), flags["dsn"]
		cfg.OwnerDSN, cfg.AdminDSN = cmp.Or(cfg.OwnerDSN, flags["owner-dsn"]), cmp.Or(cfg.AdminDSN, flags["admin-dsn"])
		cfg.DirectDSN, cfg.PGPoolMode = flags["direct-dsn"], flags["pg-pool-mode"]
		drNote(cmd, fmt.Sprintf("the service of this installation runs on PostgreSQL (%s): using that store", config))
	}
	return cfg, nil
}

// bootServiceStore boots cmd on its serviceStore.
func bootServiceStore(cmd *cobra.Command, cfg bootConfig) (*engine, error) {
	cfg, err := serviceStore(cmd, cfg)
	if err != nil {
		return nil, err
	}
	cfg.Command, cfg.Version = cmd.CommandPath()+" …", version
	return boot(cmd.Context(), cfg)
}

// requireStoreWriter refuses a command that changes the store while an engine serves it. On
// PostgreSQL that engine holds the writer lease, so this boot is a standby and every write of it
// would fail, some of them after a file has changed. SQLite cannot tell.
func requireStoreWriter(eng *engine) error {
	if eng.store.Leader().Active() {
		return nil
	}
	return exitcode.New(exitcode.Conflict, errors.New("another node is serving this store. Stop every node and run this command again; nothing was changed"))
}

// serveFlagValues reads the long flags of a serve argument string, in the --name=value
// and --name value forms; the last occurrence wins, as for the command itself.
func serveFlagValues(args string) map[string]string {
	out := map[string]string{}
	fields := strings.Fields(args)
	for i := 0; i < len(fields); i++ {
		name, ok := strings.CutPrefix(fields[i], "--")
		if !ok || name == "" {
			continue
		}
		value, inline := "", false
		if n, v, found := strings.Cut(name, "="); found {
			name, value, inline = n, v, true
		}
		if !inline && i+1 < len(fields) && !strings.HasPrefix(fields[i+1], "--") {
			i++
			value = fields[i]
		}
		out[name] = strings.Trim(value, `"'`)
	}
	return out
}

// untrustedEnvFile is why readServerEnvFile does not use a file that is there: another account than
// root could have written what it says.
type untrustedEnvFile string

func (why untrustedEnvFile) Error() string { return string(why) }

// readServerEnvFile reads the OLIVARES_* assignments of a systemd EnvironmentFile.
func readServerEnvFile(path string) (map[string]string, error) {
	linfo, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if linfo.Mode()&os.ModeSymlink != 0 {
		return nil, untrustedEnvFile("it is a symbolic link")
	}
	if !linfo.Mode().IsRegular() {
		return nil, untrustedEnvFile("it is not a regular file")
	}
	f, err := os.Open(path) //nolint:gosec // the path the root-owned install manifest names
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(linfo, info) || !info.Mode().IsRegular() {
		return nil, untrustedEnvFile("it changed while opening")
	}
	if uid, known := infoOwner(info); known && uid != 0 && uid != os.Geteuid() {
		return nil, untrustedEnvFile(fmt.Sprintf("it is owned by uid %d, not root", uid))
	}
	if info.Mode().Perm()&0o022 != 0 {
		return nil, untrustedEnvFile(fmt.Sprintf("it is writable by group or others (mode %04o)", info.Mode().Perm()))
	}
	return parseServerEnv(f)
}

// parseServerEnv reads the OLIVARES_* assignments of a systemd EnvironmentFile's text.
func parseServerEnv(text io.Reader) (map[string]string, error) {
	values := map[string]string{}
	scanner := bufio.NewScanner(text)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		key, value, ok := strings.Cut(strings.TrimPrefix(line, "export "), "=")
		key = strings.TrimSpace(key)
		if !ok || !strings.HasPrefix(key, "OLIVARES_") {
			continue
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}
		values[key] = value
	}
	return values, scanner.Err()
}

// auditEventSigFailureLine formats the backup refusal when every unverified tenant has
// an intact hash chain whose per-event signatures failed under the loaded audit key.
// Because an intact chain with invalid per-event signatures can mean either a different
// signing key or events altered and rehashed without the key, the line names both causes
// and asserts neither, reports the loaded key, first failing sequence, and verified
// event count, and tells the operator how to distinguish them without bypassing checks.
// It returns "" when any unverified tenant failed for another reason.
func auditEventSigFailureLine(m *dr.Manifest, dataDir string) string {
	var details []string
	for _, t := range m.Tenants {
		if t.VerifiedAtBackup {
			continue
		}
		if t.VerifyReason != "events:event-sig-invalid" {
			return ""
		}
		if t.FirstBadEventSeq > 0 {
			details = append(details, fmt.Sprintf("%s:%s (first bad seq %d, %d event(s) verified)", short(t.Tenant), t.VerifyReason, t.FirstBadEventSeq, t.EventSigsVerified))
		} else {
			details = append(details, fmt.Sprintf("%s:%s (%d event(s) verified)", short(t.Tenant), t.VerifyReason, t.EventSigsVerified))
		}
	}
	if len(details) == 0 {
		return ""
	}
	source := filepath.Join(dataDir, "audit-signing.key")
	for _, env := range []string{envAuditWrapped, envAuditKey, envAuditKeyFile} {
		if strings.TrimSpace(os.Getenv(env)) != "" {
			source = env
		}
	}
	fp := "unknown"
	if k, err := loadAuditSigningKey(dataDir, slog.New(slog.NewTextHandler(io.Discard, nil)), withoutMinting()); err == nil {
		fp = dr.PubFingerprint(k.priv.Public().(ed25519.PublicKey))
	}
	return fmt.Sprintf("backup ABORTED: the chains of %d tenant(s) are intact, but their event signatures do not verify under the audit key this command loaded (%s, sha256 %s): %s. "+
		"Either the loaded key is not the one the server signs with, or events from the first bad seq on were changed. "+
		"Load the server's key (%s; on a package install it is the line in /etc/olivares/olivares.env) and run again; "+
		"if it still fails under that key, the ledger is damaged — run `olivares audit verify` and do not pass --allow-unverified",
		len(details), source, fp, strings.Join(details, ", "), envAuditKeyFile)
}
