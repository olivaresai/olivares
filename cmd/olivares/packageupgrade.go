// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/dr/opgate"
	coreengine "github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/store"
)

// installedPackageBinary is the path the packages (deb, rpm, apk, AUR) install the binary at.
// Only installedPackageSnapshotRequest reads it: a snapshot request exists only after the
// package's own upgrade script wrote it, and the engine confined by SELinux may not ask rpm,
// so the serve path keeps its check of the path (a development binary elsewhere must not
// consume the request). Whether a package OWNS a binary is the package manager's answer
// (packageowner.go). A variable so a test can stand a fake path in.
var installedPackageBinary = "/usr/bin/olivares"

// packageManagerRoute is how the package-owned binary is upgraded. The appliance unit
// is named because it renews the entitled-channel credential before it runs dnf, which a
// bare package-manager command would skip. One copy, for every refusal that names the route.
const packageManagerRoute = "upgrade it with the host's package manager (on Olivares AI Server: systemctl start olivares-appliance-update.service)"

// maxPreUpgradeSnapshots bounds the completed pre-migration snapshots retained
// under <data-dir>/backups/pre-upgrade so repeated upgrades, reinstalls, or swaps
// do not fill the data volume. The snapshot published by the current boot is
// always kept; older completed snapshots beyond this count are pruned only after
// the new snapshot is durably published and synced.
const maxPreUpgradeSnapshots = 3

// packageSnapshotSQLite is the indirection the snapshot-deadline test replaces.
var packageSnapshotSQLite = dr.SnapshotSQLite

func installedPackageSnapshotRequest() string {
	// os.Executable resolves a symlink used to invoke the installed binary.
	// A development binary on the same host must not consume package requests.
	exe, err := os.Executable()
	if err != nil || exe != installedPackageBinary {
		return ""
	}
	return "/var/lib/olivares-package/upgrade-snapshot"
}

// snapshotPackageUpgrade runs under boot's publication admission, before the
// store opens. Only the installed package's serve path requests it. No engine
// boot is used to capture or inspect the snapshot: that could migrate the source.
func snapshotPackageUpgrade(ctx context.Context, request, dataDir string, cfg store.Config) (string, error) {
	return snapshotPackageUpgradeWithOptions(ctx, request, dataDir, cfg, nil, syncDir)
}

func snapshotPackageUpgradeWithSchema(ctx context.Context, request, dataDir string, cfg store.Config, register func(store.ExtensionRegistry) error) (string, error) {
	return snapshotPackageUpgradeWithOptions(ctx, request, dataDir, cfg, register, syncDir)
}

func snapshotPackageUpgradeWithSync(ctx context.Context, request, dataDir string, cfg store.Config, syncDirectory func(string) error) (string, error) {
	return snapshotPackageUpgradeWithOptions(ctx, request, dataDir, cfg, nil, syncDirectory)
}

