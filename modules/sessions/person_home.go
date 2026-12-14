// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/accounthome"
)

// person_home.go is where a person's own terminal keeps its HOME on this node: one
// directory per person and tenant, under the accounts root beside the accounts'
// homes (accounthome.Person), private (0700) and kept across terminals and restarts,
// so what a person's shell or a tool they type writes in HOME is still theirs the
// next time and nobody else's. It is never the engine user's HOME and never a
// terminal's own temporary directory, which goes when the shell ends.
//
// A terminal opened from a session does not get it: it has the session's
// network, and "Run in terminal" puts the agent's text in it, so what it writes in
// HOME must not be what a terminal of the folder, with a wider network, reads when
// its shell starts (a ~/.bashrc, a ~/.profile). Its HOME is the home of that person's
// terminals of that session (accounthome.Person.SessionHomeRelative): beside theirs,
// private and kept the same way, and it alone is granted to the shell.

// terminalLoginVars are the tools whose own login lives in the directory their own
// variable names, so that a person's terminal can be pointed at their own account of each
// (withOwnLogins). Gemini CLI's variable names the home that holds its .gemini, as its
// session's does (child_launch.go).
var terminalLoginVars = map[string]string{
	providerDriverClaude:      driverfacts.ClaudeConfigHomeEnv,
	providerDriverCodex:       driverfacts.CodexConfigHomeEnv,
	"grok":                    driverfacts.GrokConfigHomeEnv,
	providerDriverGemini:      driverfacts.GeminiConfigHomeEnv,
	providerDriverAntigravity: driverfacts.AntigravityConfigHomeEnv,
}

// terminalLoginLaunchers are the tools that keep their login under HOME (OpenCode's
// auth.json under its XDG data directory, Cursor CLI's under HOME), which in a terminal is
// the person's own home and cannot be one account's for the whole shell. Each runs from a
// launcher withOwnLogins writes beside that home (accounthome.Person.LaunchersRelative), which
// starts it as the person's session on that account starts it: the account's HOME and
// configuration home, and OpenCode's XDG directories (child_launch.go). The terminal's PATH
// names that directory first while a launcher is there; the shell may read and run it, not
// write it, and the engine writes nothing in the person's home.
var terminalLoginLaunchers = []string{providerDriverOpenCode, providerDriverCursor}

