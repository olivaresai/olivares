// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
)

// drEntryRule is how a backup treats one name the engine keeps in its data directory
// (sessions.ServerDataEntries, and the edition's editionPorts.serverDataEntries): how the
// bundle carries it, or why it leaves it out. Every such name has one
// (TestEveryNameOfTheDataDirectoryHasABackupRule), so what the backup finds there is either
// carried or left out by a rule; anything else is content no version declares, which the
// backup names as unknown (drSkippedDataTrees).
type drEntryRule struct {
	// carried says how the bundle carries the name; empty, the backup leaves it out.
	carried string
	// leftOut is why the backup leaves the name out.
	leftOut string
}

// drFileRules are the rules of the names of sessions.ServerDataEntries that are no data tree
// of drDataTrees, drDataTreesLeftOut or drSkippedTreeReasons: the store, the keys, and the
// engine's settings, markers, journals and logs.
var drFileRules = map[string]drEntryRule{
	"olivares.db*": {carried: "the store, as one consistent snapshot taken while the server runs (SQLite's VACUUM INTO), which holds what its journal files hold"},
	"vault.db":     {leftOut: "a name the engine keeps for itself so no folder is registered there; no version of the engine writes it"},
	"operator.db":  {leftOut: "a name the engine keeps for itself so no folder is registered there; no version of the engine writes it"},
	"postgres":     {leftOut: "a local PostgreSQL's own files; the backup of a PostgreSQL server carries its database through pg_dump"},
	"*.key": {carried: "sealed in the bundle: the signing, secret-store, TOTP, SSO, eventing, memory portability and local communication keys, the TLS keys and the ACME account key (custodyKeyFiles), and the license (dr_license.go); " +
		"left out on purpose: erasure-tombstone.key and erasure-tombstone-next.key, which never leave the data directory (erasurewiring.go), dr-recovery.key, the passphrase of the console's own backups, which no bundle holds, " +
		"secret-store-next.key, a key rotation not finished, which the backup names, and totp-seed-next.key, one that the next start settles before any backup"},
	"*.key.lost":                        {leftOut: "the mark a start leaves beside a missing sealer key file while the store keeps, or may keep, values sealed under it; the start of a restored server weighs its keys again (sealerkeys.go)"},
	"*.key.unusable-*":                  {leftOut: "a sealer key file that held no whole key, set aside when a new key took its place (sealerkeys.go)"},
	"*.sealed":                          {leftOut: "no version of the engine writes one in the data directory; the operator's own is left out by the variable that names it (drExternalCustodyReason)"},
	"*.crt":                             {carried: "sealed in the bundle: the certificate the server serves and its own pair (custodyKeyFiles)"},
	"*.crt.ca":                          {carried: "sealed in the bundle: the server's own authority (custodyKeyFiles)"},
	"tls.*":                             {carried: "sealed in the bundle: the TLS files the server keeps beside its certificate (secure.TLSCustodyFiles, custodyKeyFiles); the stages of an operation not finished are left out, as a restore removes them (secure.TLSWorkFiles)"},
	"acme.json":                         {carried: "sealed in the bundle: the ACME settings of the certificate the server renews by itself (custodyKeyFiles)"},
	"acme-credential-namespace":         {carried: "sealed in the bundle, with the ACME settings it belongs to (custodyKeyFiles)"},
	"*.token":                           {leftOut: "the setup token, which only a server not set up yet reads, and the local operator's credential, which the engine leaves again for its account at its start (ensureLocalOperatorToken)"},
	"sftp-host-key":                     {carried: "sealed in the bundle: the host key of the server's SFTP listener, so its clients find the same server (custodyKeyFiles)"},
	"*.pre-restore-*":                   {leftOut: "what an earlier restore set aside"},
	"*.partial":                         {leftOut: "a download not finished"},
	"install-id":                        {leftOut: "this installation's anonymous id for staged updates, which a new installation makes again"},
	"license-trust.json":                {carried: "sealed in the bundle with the license (dr_license.go)"},
	"license-crl.json":                  {leftOut: "the license service's revocation list, which the server fetches again"},
	"license-crl.lock":                  {leftOut: "a lock, which belongs to the process that holds it"},
	"channel-credential.tok":            {carried: "sealed in the bundle with the license (dr_license.go)"},
	"activation-refresh.json":           {carried: "sealed in the bundle with the license (dr_license.go)"},
	"activation.lock":                   {leftOut: "a lock, which belongs to the process that holds it"},
	"activation.request.lock":           {leftOut: "a lock, which belongs to the process that holds it"},
	"instance-fingerprint":              {leftOut: "the identity of this host, for a host without a machine id; the license names the host it runs on"},
	"console.json":                      {leftOut: "the addresses the server serves, which it writes again at its start"},
	"console-port":                      {leftOut: "the console port this host's service saved, which belongs to the host"},
	"module-profile.json":               {leftOut: "a copy of the settings record the store holds, which the server writes again at its start"},
	"install-manifest.json":             {leftOut: "the record of the package installed on this host, which its installer writes"},
	"enterprise-activation.json":        {leftOut: "the add-on activation manifest, which the server writes again from the deployment's settings; the add-ons' configuration is carried (enterprise-activation.d)"},
	"enterprise-activation.lock":        {leftOut: "a lock, which belongs to the process that holds it"},
	"enterprise-activation.audit.jsonl": {carried: "sealed in the bundle: audit records a command made with the server stopped, which the server appends to its audit ledger at its next start (custodyKeyFiles)"},
	"enterprise-activation.audit.draining.jsonl": {carried: "sealed in the bundle: audit records a start took and did not finish appending (custodyKeyFiles)"},
	"upgrade-audit.log":                          {carried: "sealed in the bundle: forced-downgrade audit records written by `olivares upgrade --force-rollback` (custodyKeyFiles)"},
	"settings-restart.marker":                    {leftOut: "a marker that the settings wait for a restart, which a restore's own start answers"},
	"execution-environment-id":                   {carried: "sealed in the bundle: the identity that binds the provider accounts to this server (custodyKeyFiles)"},
	"data-directory-id":                          {leftOut: "the identity of this data directory, by which the servers of one database tell whether they share it; a restored data directory gets one of its own"},
	"upgrade-snapshot.consumed":                  {leftOut: "a marker of this host's package upgrade"},
	"erasure-tombstones.jsonl":                   {leftOut: "the erasure tombstones, which never leave the data directory, so no restore brings an erased person back (erasurewiring.go)"},
	"erasure-replay.pending":                     {leftOut: "a marker a restore leaves for the next start"},
	"restored-sessions.pending":                  {leftOut: "a marker a restore leaves for the next start"},
	"restored-homes.pending":                     {leftOut: "a marker a restore leaves for the next start"},
	"console-restore.pending":                    {leftOut: "a marker a restore leaves for the next start"},
	"dr-restore.in-progress":                     {leftOut: "a marker an interrupted restore leaves until a restore finishes"},
	"host-metrics.jsonl":                         {leftOut: "this host's own measures"},
	"olivares.log":                               {leftOut: "the server's log file"},
	"*.log":                                      {leftOut: "the server's log file; upgrade-audit.log is carried, and any other name is unknown"},
	"setup.token":                                {leftOut: "the setup token, which only a server not set up yet reads"},
	"operator.token":                             {leftOut: "the local operator's credential, which the engine leaves again for its account at its start (ensureLocalOperatorToken)"},
	"launchd-run.sh":                             {leftOut: "this host's service wrapper, which the installer writes"},
	"session-ceilings.json":                      {leftOut: "what the server last found about this host's ceilings, which it finds again"},
	"process-view.json*":                         {leftOut: "this host's last process-view check, which the server makes again"},
	"tool-home-check.json*":                      {leftOut: "this host's last SELinux check of the tools' homes, which the server makes again"},
	"engine-start.json*":                         {leftOut: "the record of the program this host last started"},
	"forwarded-values-masked":                    {leftOut: "a marker of a mask the server made once"},
	"mask-unproven":                              {leftOut: "the list of the tools' files whose mask is unproven, which the backup names when it is not empty"},
	"runtime-homes":                              {leftOut: "the account homes of each session run on a node, made again for each run"},
	"named-homes":                                {leftOut: "a name the engine keeps for itself so no folder is registered there"},
	"files":                                      {carried: "as the registered folders it holds: each person's own folder, My files, is registered (a folder registered with backup: false is named)"},
	"airgap":                                     {leftOut: "the offline repository staged on this host, which an operator stages again"},
	"exports":                                    {leftOut: "what an operator's tooling writes there for an observation source, which it writes again"},
	"communication-content-keyring.json":         {carried: "sealed in the bundle: the local communication keyring that seals messages at rest (custodyKeyFiles)"},
	"communication-cursor-keyring.json":          {carried: "sealed in the bundle: the local communication keyring that signs inbox continuations (custodyKeyFiles)"},
	"tools.jobs":                                 {carried: "as a data tree: the journal of the tools' installations, each job's state and receipt, which the console lists beside the installed tools the bundle carries"},
	"session-cockpit":                            {carried: "as a data tree, as it is: the session cockpit's folder an Olivares AI Engineer or Olivares AI Business install left, so a paid install that serves the restored data directory finds its nodes, enrollments, node CA and policies"},
	"tool-tmp.lock":                              {leftOut: "the lock of the tools' temporary folder, which belongs to the process that holds it"},
	"*.dr-control.lock":                          {leftOut: "the lock a DR command takes so that no other one runs at the same time, which belongs to the process that holds it"},
	".gitignore":                                 {leftOut: "the marker the engine writes so that Git never takes the data directory in, which it writes again at its start"},
	"dr-recovery.key":                            {leftOut: "the passphrase of the server's own scheduled backups, which no bundle holds: a bundle sealed under it cannot carry it"},
	"erasure-tombstone.key":                      {leftOut: "the key of the erasure tombstones, which never leaves the data directory (erasurewiring.go)"},
	"erasure-tombstone-next.key":                 {leftOut: "a rotation of the key of the erasure tombstones not finished, which the next start settles (cmd_keys_rotate_erasure.go)"},
	"erasure-tombstones-next.jsonl":              {leftOut: "a rotation of the key of the erasure tombstones not finished, which the next start settles (cmd_keys_rotate_erasure.go)"},
	"secret-store-next.key":                      {leftOut: "a key rotation not finished, which the backup names"},
	"totp-seed-next.key":                         {leftOut: "a key rotation not finished: a backup is refused until the next start settles it (totpkeyrotation.go)"},
	"*.ca.uncovered":                             {leftOut: "the names this server serves that its own authority does not permit, which it works out again at each start (secure.TLSWorkFiles)"},
	".*":                                         {leftOut: "a hidden name, where a tool keeps its own login when the data directory is the engine account's home; the tools' sign-ins are carried (tool-logins)"},
}