func snapshotPackageUpgradeWithOptions(ctx context.Context, request, dataDir string, cfg store.Config, register func(store.ExtensionRegistry) error, syncDirectory func(string) error) (string, error) {
	info, err := os.Lstat(request)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil // Fresh package installation: there is no upgrade request.
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > 128 {
		return "", fmt.Errorf("invalid snapshot request %s", request)
	}
	token, err := os.ReadFile(request)
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(string(token), "upgrade-snapshot.") {
		return "", fmt.Errorf("invalid snapshot request %s", request)
	}
	// No time limit: the snapshot of a large store on a slow disk takes as long as it takes,
	// and a start that cut it would never migrate. The unit (Type=simple) has no start timeout,
	// and a stop ends the unit's whole control group, pg_dump included. The log names the file
	// the operator can watch grow meanwhile.
	var identity, name string
	fresh := false // a store the package installed but never started: nothing to preserve
	switch cfg.Engine {
	case store.EngineSQLite:
		target, err := opgate.ResolveSQLiteTarget(cfg.DSN)
		if err != nil {
			return "", err
		}
		if target.Memory() {
			return "", fmt.Errorf("package upgrade requires a file-backed SQLite store")
		}
		if _, err := os.Stat(target.CanonicalPath()); errors.Is(err, os.ErrNotExist) {
			fresh = true
		} else if err != nil {
			return "", fmt.Errorf("inspect snapshot source: %w", err)
		}
		identity, name = target.CanonicalPath(), "olivares.db"
		cfg.DSN = target.DriverDSN()
	case store.EnginePostgres:
		// Identity excludes credentials: rotating a password does not replace the
		// snapshot, and no password-derived hash is exposed in a filename.
		auth, err := coreengine.ProbeConnAuthority(ctx, cfg)
		if err != nil {
			return "", err
		}
		if !auth.Posture.Reachable || auth.SystemIdentifier == "" {
			return "", fmt.Errorf("cannot establish PostgreSQL snapshot source identity; run olivares db check")
		}
		identity, name = auth.SystemIdentifier+"/"+auth.Database, "dump.pgcustom"
		if cfg.AdminDSN == "" && cfg.AllowPrivilegedRole && auth.Posture.RLSUnsafe() {
			// The operator already permitted this proven cross-tenant connection.
			// Never fall back to an ordinary FORCE-RLS application/owner role.
			cfg.AdminDSN = cfg.DSN
		}
	default:
		return "", fmt.Errorf("unsupported snapshot engine %q", cfg.Engine)
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(string(token)+"\x00"+string(cfg.Engine)+"\x00"+identity)))
	if upgradeSnapshotConsumed(dataDir, key) {
		// This request's migration already ran: a copy taken now would be of the migrated store.
		return "", nil
	}
	if fresh {
		// This start creates the store, so the request's migration runs on no data.
		slog.Info("package upgrade: no existing SQLite store to snapshot")
		return key, nil
	}
	if strings.HasPrefix(string(token), "upgrade-snapshot.if-needed.") && register != nil {
		// Package reinstalls of a removed package cannot always tell in maintainer
		// scripts whether the replaced package was the same version and edition or a
		// different one. Ask the store strictly read-only whether any migration or
		// guard transition is pending; skip the snapshot (and never ask for
		// --admin-dsn or pg_dump) only when the store already matches this binary.
		needs, nerr := coreengine.StoreNeedsMigration(ctx, cfg, register)
		if nerr == nil && !needs {
			slog.Info("package upgrade: store already matches this binary; skipping pre-migration snapshot")
			return key, nil
		}
		if nerr != nil {
			slog.Warn("package upgrade: could not verify whether migrations are pending; requiring pre-migration snapshot", "err", nerr)
		}
	}
	parent := filepath.Join(dataDir, "backups", "pre-upgrade")
	dest := filepath.Join(parent, key)
	complete := func() bool {
		st, err := os.Lstat(filepath.Join(dest, name))
		return err == nil && st.Mode().IsRegular() && st.Size() > 0
	}
	// MkdirAll may introduce both backups and pre-upgrade. Persist their
	// directory entries as well as the snapshot's rename. Repeat all three
	// syncs on retries: existence does not prove a prior sync succeeded.
	syncParents := func() error {
		for _, dir := range []string{parent, filepath.Dir(parent), filepath.Clean(dataDir)} {
			if err := syncDirectory(dir); err != nil {
				return fmt.Errorf("persist upgrade snapshot directory %s: %w", dir, err)
			}
		}
		return nil
	}
	if complete() {
		if err := syncParents(); err != nil {
			return "", wrapPreUpgradeSnapshotSpaceErr(parent, err)
		}
		prunePreUpgradeSnapshots(parent, key, syncDirectory)
		return key, nil
	}
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return "", wrapPreUpgradeSnapshotSpaceErr(parent, err)
	}
	// Before the new copy, so that the space of an abandoned one is free for it.
	removeAbandonedSnapshotStages(parent, claudeHookProcessStartedAt)
	stage, err := os.MkdirTemp(parent, ".snapshot-")
	if err != nil {
		return "", wrapPreUpgradeSnapshotSpaceErr(parent, err)
	}
	unlock, _ := tryLockDir(stage) // where nothing can be locked, no other start removes it either
	defer func() { _ = os.RemoveAll(stage); unlock() }()
	snapshot := filepath.Join(stage, name)
	started := time.Now()
	slog.Info("package upgrade: taking the pre-migration snapshot; migrations wait for it, with no time limit", "path", snapshot)
	serviceStatus("Taking the pre-migration snapshot of the store since " + started.UTC().Format("15:04:05 UTC") + " (" + snapshot + "); the upgrade's migrations wait for it.")
	if cfg.Engine == store.EngineSQLite {
		err = packageSnapshotSQLite(ctx, cfg.DSN, snapshot)
	} else {
		if cfg.AdminDSN == "" {
			// Configuration only an operator can add: starting again fails the same way.
			return "", exitcode.New(exitcode.Refused, fmt.Errorf("PostgreSQL upgrade snapshot requires --admin-dsn and pg_dump; add --admin-dsn=file:<path> to OLIVARES_EXTRA_ARGS in /etc/olivares/olivares.env and run sudo systemctl start olivares (see docs/UPGRADE-AND-ROLLBACK.md)"))
		}
		// The DR preflight verifies role authority AND that all pools reach the
		// same live database; a dump of a different admin database is no backup.
		if err = preflightPostgresDRWithPrivilege(ctx, drFlags{engineKind: "postgres", dsn: cfg.DSN,
			ownerDSN: cfg.OwnerDSN, adminDSN: cfg.AdminDSN}, "backup", cfg.AllowPrivilegedRole); err == nil {
			err = pgDumpRunner(ctx, "pg_dump", cfg.AdminDSN, snapshot)
			if errors.Is(err, exec.ErrNotFound) {
				return "", exitcode.New(exitcode.Refused, fmt.Errorf("PostgreSQL upgrade snapshot requires pg_dump; install the PostgreSQL client package and run sudo systemctl start olivares (see docs/UPGRADE-AND-ROLLBACK.md): %w", err))
			}
		}
	}
	if err != nil {
		return "", wrapPreUpgradeSnapshotSpaceErr(parent, err)
	}
	st, err := os.Stat(snapshot)
	if err != nil {
		return "", fmt.Errorf("inspect upgrade snapshot: %w", err)
	}
	if st.Size() == 0 {
		return "", fmt.Errorf("snapshot tool did not produce a nonempty file")
	}
	if err := os.Chmod(snapshot, 0o600); err != nil {
		return "", wrapPreUpgradeSnapshotSpaceErr(parent, err)
	}
	if err := syncSnapshotPath(snapshot); err != nil {
		return "", wrapPreUpgradeSnapshotSpaceErr(parent, err)
	}
	if err := syncDirectory(stage); err != nil {
		return "", wrapPreUpgradeSnapshotSpaceErr(parent, err)
	}
	// A nonempty destination directory cannot be replaced. Competing boots
	// may capture concurrently, but only the first complete snapshot wins;
	// neither may migrate until that snapshot has been published.
	if err := os.Rename(stage, dest); err != nil && !complete() {
		return "", wrapPreUpgradeSnapshotSpaceErr(parent, fmt.Errorf("publish upgrade snapshot: %w", err))
	}
	if err := syncParents(); err != nil {
		return "", wrapPreUpgradeSnapshotSpaceErr(parent, err)
	}
	prunePreUpgradeSnapshots(parent, key, syncDirectory)
	slog.Info("package upgrade: pre-migration snapshot ready", "path", filepath.Join(dest, name),
		"bytes", st.Size(), "took", time.Since(started).Round(time.Second))
	return key, nil
}