// withOwnLogins points the vendor tools a person types in their own terminal at their own
// accounts of them on this node (B1 2.4): for each of their active own accounts whose home
// this node made, the tool's own variable (CLAUDE_CONFIG_DIR, CODEX_HOME, GROK_HOME,
// GEMINI_CLI_HOME) names that account's configuration home, and the shell may write it, so a
// tool started or signed in there uses and keeps that person's login, as their sessions do.
// OpenCode and Cursor CLI, among the managed tools of the terminal (tools), run through a
// launcher beside the person's home (terminalLoginLaunchers), and the shell may write those
// accounts' homes. A terminal opened from a session is not given it (the agent's text runs
// there), and no terminal is ever given another person's. An account list that cannot be
// read, or a launcher that cannot be written, leaves that tool on the person's own HOME: the
// terminal still starts. Call it after withTerminalTools, which sets the PATH it extends.
func (m *Module) withOwnLogins(ctx context.Context, spec *LaunchSpec, tenant model.TenantID, who terminalWho, tools []string) {
	user, ok := strings.CutPrefix(who.Actor, "user:")
	if !ok || who.Kind != model.ActorUser || user == "" || m.Data == nil {
		return
	}
	env, err := m.localEnvironment()
	if err != nil {
		return
	}
	accounts, _, err := m.ListProviderAccounts(ctx, tenant, ProviderAccountFilter{EnvironmentRef: env, State: ProfileActive},
		model.Query{Filters: []model.Filter{eq(colPPOwnerRef, user)}, Limit: accountNamePageSize})
	if err != nil {
		m.warnf("sessions: a person's own accounts could not be read for their terminal", "error", redactErr(err))
		return
	}
	seen := map[string]bool{}
	launchers := map[string]string{}
	for _, a := range accounts {
		if seen[a.Driver] || a.OwnerRef != user || a.HomeMode != AccountHomeManaged || a.AuthSource != AuthSourceAccountHome || a.ConfigHome == "" {
			continue
		}
		if name, known := terminalLoginVars[a.Driver]; known {
			value := a.ConfigHome
			if a.Driver == providerDriverGemini {
				if filepath.Base(a.ConfigHome) != geminiConfigDirName {
					continue
				}
				value = filepath.Dir(a.ConfigHome)
			}
			if a.Driver == providerDriverAntigravity {
				if filepath.Base(a.ConfigHome) != geminiConfigDirName {
					continue
				}
				spec.Env = append(spec.Env, EnvVar{Name: "AGY_ACP_FORCE_FILE_STORAGE", Value: "1"})
			}
			seen[a.Driver] = true
			spec.Env = append(spec.Env, EnvVar{Name: name, Value: value})
			if spec.Confinement != nil {
				spec.Confinement.ReadWrite = append(spec.Confinement.ReadWrite, a.ConfigHome)
				spec.ConfinementJudgedHomes = append(spec.ConfinementJudgedHomes, judgedHomeDir(a.ConfigHome))
			}
			continue
		}
		if !slices.Contains(terminalLoginLaunchers, a.Driver) || a.UserHome == "" {
			continue
		}
		facts, ok := driverfacts.Lookup(a.Driver)
		program := ""
		for _, tool := range tools {
			if ok && filepath.Base(tool) == facts.Program {
				program = tool
				break
			}
		}
		if program == "" {
			continue
		}
		seen[a.Driver] = true
		launchers[facts.Program] = terminalLauncher(a, facts.ConfigHomeEnv, program)
		if spec.Confinement != nil {
			spec.Confinement.ReadWrite = append(spec.Confinement.ReadWrite, a.UserHome, a.ConfigHome)
			spec.ConfinementJudgedHomes = append(spec.ConfinementJudgedHomes, judgedHomeDir(a.UserHome), judgedHomeDir(a.ConfigHome))
		}
	}
	if dir, ok := m.writeTerminalLaunchers(tenant, user, launchers); ok {
		path := os.Getenv("PATH")
		for _, e := range spec.Env {
			if e.Name == "PATH" {
				path = e.Value
			}
		}
		setLaunchEnv(spec, "PATH", dir+string(os.PathListSeparator)+path)
		spec.AllowRead(dir)
	}
}

// terminalLauncher is the launcher that starts program on the person's own account a, with
// the homes its session gets: HOME, the tool's own configuration variable (configEnv, from its
// facts) and, for OpenCode, its XDG directories.
func terminalLauncher(a ProviderAccount, configEnv, program string) string {
	vars := []EnvVar{{Name: envUserHome, Value: a.UserHome}}
	if configEnv != "" {
		vars = append(vars, EnvVar{Name: configEnv, Value: a.ConfigHome})
	}
	if a.Driver == providerDriverOpenCode {
		vars = append(vars, openCodeXDGMapping(a.UserHome)...)
	}
	var b strings.Builder
	b.WriteString("#!/bin/sh\n# Written by Olivares when your terminal starts: this tool with your own account on this server.\n")
	for _, v := range vars {
		b.WriteString("export " + v.Name + "=" + shellQuote(v.Value) + "\n")
	}
	b.WriteString("exec " + shellQuote(program) + " \"$@\"\n")
	return b.String()
}