// drNonEngineRules are names the backup itself, the filesystem, a snapshot tool or the container
// image leaves in the data directory, which are no server data entry: a bundle written there, and
// what a filesystem or a snapshot tool keeps at the root of a mount point when the data directory
// is one, the file the container image gives each new volume, and the data directory the console
// prepares when it restores a PostgreSQL backup. A hidden
// name among them would match the server's hidden entries too: its own reason here comes first
// (drFilesystemReason).
var drNonEngineRules = map[string]drEntryRule{
	"restored-postgres-*": {leftOut: "the data directory of a PostgreSQL restore the console made into another database, which belongs to that restored server"},
	"*.drbundle":          {leftOut: "a DR bundle; a backup does not carry another backup"},
	"lost+found":          {leftOut: "the folder ext2, ext3 and ext4 keep at the root of a filesystem for what fsck recovers, when the data directory is a mount point"},
	"aquota.user":         {leftOut: "a disk quota file at the root of a filesystem with user quotas, when the data directory is a mount point"},
	"aquota.group":        {leftOut: "a disk quota file at the root of a filesystem with group quotas, when the data directory is a mount point"},
	"quota.user":          {leftOut: "a disk quota file (the older format) at the root of a filesystem with user quotas, when the data directory is a mount point"},
	"quota.group":         {leftOut: "a disk quota file (the older format) at the root of a filesystem with group quotas, when the data directory is a mount point"},
	".snapshots":          {leftOut: "the folder snapper keeps its Btrfs snapshots in, when the data directory is a subvolume it snapshots"},
	".snapshot":           {leftOut: "the folder an NFS server (NetApp and others) shows its snapshots in, when the data directory is on such a share"},
	".zfs":                {leftOut: "the folder ZFS shows its snapshots in, when the data directory is a dataset with snapdir=visible"},
	".volume-owner.txt":   {leftOut: "the file the container image keeps in its data directory, so that Docker gives a new volume to the server's account; a new volume gets its own"},
}