func wrapPreUpgradeSnapshotSpaceErr(parent string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, syscall.ENOSPC) || strings.Contains(strings.ToLower(err.Error()), "no space left on device") {
		return fmt.Errorf("no space left on disk while capturing the pre-migration snapshot under %s (no migrations were applied); free space on the data volume (older snapshots under %s may be removed) and restart olivares: %w", parent, parent, err)
	}
	return err
}

// snapshotStageName is the name os.MkdirTemp gives a capture's staging directory, and
// snapshotStageFiles is all that a capture writes in one: the copy, and what SQLite keeps beside it.
var snapshotStageName = regexp.MustCompile(`^\.snapshot-[0-9]+$`)

var snapshotStageFiles = map[string]bool{
	"olivares.db": true, "olivares.db-journal": true, "olivares.db-wal": true, "olivares.db-shm": true,
	"dump.pgcustom": true,
}

// removeAbandonedSnapshotStages removes the staging directories a start left when it was killed
// during its capture: each holds up to a full copy of the store, and nothing else removes them.
// One that is not certainly such a leftover stays, and the log names it and says why.
func removeAbandonedSnapshotStages(parent string, processStarted time.Time) {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), ".snapshot-") {
			continue
		}
		stage := filepath.Join(parent, e.Name())
		if err := removeAbandonedSnapshotStage(stage, processStarted); err != nil {
			slog.Warn("package upgrade: a snapshot folder stays, because it is not certain that a killed start left it; if nothing uses it, remove it to free its space", "path", stage, "reason", err)
			continue
		}
		slog.Info("package upgrade: removed the unfinished pre-migration snapshot of a start that was killed", "path", stage)
	}
}