// shellQuote is s as one single-quoted word of a POSIX shell.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// writeTerminalLaunchers writes launchers (program name -> script) in user's launcher
// directory in tenant, beside their own home (accounthome.Person.LaunchersRelative), and
// removes the launcher of every other tool, so that an account retired since the last
// terminal is not used. It works through one handle on the accounts root without following a
// link out of it, and never opens the person's home. It returns the directory and whether a
// launcher is there to put on the PATH.
func (m *Module) writeTerminalLaunchers(tenant model.TenantID, user string, launchers map[string]string) (string, bool) {
	rel, err := accounthome.Person{Tenant: tenant.String(), User: user}.LaunchersRelative()
	if err != nil || m.accountsRoot == "" {
		return "", false
	}
	canonical, err := plannedAccountRoot(m.accountsRoot)
	if err != nil {
		m.warnf("sessions: the terminal's own-login launchers: the accounts root cannot be resolved", "error", err.Error())
		return "", false
	}
	root, err := openAccountRoot(m.accountsRoot, canonical)
	if err != nil {
		m.warnf("sessions: the terminal's own-login launchers: the accounts root cannot be opened", "error", err.Error())
		return "", false
	}
	defer root.Close()
	for _, driver := range terminalLoginLaunchers {
		facts, ok := driverfacts.Lookup(driver)
		if !ok {
			continue
		}
		if _, write := launchers[facts.Program]; !write {
			if err := root.Remove(filepath.Join(rel, facts.Program)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				m.warnf("sessions: a stale own-login launcher could not be removed", "tool", facts.Program, "error", err.Error())
			}
		}
	}
	if len(launchers) == 0 {
		return "", false
	}
	err = ensureAccountDir(root, rel, accounthome.HomeMode)
	if err == nil {
		err = root.Chmod(rel, accounthome.HomeMode)
	}
	if err != nil {
		m.warnf("sessions: the terminal's own-login launchers could not be written", "error", err.Error())
		return "", false
	}
	written := false
	for program, script := range launchers {
		name := filepath.Join(rel, program)
		if err := root.WriteFile(name, []byte(script), 0o700); err != nil {
			m.warnf("sessions: an own-login launcher could not be written", "tool", program, "error", err.Error())
			continue
		}
		if err := root.Chmod(name, 0o700); err != nil {
			m.warnf("sessions: an own-login launcher could not be made runnable", "tool", program, "error", err.Error())
			continue
		}
		written = true
	}
	if err := verifyAccountRoot(root, m.accountsRoot, canonical); err != nil {
		m.warnf("sessions: the terminal's own-login launchers: the accounts root moved while they were written", "error", err.Error())
		return "", false
	}
	return filepath.Join(canonical, filepath.FromSlash(rel)), written
}

// errPersonHomeUnavailable is the refusal when the home cannot be made: the terminal
// does not start rather than run with a HOME that is not the person's own.
var errPersonHomeUnavailable = &runErr{http.StatusServiceUnavailable, "your own home on this server could not be prepared, so the terminal was not started; an administrator finds the cause in the server log"}

// personHome returns who's own home in tenant, creating what is missing.
func (m *Module) personHome(tenant model.TenantID, who terminalWho) (string, error) {
	return m.terminalHome(tenant, who, "")
}

// terminalHome returns the HOME of who's terminal in tenant opened from the session
// runRef: who's own home for none (""), else the home of who's terminals of that
// session, never who's own. Every directory is made through one handle on the
// accounts root without following a link, and an existing one must be a directory,
// not a link (ensureAccountDir). A home that cannot be made is refused; nothing
// falls back to another.
func (m *Module) terminalHome(tenant model.TenantID, who terminalWho, runRef string) (string, error) {
	user, ok := strings.CutPrefix(who.Actor, "user:")
	if !ok || who.Kind != model.ActorUser {
		return "", forbiddenErr("a terminal is a signed-in person's own; it was not started")
	}
	if m.accountsRoot == "" {
		return "", &runErr{http.StatusServiceUnavailable, "this server has no accounts root, where each person's own home is kept, so the terminal was not started"}
	}
	person := accounthome.Person{Tenant: tenant.String(), User: user}
	rel, err := person.HomeRelative()
	if err != nil {
		return "", forbiddenErr("a terminal is a signed-in person's own; it was not started")
	}
	if runRef != "" {
		if rel, err = person.SessionHomeRelative(runRef); err != nil {
			m.warnf("sessions: a session's terminal home cannot be named", "error", err.Error())
			return "", errPersonHomeUnavailable
		}
	}
	home, err := m.makePrivateAccountDir(rel)
	if err != nil {
		m.warnf("sessions: a person's terminal home could not be made", "error", err.Error())
		return "", errPersonHomeUnavailable
	}
	return home, nil
}