// drLeaveOutVariable names the top-level files and folders of the data directory that are the
// administrator's own, comma-separated: a backup leaves each of them out and records it in the
// manifest, instead of naming it as content no version of the server declares and exiting 7.
// It never leaves out a name the server keeps (drKnownName).
const drLeaveOutVariable = "OLIVARES_DR_LEAVE_OUT"

// drAdministratorsOwn is the set drLeaveOutVariable names in this process's environment: exact
// names of entries of the data directory, so a value with a slash names nothing.
func drAdministratorsOwn() map[string]bool {
	own := map[string]bool{}
	for _, name := range strings.Split(os.Getenv(drLeaveOutVariable), ",") {
		if name = strings.TrimSpace(name); name != "" {
			own[name] = true
		}
	}
	return own
}

// drFilesystemReason is the reason drNonEngineRules gives name, if one of its patterns
// matches it.
func drFilesystemReason(name string) (string, bool) {
	lower := strings.ToLower(name)
	for _, pattern := range slices.Sorted(maps.Keys(drNonEngineRules)) {
		if ok, _ := filepath.Match(pattern, lower); ok {
			return drNonEngineRules[pattern].leftOut, true
		}
	}
	return "", false
}

// drCensusTrees are the entries of the data directory the census declares a store in
// (store.OutsidePresence.SQLiteEntry), in the order the contributions name them: a backup
// carries each as a data tree, so the backup and the erasure read the same list of stores.
func drCensusTrees() []string {
	var out []string
	for _, c := range censusContributions() {
		for _, p := range c.Presence {
			if p.SQLiteEntry != "" && !slices.Contains(out, p.SQLiteEntry) {
				out = append(out, p.SQLiteEntry)
			}
		}
	}
	return out
}

