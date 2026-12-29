// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/core/store"
)

// serverDataEntries are the names in the engine data directory the engine keeps its own data
// under, as filepath.Match patterns compared without regard to case (a case-insensitive
// filesystem opens one entry under every case). The list names known entries in refusals and
// protects their link targets. An unlisted entry inside the data directory is protected too.
//
// TestEveryNameTheEngineKeepsInTheDataDirectoryIsAServerDataEntry reads the Go source for
// every name joined to a data directory, and the packages, the appliance, the deployments and
// the images for every name under /var/lib/olivares, and fails until each is matched here.
var serverDataEntries = []string{
	// The store: the SQLite database and its journal files, and a local PostgreSQL's data.
	"olivares.db*", "vault.db", "operator.db", "postgres",
	// Keys, secrets and certificates: the signing keys, the secret store's key, the TOTP,
	// SSO, eventing, memory portability and erasure keys, the license key, the DR recovery
	// key, the sealed audit keys, the TLS key and certificate and the local authority's
	// certificate beside it (tls.crt.ca, appliance/INSTALL.md), the SFTP host key, the setup
	// and operator tokens, the mark a start leaves for a lost sealer key and the key file it or
	// `keys reset-store` set aside, the files a restore set aside and a download not finished yet.
	"*.key", "*.key.lost", "*.key.unusable-*", "*.sealed", "*.crt", "*.crt.ca", "*.token", "sftp-host-key", "*.pre-restore-*", "*.partial",
	// The TLS files the server keeps beside its certificate when the deployment names none
	// (secure.TLSCustodyFiles and secure.TLSWorkFiles: tls.crt.local, tls.key.ca, the stages of
	// a rotation), the ACME settings beside them (server_acme.go, secure.ACMECredentialNamespace)
	// and the installation's id for staged updates (resolveInstallID).
	"tls.*", "acme.json", "acme-credential-namespace", "install-id",
	"license-trust.json", "license-crl.json", "license-crl.lock",
	"channel-credential.tok", "activation-refresh.json", "activation.lock", "activation.request.lock", "instance-fingerprint",
	// The AI tools' logins and homes: the provider accounts, the profile homes, the tools'
	// own logins, the engine user's home with its rootless container client, the sessions'
	// skill homes and skills, and every hidden name, which is where a tool keeps its login
	// when the engine user's home is the data directory itself.
	"accounts", "profile-homes", "tool-logins", "runtime-homes", "named-homes", "home", "claude-home", "podman-client",
	"session-skill-homes", "skills", ".*",
	// The sessions and other people's folders: their run files and credentials and the
	// engine's sockets, the sessions' own folders, worktrees, checkpoints and attachments,
	// every person's terminal output, every person's "My files", and the temporary
	// directories of the tools and the engine.
	"run", "session-workspaces", "session-worktrees", "session-checkpoints", "session-attachments",
	"terminal-history", "files", "tool-tmp", "tmp",
	// The installed tools, the applied release, the offline air-gap staging directory, model files,
	// Git publication, the connected service's state, the public certificate, the quickstart's corpus and the backups.
	"tools", "ota", "airgap", "model-servers", "ollama", "gitpublish", "connect", "public", "quickstart", "backups",
	// The declared modules' own stores outside the registry (a SQLite core's store.OutsideStoreDir).
	store.OutsideStoreDir,
	// The engine's settings and state (with the saved console port the Server image's root step
	// reads, listenport.go savedPortFile), the markers a restore leaves for the next start, its logs
	// and its macOS service wrapper.
	"console.json", "console-port", "module-profile.json", "install-manifest.json", "enterprise-activation.json",
	"enterprise-activation.d", "enterprise-activation.lock", "enterprise-activation.audit.jsonl", "enterprise-activation.audit.draining.jsonl",
	"settings-restart.marker", "execution-environment-id", "data-directory-id",
	"upgrade-audit.log", "upgrade-snapshot.consumed", "erasure-tombstones.jsonl", "erasure-replay.pending", "restored-sessions.pending",
	"restored-homes.pending", "console-restore.pending", "dr-restore.in-progress", "host-metrics.jsonl", "*.log", "launchd-run.sh",
	// What the engine last found about the sessions' memory and task ceilings on this node
	// (session_ceiling_state.go, read by olivares doctor).
	"session-ceilings.json",
	// The last process-view check (olivares doctor and the boot, process_view_check.go) and its
	// temporary file.
	"process-view.json*",
	// Whether the start check can ask SELinux whether a tool reaches its home (olivares doctor
	// and the boot, tool_home_selinux.go) and its temporary file.
	"tool-home-check.json*",
	// The record of the binary the engine's last start ran (engine_update_window.go) and its
	// temporary file.
	"engine-start.json*",
	// The one-time marker written once forwarded variables from earlier sessions have been masked
	// (tool_files_forwarded.go).
	"forwarded-values-masked",
	// The list of tool files whose mask could not be proven (tool_files_unproven.go): a backup
	// refuses while one is listed.
	"mask-unproven",
	// Names the lab's census of installed servers found that no entry above named exactly: the
	// local communication keyrings (channelports.go), the journal of the tools' installations
	// beside the tools (agenttoolsapi: root + ".jobs"), the lock of the tools' temporary folder
	// (confine.UseChildTempRoot: root + ".lock"), the lock DR commands take (opgate), the marker
	// that keeps the data directory out of Git (secure), the session cockpit's folder a paid
	// install leaves when the Community package replaces it, the keys a backup leaves out on
	// purpose and the names the server's authority does not permit (secure.TLSWorkFiles).
	"communication-content-keyring.json", "communication-cursor-keyring.json", "tools.jobs", "tool-tmp.lock",
	"*.dr-control.lock", ".gitignore", "session-cockpit", "dr-recovery.key", "erasure-tombstone.key",
	"secret-store-next.key", "totp-seed-next.key", "erasure-tombstone-next.key", "erasure-tombstones-next.jsonl", "*.ca.uncovered",
	// The exports an observation source reads (connectors/flux/README.md, the Argo CD source of the
	// Business deployment): the operator writes them there for the engine, never a person's folder.
	"exports",
}