// removeAbandonedSnapshotStage removes one staging directory, or says why it may not. A capture at
// work holds the lock of its directory; one of a release that took no lock keeps writing its file.
func removeAbandonedSnapshotStage(stage string, processStarted time.Time) error {
	if !snapshotStageName.MatchString(filepath.Base(stage)) {
		return errors.New("its name is not one that a capture gives")
	}
	unlock, locked := tryLockDir(stage)
	defer unlock()
	if !locked {
		return errors.New("another start may be writing it, or its filesystem has no locks")
	}
	info, err := os.Lstat(stage)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(stage)
	if err != nil {
		return err
	}
	recent := !info.ModTime().Before(processStarted)
	for _, e := range entries {
		if !e.Type().IsRegular() || !snapshotStageFiles[e.Name()] {
			return fmt.Errorf("it holds %q, which no capture writes", e.Name())
		}
		if info, err = e.Info(); err != nil {
			return err
		}
		recent = recent || !info.ModTime().Before(processStarted)
	}
	if recent {
		return errors.New("it was written after this start began")
	}
	// File by file and not RemoveAll: what is not named above is never removed.
	for _, e := range entries {
		if err := os.Remove(filepath.Join(stage, e.Name())); err != nil {
			return err
		}
	}
	return os.Remove(stage)
}

func isPreUpgradeSnapshotDir(name string) bool {
	if len(name) != 64 {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// prunePreUpgradeSnapshots keeps keepKey plus the newest completed snapshots up to
// maxPreUpgradeSnapshots under parent. Staging directories (.snapshot-*) and any
// unrecognized entries are left untouched.
func prunePreUpgradeSnapshots(parent, keepKey string, syncDirectory func(string) error) {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return
	}
	type candidate struct {
		name    string
		modTime time.Time
	}
	var others []candidate
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() || name == keepKey || !isPreUpgradeSnapshotDir(name) {
			continue
		}
		var mod time.Time
		if info, ierr := e.Info(); ierr == nil {
			mod = info.ModTime()
		}
		others = append(others, candidate{name: name, modTime: mod})
	}
	keepOthers := maxPreUpgradeSnapshots - 1
	if len(others) <= keepOthers {
		return
	}
	sort.Slice(others, func(i, j int) bool {
		if !others[i].modTime.Equal(others[j].modTime) {
			return others[i].modTime.After(others[j].modTime)
		}
		return others[i].name > others[j].name
	})
	removed := 0
	for _, old := range others[keepOthers:] {
		if err := os.RemoveAll(filepath.Join(parent, old.name)); err != nil {
			slog.Warn("package upgrade: could not prune old pre-migration snapshot", "path", filepath.Join(parent, old.name), "err", err)
			continue
		}
		removed++
	}
	if removed > 0 {
		if syncDirectory != nil {
			_ = syncDirectory(parent)
		}
		slog.Info("package upgrade: pruned old pre-migration snapshots", "dir", parent, "removed", removed, "kept", maxPreUpgradeSnapshots)
	}
}

// upgradeSnapshotConsumedPath records the digest of the last request whose migration ran.
// The engine cannot mark the request itself: the package owns it (root, read-only to the
// engine), and the snapshot is no record either, since operators delete old ones.
func upgradeSnapshotConsumedPath(dataDir string) string {
	return filepath.Join(dataDir, "upgrade-snapshot.consumed")
}

// upgradeSnapshotConsumed reads that record. A missing or unreadable record means
// "not consumed": the start then takes the snapshot, as it did before the record existed.
func upgradeSnapshotConsumed(dataDir, key string) bool {
	done, err := os.ReadFile(upgradeSnapshotConsumedPath(dataDir))
	return err == nil && strings.TrimSpace(string(done)) == key
}

// recordUpgradeSnapshotConsumed takes the digest snapshotPackageUpgrade returned and runs once
// the store has opened, so the request's migration ran. A record lost to a crash only repeats
// the snapshot on the next start.
func recordUpgradeSnapshotConsumed(dataDir, key string) error {
	return os.WriteFile(upgradeSnapshotConsumedPath(dataDir), []byte(key+"\n"), 0o600)
}

func syncSnapshotPath(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}