// drCarriedTrees are the data directory's subtrees a backup carries: drDataTrees, then every
// entry the census declares a store in (drCensusTrees).
func drCarriedTrees() []string {
	out := slices.Clone(drDataTrees)
	for _, name := range drCensusTrees() {
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// drEntryRuleOf is the rule of pattern, one name of the server data entries: carried when it is
// a carried tree, left out when it is a tree left out, or its rule in drFileRules, the edition's
// (editionPorts.drEntryRules) and drNonEngineRules.
func drEntryRuleOf(pattern string) (drEntryRule, bool) {
	if slices.Contains(drCarriedTrees(), pattern) {
		if r, ok := thisEdition.drEntryRules[pattern]; ok && r.carried != "" {
			return r, true
		}
		if r, ok := drFileRules[pattern]; ok && r.carried != "" {
			return r, true
		}
		return drEntryRule{carried: "as a data tree, sealed in the bundle"}, true
	}
	for _, l := range drDataTreesLeftOut {
		if l.name == pattern {
			return drEntryRule{leftOut: l.reason}, true
		}
	}
	if reason, ok := drSkippedTreeReasons[pattern]; ok {
		return drEntryRule{leftOut: reason}, true
	}
	for _, rules := range []map[string]drEntryRule{drFileRules, thisEdition.drEntryRules, drNonEngineRules} {
		if r, ok := rules[pattern]; ok {
			return r, true
		}
	}
	return drEntryRule{}, false
}

// drKnownName reports whether name, one name in the data directory, is one the backup has a
// rule for: a server data entry of this build or a name of drNonEngineRules.
func drKnownName(name string) bool {
	if sessions.IsServerDataEntry(name, thisEdition.serverDataEntries...) {
		return true
	}
	_, ok := drFilesystemReason(name)
	return ok
}

// drNameRule is the rule of name, one name of the data directory: a filesystem's or a snapshot
// tool's (drNonEngineRules) first, then the rule of the most specific server data entry it
// matches, the one with the most characters that are not a wildcard, so that
// olivares.db.pre-restore-1 is what a restore set aside and not the store, and .gitignore is
// the engine's marker and not a tool's hidden login.
func drNameRule(name string) (pattern string, rule drEntryRule, ok bool) {
	lower := strings.ToLower(name)
	for _, p := range slices.Sorted(maps.Keys(drNonEngineRules)) {
		if m, _ := filepath.Match(p, lower); m {
			return p, drNonEngineRules[p], true
		}
	}
	best := -1
	for _, p := range append(sessions.ServerDataEntries(), thisEdition.serverDataEntries...) {
		if m, _ := filepath.Match(p, lower); !m {
			continue
		}
		if n := len(strings.NewReplacer("*", "", "?", "").Replace(p)); n > best {
			if r, found := drEntryRuleOf(p); found {
				best, pattern, rule, ok = n, p, r, true
			}
		}
	}
	return pattern, rule, ok
}

// drLeftOutNoticed says, for each name a backup leaves out that installed servers keep (the lab's
// census, TestEveryNameTheCensusFoundHasABackupRule), what a person notices on a server restored
// from the bundle: what it misses, or that it misses nothing because the server makes it again.
var drLeftOutNoticed = map[string]string{
	".*":                          "nothing a person uses: the engine account's own settings; the tools' sign-ins are carried (tool-logins)",
	"*.dr-control.lock":           "nothing: a lock belongs to the process that holds it",
	"activation.lock":             "nothing: a lock belongs to the process that holds it",
	"activation.request.lock":     "nothing: a lock belongs to the process that holds it",
	"enterprise-activation.lock":  "nothing: a lock belongs to the process that holds it",
	"tool-tmp.lock":               "nothing: a lock belongs to the process that holds it",
	".gitignore":                  "nothing: the engine writes it again at its start",
	".volume-owner.txt":           "nothing: a new volume gets it from the container image",
	"backups":                     "the Backups page lists only the bundles in the restored server's backup folder: copy the bundles you keep there to see them",
	"connect":                     "on the same host, connect/ license-service identity files are carried via license custody; on another host or without a license, re-activate to bind this host",
	"console.json":                "nothing: the server writes it again at its start",
	"dr-recovery.key":             "the scheduled backups the old server took open only with this key: keep a copy of it off the host with them",
	"engine-start.json*":          "nothing: the server writes it again at its start",
	"enterprise-activation.json":  "nothing: the server writes it again from the deployment's settings",
	"forwarded-values-masked":     "nothing: without the marker the server makes that mask once more",
	"home":                        "nothing a person uses: the engine account's own home; the homes of the persons' accounts are carried",
	"host-metrics.jsonl":          "the host's last 24 hours of load, memory and disk use start empty on the restored host",
	"data-directory-id":           "nothing: the server gives the restored data directory an identity of its own",
	"install-id":                  "nothing: a new installation makes a new id",
	"install-manifest.json":       "nothing: the package's installer writes it on the host it installs",
	"mask-unproven":               "nothing: a backup refuses while it lists a file, so a bundle stands for no such list",
	"module-profile.json":         "nothing: the server writes it again from the store",
	"olivares.log":                "local server log text starts fresh on the restored host (the signed audit ledger and upgrade-audit.log are carried)",
	"operator.token":              "nothing: the server writes the local operator's credential again at its start",
	"setup.token":                 "nothing: the setup token serves only a server not set up yet",
	"*.token":                     "nothing: the server writes the local operator's credential again at its start, and the setup token serves only a server not set up yet",
	"process-view.json*":          "nothing: the server checks again",
	"tool-home-check.json*":       "nothing: the server checks again",
	"session-ceilings.json":       "nothing: the server finds the ceilings again",
	"*.key.lost":                  "nothing: a start weighs the sealer keys again, and `olivares doctor` names one that is lost",
	"*.key.unusable-*":            "nothing: the file held no key, and the bundle carries the one in its place",
	"*.pre-restore-*":             "nothing of the restored server: what an earlier restore set aside on the old host",
	"upgrade-snapshot.consumed":   "nothing: a start without it takes the pre-upgrade snapshot again when a package upgrade asks for one",
	"*.ca.uncovered":              "nothing: the server works the names out again at its start",
	"run":                         "the sessions that ran on the old server do not run on the restored one; their records are carried",
	"public":                      "nothing: the server writes it again",
	"podman-client":               "nothing a person uses: the engine account's container client sets up its own state again",
	sessionAttachmentDirName:      "images attached to earlier session messages are not present on the restored server",
	sessionWorktreeDirName:        "session Git worktrees (including any uncommitted changes inside them) are not carried",
	sessionTerminalHistoryDirName: "an open terminal of the old server shows no earlier output on the restored one",
	"tmp":                         "nothing: temporary files",
	"tool-tmp":                    "nothing: temporary files",
}

// drUnknownContentError is the end of a backup that wrote its bundle and found content of the
// data directory it has no rule for: the bundle is not the whole server, so the command exits
// with exitcode.Degraded (7), names each path and says what to do, while a scheduled backup
// still keeps its bundle.
func drUnknownContentError(unknown []dr.NotIncluded) error {
	return fmt.Errorf("the bundle is written and kept, but it does not carry %s of the data directory, which no version of the server declares, "+
		"so a restore from this bundle does not bring %s back. %s",
		drUnknownList(unknown), drThem(unknown), drUnknownRemedy(unknown))
}

// drUnknownList names each path of unknown.
func drUnknownList(unknown []dr.NotIncluded) string {
	if len(unknown) == 1 {
		return unknown[0].Path
	}
	return "these files or folders: " + strings.Join(drPaths(unknown), ", ")
}

func drThem(unknown []dr.NotIncluded) string {
	if len(unknown) == 1 {
		return "it"
	}
	return "them"
}

// drUnknownRemedy says what to do with unknown content, with the exact value of
// drLeaveOutVariable that leaves it all out.
func drUnknownRemedy(unknown []dr.NotIncluded) string {
	names := make([]string, len(unknown))
	for i, n := range unknown {
		names[i] = n.Name
	}
	return fmt.Sprintf("If it is yours, move it out of the data directory, or leave it out of every backup with %s=%s "+
		"in the environment of `olivares dr backup` and, for the console's and the scheduled backups, in the server's "+
		"environment file (/etc/olivares/olivares.env), then restart the server; the next backup records it as left out and exits 0. "+
		"If the server wrote it, keep a copy of it with the bundle and report it",
		drLeaveOutVariable, strings.Join(names, ","))
}

// drNotCarried is what a person restoring or checking m is told that it does not hold, one line
// each: the stores of drMissingStoreTrees and the files of drMissingFiles. dataDir is where it is
// restored, or "" when it is only checked.
func drNotCarried(m *dr.Manifest, dataDir string) []string {
	return append(drMissingStoreTrees(m, dataDir), drMissingFiles(m, dataDir)...)
}

// drMissingFiles names, in one line, the server's own files that a bundle from before 1.0.6 (no
// edition) does not carry: those versions left them out without a word, so whether the server that
// took it had them is not known. Files of dataDir with those names are not touched by the restore.
func drMissingFiles(m *dr.Manifest, dataDir string) []string {
	if m == nil || m.Edition != "" {
		return nil
	}
	carried := map[string]bool{}
	for _, kr := range m.Keys {
		carried[kr.Name] = true
	}
	groups := []struct {
		names []string
		what  string
	}{
		{acmeCustodyFiles, "without them the server does not renew its certificate by ACME"},
		{[]string{sessionSFTPHostKeyFile}, "without it SFTP clients meet a new host key"},
		{[]string{upgradeAuditLogFile}, "the record of forced downgrades"},
	}
	if thisEdition.name != "community" || m.License != nil {
		groups = append(groups, struct {
			names []string
			what  string
		}{[]string{activationAuditJournalFile, activationAuditDrainingFile}, "activation records that had not reached the audit ledger"})
	}
	var missing, here []string
	for _, g := range groups {
		var names []string
		for _, name := range g.names {
			if carried[name] {
				continue
			}
			names = append(names, name)
			if dataDir == "" {
				continue
			}
			if _, err := os.Lstat(filepath.Join(dataDir, name)); err == nil {
				here = append(here, name)
			}
		}
		if len(names) > 0 {
			missing = append(missing, strings.Join(names, ", ")+" ("+g.what+")")
		}
	}
	if len(missing) == 0 {
		return nil
	}
	where := "the data directory"
	if dataDir != "" {
		where = dataDir
	}
	line := fmt.Sprintf("this bundle was made by a version before 1.0.6, which left these files of the data directory out without saying so: %s. "+
		"A restore cannot bring them back: if the server that took it had any of them and you kept copies, put the copies in %s, "+
		"with mode 0600 and owned by the account the server runs as (with SELinux, run restorecon on them), before you start the restored server",
		strings.Join(missing, "; "), where)
	if len(here) > 0 {
		line += fmt.Sprintf(". The restore leaves this server's own %s in place", strings.Join(here, ", "))
	}
	return []string{line}
}

// drMissingStoreTrees names the census's store entries (drCensusTrees) that m does not carry
// (not in m.Trees, and not left out because no store key was in effect).
//   - A 1.0.6+ Community bundle (m.Edition == "community") never had a paid store and emits no warning.
//   - A 1.0.0 to 1.0.5 SQLite bundle (m.Edition == "") emits a direct warning when it is known to come
//     from a paid install (m.License != nil or the store was listed in m.NotIncluded), and a conditional
//     warning when origin cannot be told (Community vs pre-1.0.2 paid bundle).
//   - A 1.0.0 to 1.0.5 PostgreSQL bundle (m.Edition == "") warns that while pg_dump carries the cockpit
//     schema, any node key and certificate stored in the data directory were not carried.
func drMissingStoreTrees(m *dr.Manifest, dataDir string) []string {
	if m == nil {
		return nil
	}
	if m.Edition == "community" {
		return nil
	}
	handled := map[string]bool{}
	for _, t := range m.Trees {
		if t.Kind == dr.TreeKindData {
			handled[t.Name] = true
		}
	}
	if m.Masking != nil {
		for _, name := range m.Masking.DataTreesLeftOut {
			handled[name] = true
		}
	}
	inNotIncluded := map[string]bool{}
	for _, n := range m.NotIncluded {
		if n.Kind == dr.TreeKindData || n.Kind == dr.NotIncludedUnknown {
			inNotIncluded[n.Name] = true
		}
	}
	var out []string
	for _, name := range drCensusTrees() {
		if handled[name] {
			continue
		}
		what := "a module's own store"
		if r, ok := thisEdition.drEntryRules[name]; ok && r.carried != "" {
			what = r.carried
		}
		where := "the data directory"
		existsLocally := false
		if dataDir != "" {
			where = filepath.Join(dataDir, name)
			if _, err := os.Lstat(where); err == nil {
				existsLocally = true
			}
		}
		if m.EngineKind == string(store.EnginePostgres) {
			// A 1.0.6+ PostgreSQL bundle carries session-cockpit whenever that directory existed on
			// the source server; its absence in a bundle with Edition set simply means that server
			// was not a node with files there. Only pre-1.0.6 bundles (Edition == "") or bundles
			// that recorded the folder in NotIncluded warrant a node-key warning.
			if m.Edition != "" && !inNotIncluded[name] {
				continue
			}
			out = append(out, fmt.Sprintf("this PostgreSQL bundle was made before %s was carried as a data folder: the database dump carries the database tables, "+
				"but if the server that took it was a node with its own key and certificate in %s, a restore cannot bring them back — put back a copy in %s before starting the server or enroll the node again",
				name, name, where))
			continue
		}
		knownPaid := m.Edition != "" || m.License != nil || inNotIncluded[name]
		if !knownPaid {
			out = append(out, fmt.Sprintf("this bundle was made before %s (%s) was carried and does not record which edition took it; "+
				"if the server that took it ran Olivares AI Engineer or Olivares AI Business, a restore cannot bring %s back — put back any copy of that folder, taken with the server stopped, in %s before starting the server (if it came from Olivares AI Community, ignore this warning)",
				name, what, name, where))
			continue
		}
		if existsLocally {
			// A restore in place writes only what the bundle carries: the folder there stays.
			out = append(out, fmt.Sprintf("this bundle does not carry %s (%s): the version that took it did not carry it. "+
				"The restore leaves %s as it is now, so the restored server reads it beside the restored store",
				name, what, where))
			continue
		}
		out = append(out, fmt.Sprintf("this bundle does not carry %s (%s): the version that took it did not carry it, so a restore cannot bring it back. "+
			"If you kept a copy of that folder, taken with the server stopped, put it back in %s before you start the server",
			name, what, where))
	}
	return out
}

// drCarriedFileSet are the names of the files at the top of dataDir this backup carries: what it
// sealed (keyRefs and licenseCustody, not what a rule says it would), and on SQLite the store it
// took its snapshot of, with the files SQLite keeps beside it.
func drCarriedFileSet(dataDir string, engine store.Engine, dsn string, keyRefs []dr.KeyRef, licenseCustody *dr.LicenseCustody) map[string]bool {
	carried := map[string]bool{}
	for _, kr := range keyRefs {
		if kr.Name != "" {
			carried[filepath.Base(kr.Name)] = true
		}
	}
	if licenseCustody != nil {
		for _, f := range licenseCustody.Files {
			if f.Name != "" && !strings.Contains(f.Name, "/") {
				carried[f.Name] = true
			}
		}
	}
	if engine == store.EngineSQLite {
		srcDB := dsn
		if srcDB == "" {
			srcDB = filepath.Join(dataDir, "olivares.db")
		}
		// The store may be named through a link to the data directory: the folders are compared,
		// not their paths.
		data, err1 := os.Stat(dataDir)
		dir, err2 := os.Stat(filepath.Dir(srcDB))
		if err1 == nil && err2 == nil && os.SameFile(data, dir) {
			for _, side := range []string{"", "-wal", "-shm", "-journal"} {
				carried[filepath.Base(srcDB)+side] = true
			}
		}
	}
	return carried
}

// drIsCustodyFile reports whether name is one of the exact top-level custody files a backup
// carries when it is a regular file (signing keys, sealer keys, TLS/ACME files, state files,
// execution-environment-id, or license custody files).
func drIsCustodyFile(dataDir, name string) bool {
	if strings.HasSuffix(name, "-signing.key") {
		return true
	}
	switch name {
	case memoryPortabilityKeyFile, localCommunicationContentKeyFile, localCommunicationCursorKeyFile, executionEnvironmentFile:
		return true
	}
	for _, k := range sealerKeyFiles {
		if k.Name == name {
			return true
		}
	}
	for _, s := range drCustodyStateFiles {
		if s == name {
			return true
		}
	}
	for _, f := range dataDirTLSCustody(dataDir) {
		if filepath.Base(f.Path) == name {
			return true
		}
	}
	for _, l := range dr.LicenseCustodyNames {
		if l == name {
			return true
		}
	}
	return false
}

// drExternalCustodyReason reports whether name, a file at the top of dataDir, is a signing key,
// sealer key, or execution-environment-id currently supplied via environment variable (and
// therefore intentionally omitted from the bundle). A signing key file the operator holds has
// the name they chose, so the variable that names it decides, not its name.
func drExternalCustodyReason(dataDir, name string) (string, bool) {
	if env := operatorSigningKeyVariable(filepath.Join(dataDir, name)); env != "" {
		return fmt.Sprintf("the signing key file %s names, which the operator holds: keep it with the bundles", env), true
	}
	if externallyHeldSigningKeys()[name] {
		return "signing key supplied via environment variable; left out of the bundle", true
	}
	for _, k := range sealerKeyFiles {
		if k.Name == name && strings.TrimSpace(osGetenv(k.Env)) != "" {
			return fmt.Sprintf("sealer key supplied via %s; left out of the bundle", k.Env), true
		}
	}
	if name == executionEnvironmentFile && strings.TrimSpace(osGetenv(envExecutionEnvironmentID)) != "" {
		return fmt.Sprintf("execution-environment identity supplied via %s; left out of the bundle", envExecutionEnvironmentID), true
	}
	return "", false
}

// drOperationalPatterns are the patterns with a wildcard whose match alone is enough to leave an
// entry out: what the engine makes beside a name of its own, and another backup. The broad ones
// (*.key, *.log, *.token, *.crt, *.sealed, tls.*, olivares.db* and .*) are not here: they only
// protect names in the folder rules, and a file that matches one of them and is not carried has
// a rule for its exact name or is unknown.
var drOperationalPatterns = []string{"process-view.json*", "tool-home-check.json*", "engine-start.json*",
	"*.dr-control.lock", "*.key.lost", "*.key.unusable-*", "*.pre-restore-*", "*.partial", "*.drbundle", "*.ca.uncovered", "restored-postgres-*"}

// drWorkFilePatterns are the names under which the engine writes a file or a folder of the data
// directory before it renames it into place, and the control record of a restore. A backup taken
// at that instant, or after a write that was cut short, finds one of them: the name it was for is
// carried or left out by its own rule.
var drWorkFilePatterns = []string{
	".*.tmp-*", ".*.rollback", ".dr-staging-*", ".dr-recovery-*", ".drbundle-*", ".snapshot-open-*",
	".olivares-secret-*", ".olivares-key-*", ".olivares-setup-complete-*", ".olivares-upgrade-probe-*", ".olivares-restore-*",
	".acme-namespace-*", ".communication-key-*", ".console-port-*", ".restored-homes-*", ".postgres-*", ".admin-*",
	"." + executionEnvironmentFile + ".*", consoleStateFile + ".*", crlStagingPattern,
	"module-profile.json.tmp", "host-metrics.jsonl.tmp",
	"*.dr-control", ".dr-control", "*.dr-control.tmp-*",
}

// drAccountFiles are the files a shell, Git or a tool keeps in the home of the account it runs as,
// which is the data directory for the engine's account.
var drAccountFiles = []string{
	".bash_history", ".bash_login", ".bash_logout", ".bash_profile", ".bashrc", ".cshrc", ".inputrc", ".kshrc", ".mkshrc",
	".profile", ".tcshrc", ".zcompdump", ".zlogin", ".zprofile", ".zsh_history", ".zshenv", ".zshrc", ".xsession-errors",
	".claude.json", ".claude.json.backup", ".gitconfig", ".lesshst", ".node_repl_history", ".npmrc", ".psql_history",
	".python_history", ".rnd", ".screenrc", ".selected_editor", ".sqlite_history", ".sudo_as_admin_successful",
	".tmux.conf", ".viminfo", ".vimrc", ".wget-hsts",
}

// drLeftOutRule is why the backup leaves out name, an entry of the data directory dataDir it does
// not carry, or ok false when no rule covers it: the entry is unknown then (dr.NotIncludedUnknown),
// never passed over. folder says the entry is a folder, or a link to one.
func drLeftOutRule(dataDir, name string, folder bool) (reason string, ok bool) {
	lower := strings.ToLower(name)
	if folder {
		if reason, ok := drSkippedTreeReasons[lower]; ok {
			return reason, true
		}
		for _, l := range drDataTreesLeftOut {
			if l.name == lower {
				return l.reason, true
			}
		}
	}
	for _, rules := range []map[string]drEntryRule{drNonEngineRules, thisEdition.drEntryRules, drFileRules} {
		if r, ok := rules[lower]; ok && r.leftOut != "" {
			return r.leftOut, true
		}
		for _, pattern := range drOperationalPatterns {
			if m, _ := filepath.Match(pattern, lower); m && rules[pattern].leftOut != "" {
				return rules[pattern].leftOut, true
			}
		}
	}
	for _, p := range secure.TLSWorkFiles(filepath.Join(dataDir, "tls.crt"), filepath.Join(dataDir, "tls.key")) {
		if strings.ToLower(filepath.Base(p)) == lower {
			return "a stage of a TLS operation not finished, which a restore removes (secure.TLSWorkFiles)", true
		}
	}
	for _, pattern := range append(stagedSealerNames(), drWorkFilePatterns...) {
		if m, _ := filepath.Match(pattern, lower); m {
			return drWorkFileReason, true
		}
	}
	switch {
	case folder && strings.HasPrefix(name, "."):
		return "a hidden folder of the data directory, where a tool keeps its own login when the data directory is the engine account's home", true
	case !folder && slices.Contains(drAccountFiles, lower):
		return "a file a shell or a tool keeps in the home of the account it runs as, when the data directory is the engine account's home; the tools' sign-ins are carried (tool-logins)", true
	case !folder && drIsStoreFile(lower):
		return "a SQLite store this server does not open; the bundle carries the store it does", true
	}
	return "", false
}

// drWorkFileReason is the reason of drWorkFilePatterns.
const drWorkFileReason = "a file the engine was writing, or the control record of a restore; the name it was for has its own rule"

// stagedSealerNames are the staging names of the sealer keys (writeNewSealerKeyFile).
func stagedSealerNames() []string {
	out := make([]string, 0, len(sealerKeyFiles))
	for _, k := range sealerKeyFiles {
		out = append(out, stagedSealerKeyPattern(k.Name))
	}
	return out
}

// drIsStoreFile reports whether name is the engine's SQLite store or a file SQLite keeps beside it.
func drIsStoreFile(name string) bool {
	base, ok := strings.CutPrefix(name, coreStoreFile)
	return ok && slices.Contains([]string{"", "-wal", "-shm", "-journal"}, base)
}

// drBesideFolders are the entries under dir, a folder of the data directory that holds some of
// named (the folders the backup carries, or already names as left out), that are in none of them:
// each the highest such entry, as a path relative to dir. A folder that holds nothing is not
// listed. holds is false when dir holds none of named.
func drBesideFolders(dir string, named []string) (beside []string, holds bool, err error) {
	is, above := map[string]bool{}, map[string]bool{}
	for _, path := range named {
		rel, err := filepath.Rel(dir, path)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		is[path] = true
		for d := path; d != dir; {
			d = filepath.Dir(d)
			above[d] = true
		}
	}
	if is[dir] {
		return nil, true, nil
	}
	if !above[dir] {
		return nil, false, nil
	}
	var walk func(at string) error
	walk = func(at string) error {
		entries, err := os.ReadDir(at)
		if errors.Is(err, fs.ErrNotExist) {
			return nil // removed since its folder was listed: the server is running
		}
		if err != nil {
			return err
		}
		for _, e := range entries {
			path := filepath.Join(at, e.Name())
			switch {
			case is[path]:
			case e.IsDir() && above[path]:
				if err := walk(path); err != nil {
					return err
				}
			default:
				if e.IsDir() {
					if inside, err := os.ReadDir(path); err == nil && len(inside) == 0 {
						continue
					}
				}
				rel, err := filepath.Rel(dir, path)
				if err != nil {
					return err
				}
				beside = append(beside, rel)
			}
		}
		return nil
	}
	return beside, true, walk(dir)
}

// drPaths are the paths of left.
func drPaths(left []dr.NotIncluded) []string {
	if len(left) == 0 {
		return nil
	}
	out := make([]string, len(left))
	for i, n := range left {
		out[i] = n.Path
	}
	return out
}

// drUnknownContentVerdict is the verdict of a verify or a drill whose ledger checks passed on a
// bundle that names content of the data directory it does not carry (dr.Manifest.UnknownContent):
// not PASSED, exit 7, with each path. nil for a bundle that names none.
func drUnknownContentVerdict(m *dr.Manifest) error {
	unknown := m.UnknownContent()
	if len(unknown) == 0 {
		return nil
	}
	return exitcode.New(exitcode.Degraded, fmt.Errorf("DR drill did not pass: the ledger restores, but the backup that wrote this bundle found %s "+
		"of the data directory, which no version of the server declares and the bundle does not carry. %s. After that, take the backup again",
		drUnknownList(unknown), drUnknownRemedy(unknown)))
}

// drDeclaredStoreFiles are the files of the data tree name that the census declares as a
// module's store (store.OutsidePresence.SQLiteFile): those of the presences in the entry name,
// and in store.OutsideStoreDir those with no entry of their own. Slash paths from the tree.
func drDeclaredStoreFiles(name string) []string {
	var out []string
	for _, c := range censusContributions() {
		for _, p := range c.Presence {
			if p.SQLiteFile == "" {
				continue
			}
			if p.SQLiteEntry == name || (p.SQLiteEntry == "" && name == store.OutsideStoreDir) {
				out = append(out, filepath.ToSlash(p.SQLiteFile))
			}
		}
	}
	return out
}

// drStoreSnapshotSubstitute is the Substitute of a data tree that holds a store the census
// declares (drDeclaredStoreFiles): the store's file is carried as a snapshot taken the way the
// main store's is (dr.SnapshotSQLite: VACUUM INTO, safe while the server writes it, one file
// that holds what its journal files hold), the files SQLite keeps beside it are left out for
// that reason, and every other file of the tree goes to rest. A tree with no declared store
// is rest's alone.
func drStoreSnapshotSubstitute(ctx context.Context, src dr.TreeSource, rest func(string, *os.Root, string, *os.File, string) (dr.TreeSubstitute, error)) func(string, *os.Root, string, *os.File, string) (dr.TreeSubstitute, error) {
	declared := drDeclaredStoreFiles(src.Name)
	if len(declared) == 0 {
		return rest
	}
	// The tree is walked from its resolved path (dr.PackTree), and so are the paths handed here.
	root := src.Path
	if resolved, err := filepath.EvalSymlinks(src.Path); err == nil {
		root = resolved
	}
	stores := make([]string, len(declared))
	for i, rel := range declared {
		stores[i] = filepath.Join(root, filepath.FromSlash(rel))
	}
	return func(path string, dir *os.Root, base string, held *os.File, scratch string) (dr.TreeSubstitute, error) {
		for _, db := range stores {
			switch path {
			case db:
				snapshot := filepath.Join(scratch, "store-"+rand.Text()+".db")
				if err := dr.SnapshotSQLite(ctx, db, snapshot); err != nil {
					_ = os.Remove(snapshot)
					return dr.TreeSubstitute{}, fmt.Errorf("backup refused: the store %s could not be snapshotted: %w", db, err)
				}
				return dr.TreeSubstitute{File: snapshot}, nil
			case db + "-wal", db + "-shm", db + "-journal":
				return dr.TreeSubstitute{Omit: true}, nil
			}
		}
		return rest(path, dir, base, held, scratch)
	}
}

// drRuleProblems lists every name of the data directory this build keeps with no backup rule,
// or with a rule that does not say exactly one of how a backup carries it and why it leaves it
// out; every store the census declares in an entry that is not a server data entry, or whose
// rule leaves it out; and every rule of the edition for a name it does not keep. Empty, what a
// backup finds in the data directory is carried, left out by a rule, or named as unknown.
func drRuleProblems() []string {
	var out []string
	patterns := append(sessions.ServerDataEntries(), thisEdition.serverDataEntries...)
	for _, p := range patterns {
		r, ok := drEntryRuleOf(p)
		switch {
		case !ok:
			out = append(out, p+": no rule says whether a backup carries it or why it leaves it out")
		case (r.carried == "") == (r.leftOut == ""):
			out = append(out, p+": its rule must say either how a backup carries it or why it leaves it out")
		}
	}
	for _, name := range drCensusTrees() {
		if !sessions.IsServerDataEntry(name, thisEdition.serverDataEntries...) {
			out = append(out, name+": the census declares a store in it, and the edition does not keep it as its server data")
		}
		if r := thisEdition.drEntryRules[name]; r.leftOut != "" {
			out = append(out, name+": the census declares a store in it, and its rule leaves it out")
		}
	}
	for name := range thisEdition.drEntryRules {
		if !slices.Contains(thisEdition.serverDataEntries, name) {
			out = append(out, name+": a backup rule for a name the edition does not keep")
		}
	}
	slices.Sort(out)
	return out
}
