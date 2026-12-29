// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package confine

import "strings"

// The SELinux domains of the engine's network git on the Olivares Server. The policy lets only the engine
// enter them, by naming one for its next exec; every other git the engine runs enters the command domain.
const (
	// GitPublishDomain is gitpublish's git: its repositories, a session repository read only, https and ssh.
	GitPublishDomain = "olivares_gitpub_t"
	// GitImportDomain is the skills Git import's git: its staging and the engine's loopback relay, nothing else.
	GitImportDomain = "olivares_git_import_t"
	// TerminalDomain is a person's terminal shell: its folder, its TMPDIR and the person's own home. The policy lets
	// only the confine helper enter it, by naming it for its exec of the shell (Policy.ExecDomain); a shell the engine
	// runs without naming it stays refused.
	TerminalDomain = "olivares_terminal_t"
	// DRTreeDomain packs a backup's accounts tree and restores it: the one domain that reads and makes the persons'
	// homes in it, which the engine's own domain may not. It writes the sealed tree only through the descriptor the
	// engine hands it and has no network. The engine enters it by naming it for its exec of its own program, as
	// `olivares dr tree-pack` or `dr tree-unpack` (cmd/olivares).
	DRTreeDomain = "olivares_dr_t"
	// CheckpointGitDomain is a session's checkpoint git: it writes the engine's own repositories of the session's turns
	// (/var/lib/olivares/session-checkpoints) and nothing of a session. Every other generic program the engine runs, an
	// MCP stdio server among them, enters the engine's command domain, which may not reach those repositories, so none
	// can rewrite a session's rewind history. The engine enters it by naming it for its exec of git.
	CheckpointGitDomain = "olivares_checkpoint_git_t"
	// PgBackupDomain is the engine's PostgreSQL client programs: pg_dump for a backup, pg_restore to check a dump, read
	// its folders, restore it and drill a restore. It is the one domain of the engine's programs that reaches the
	// engine's database and the dump's descriptor in backups/, and it reaches no session. Every other generic program the
	// engine runs, an MCP stdio server among them, enters the engine's command domain, which reaches neither. The engine
	// enters it by naming it for its exec of the program (cmd/olivares runPgClient).
	PgBackupDomain = "olivares_pgbackup_t"
	// ModelServerDomain is the llama.cpp or vLLM an administrator installed, which the engine runs: it alone of the
	// engine's programs listens, and it alone reaches its folder below model-servers/ in the data directory and the
	// sockets its processes make there. The policy lets only the confine helper enter it, by naming it for its exec of the
	// program (Policy.ExecDomain). Every other generic program the engine runs, an MCP stdio server among them, enters the
	// engine's command domain, which does neither.
	ModelServerDomain = "olivares_model_server_t"
	// EngineDomain is the engine's own domain, which it names for its exec of systemd-run: the one generic program it
	// runs in place instead of in its command domain. systemd-run asks the engine user's user manager for a session's
	// scope, the one that carries its memory and task ceilings, and then runs the session guard, the engine's own program
	// (modules/sessions sessionScope), so the whole chain keeps the engine's domain and every descriptor the engine hands
	// the session: a domain change would have the kernel check each of them again, and refuse the session's folder. Every
	// other generic program the engine runs, an MCP stdio server among them, enters the engine's command domain, which may
	// not reach the user manager.
	EngineDomain = engineDomain
)

// SELinuxPolicyPackages are the files the policy package olivares-selinux installs the module olivares from: the CIL
// from 1.0.1 on, the compiled module before. Either one means the host is meant to run the engine in EngineDomain.
var SELinuxPolicyPackages = []string{
	"/usr/share/selinux/packages/targeted/olivares.cil.bz2",
	"/usr/share/selinux/packages/targeted/olivares.pp.bz2",
}

// helperDomains are the domains the confine helper may name for its exec of the program.
var helperDomains = []string{TerminalDomain, ModelServerDomain}

// engineDomain is the engine's domain under the Olivares Server policy. Only there does a named domain exist.
const engineDomain = "olivares_t"

// execContext is the context the next exec should enter: current with its type replaced by domain, when current is
// the engine's context under the Olivares policy. Anywhere else (no SELinux, another policy, another domain) it
// reports false and the command starts unchanged.
func execContext(current, domain string) (string, bool) {
	fields := strings.SplitN(strings.TrimRight(current, "\x00\n"), ":", 4)
	if len(fields) != 4 || fields[2] != engineDomain {
		return "", false
	}
	fields[2] = domain
	return strings.Join(fields, ":"), true
}