// isServerDataEntry reports whether name, one name in the data directory, is one of
// serverDataEntries. A pattern that cannot be read matches: it refuses.
func isServerDataEntry(name string) bool {
	return matchesEntry(serverDataEntries, name)
}

// ServerDataEntries returns a copy of serverDataEntries: the names Community keeps in the data
// directory, as filepath.Match patterns in lower case. A backup gives each one a rule.
func ServerDataEntries() []string {
	return slices.Clone(serverDataEntries)
}

// IsServerDataEntry reports whether name, one name in the data directory, is one of
// serverDataEntries or matches one of edition, the names the edition keeps there
// (WithServerDataEntries), compared without regard to case.
func IsServerDataEntry(name string, edition ...string) bool {
	lower := make([]string, 0, len(edition))
	for _, e := range edition {
		if e = strings.ToLower(strings.TrimSpace(e)); e != "" {
			lower = append(lower, e)
		}
	}
	return isServerDataEntry(name) || matchesEntry(lower, name)
}

// isServerDataEntry reports whether name, one name in the data directory, is an entry the
// engine keeps its own data under: one of serverDataEntries or a name the edition added
// (WithServerDataEntries).
func (m *Module) isServerDataEntry(name string) bool {
	return isServerDataEntry(name) || m.rt != nil && matchesEntry(m.rt.editionEntries, name)
}

// matchesEntry reports whether name, compared without regard to case, matches one of entries.
func matchesEntry(entries []string, name string) bool {
	name = strings.ToLower(name)
	return slices.ContainsFunc(entries, func(entry string) bool {
		matched, err := filepath.Match(entry, name)
		return matched || err != nil
	})
}

// WithServerDataEntries adds the names the edition keeps in the data directory to the entries
// a folder may not be or lie inside (serverDataEntries): filepath.Match patterns, compared
// without regard to case. The composition root passes the names the Business overlay
// registers (editionPorts.serverDataEntries in cmd/olivares); Community adds none.
func WithServerDataEntries(names ...string) Option {
	return func(m *Module) {
		m.rt.editionEntries = nil
		for _, name := range names {
			if name = strings.ToLower(strings.TrimSpace(name)); name != "" {
				m.rt.editionEntries = append(m.rt.editionEntries, name)
			}
		}
	}
}
