// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/internal/toolinstall"
	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/modules/sessions"
)

// What each tool says about its own login, read through the tool's own read-only
// commands (docs: claude `auth status --json` and the stream-json `get_usage`
// control request, codex `app-server` account/read, account/rateLimits/read and
// model/list, grok `models`, opencode `auth list` and `models`). `get_usage` is
// marked experimental by Claude Code, so only the documented keys are read and a
// miss becomes a note, never a failure of the whole snapshot.

// The stable names of the two windows a plan login is judged by.
const (
	windowFiveHour = "five_hour"
	windowSevenDay = "seven_day"
)

const (
	providerProbeTimeout = time.Minute
	listTimeout          = 15 * time.Second
	claudeUsageTimeout   = 25 * time.Second
	codexServerTimeout   = 10 * time.Second
	maxToolLine          = 16 << 20 // Claude's initialize answer lists every command
	maxProviderModels    = 200
	maxNoteLength        = 300
)

// versionTimeout bounds a tool's --version. On a 2-vCPU server, the documented minimum, OpenCode
// 1.19.6 (a 215 MB binary) answered in 2.0-2.7 s idle and past 4 s while the other tools were
// probed, and its status process took up to 9.9 s there: 15 s, the bound of every other read of
// a tool, holds that host. A version past it is a note, never the tool's failure (prober.version).
// A variable so a test can shorten it.
var versionTimeout = 15 * time.Second

// probeError names the command that failed and what it said.
type probeError struct {
	command string
	err     error
}

func (e *probeError) Error() string { return e.command + ": " + e.err.Error() }
func (e *probeError) Unwrap() error { return e.err }

// prober runs the read-only commands of one instance and fills its snapshot.
type prober struct {
	m       *Module
	ctx     context.Context
	program string
	env     []string
	own     bool
	cfgDir  string
	snap    *ProviderSnapshot
	sources []string
}

func (m *Module) probeProvider(ctx context.Context, in providerInstance) (ProviderSnapshot, error) {
	snap := ProviderSnapshot{Instance: in.id, Driver: in.driver, Default: in.own, ConfigDir: in.configDir,
		Limits: []ProviderLimit{}, Models: []ProviderModel{}, CheckedAt: time.Now().UTC()}
	if in.err != nil {
		return snap, in.err
	}
	program := m.program(in.driver)
	if program == "" {
		snap.State, snap.NextCommand = stateNotInstalled, "olivares tool install "+in.driver
		return snap, nil
	}
	snap.Installed = true
	p := &prober{m: m, ctx: ctx, program: program, env: in.env, own: in.own, cfgDir: in.configDir, snap: &snap}
	err := p.run(in.driver)
	p.annotateLimitPace()
	snap.Source = strings.Join(p.sources, "; ")
	return snap, err
}

func (p *prober) run(driver string) error {
	if driver == "antigravity" {
		return p.antigravity()
	}
	if driver == "kimi-code" || driver == "muse-code" {
		return p.loginFile(driver)
	}
	if driver == "github-copilot" {
		return p.copilot()
	}
	version, err := p.version()
	if err != nil {
		return err
	}
	p.snap.Version = version
	if driver == "gemini-cli" {
		st, err := geminiSignInStatus(SignInStatus{}, p.cfgDir)
		if err != nil {
			return err
		}
		if !st.SignedIn {
			p.snap.State, p.snap.NextCommand = stateNotSignedIn, p.loginCommand(driver)
			return nil
		}
		p.snap.State, p.snap.AuthMethod = stateUnknown, st.Method
		p.note("Gemini CLI's native Google login is present; token validity, plan, usage and models are not reported by a status command.")
		return nil
	}
	if driver == "grok" {
		// Grok Build has no status command. A login made through Olivares is the
		// session file `grok login` wrote, whose presence is the module's own rule
		// (readStatus) and which is never opened; the user's own login is not judged.
		if _, err := os.Lstat(filepath.Join(p.cfgDir, "auth.json")); !p.own && err != nil {
			p.snap.State, p.snap.NextCommand = stateNotSignedIn, p.loginCommand(driver)
			return nil
		}
		p.snap.State = stateUnknown
		if !p.applyQuotaTelemetry("grok") {
			p.note("Grok Build reports no sign-in state, plan or usage.")
		}
		p.models("Available models:")
		return nil
	}
	st, err := p.status(driver)
	if err != nil {
		return err
	}
	if st.Checking {
		p.snap.State, p.snap.checking = stateUnknown, true
		p.note(fmt.Sprintf("%s did not answer its sign-in status within %s on this server; it is asked again on the next check.", toolName(driver), statusTimeout))
		return nil
	}
	if !st.SignedIn {
		p.snap.State, p.snap.NextCommand = stateNotSignedIn, p.loginCommand(driver)
		return nil
	}
	p.snap.State, p.snap.AuthMethod, p.snap.Plan = stateReady, st.Method, st.Plan
	if st.Account != "" {
		p.snap.Email = maskEmail(st.Account)
	}
	switch driver {
	case "claude":
		p.claude()
	case "codex":
		p.codex()
	case "opencode":
		p.models("")
	case "cursor":
		p.cursor(st)
	}
	return nil
}

// loginFile reads a tool that has no status command and keeps its login in a file of its own
// (Kimi Code, Muse Code, loginFileStatus). Nothing runs: its version is the installed one and
// its state the file's presence, which says nothing of its account, plan or usage.
func (p *prober) loginFile(driver string) error {
	p.snap.Version = p.installedVersion(driver)
	st, _ := loginFileStatus(SignInStatus{Driver: driver}, p.cfgDir, p.env)
	if !st.SignedIn {
		p.snap.State, p.snap.NextCommand = stateNotSignedIn, p.loginCommand(driver)
		return nil
	}
	p.snap.State, p.snap.AuthMethod = stateUnknown, st.Method
	p.note(toolName(driver) + "'s login is present; its account, token validity, plan, usage and models are not reported by a status command.")
	return nil
}

// copilot reads GitHub Copilot CLI, which has no status command, without running it: its
// version is the installed one and its state its login file (copilotSignInStatus). Its
// program unpacks its bundled package under XDG_CACHE_HOME on its first start, which a read
// may not write: `copilot --version` failed there with EACCES on a confined server.
func (p *prober) copilot() error {
	p.snap.Version = p.installedVersion("github-copilot")
	st := copilotSignInStatus(SignInStatus{}, p.cfgDir)
	if !st.SignedIn {
		p.snap.State, p.snap.NextCommand = stateNotSignedIn, p.loginCommand("github-copilot")
		return nil
	}
	p.snap.State, p.snap.AuthMethod = stateUnknown, st.Method
	p.note("GitHub Copilot CLI's native GitHub login is present; token validity, plan, usage and models are not reported by a status command.")
	return nil
}

// installedVersion is the version of the driver's installed release, read from the tools
// inventory, else the ACP Registry snapshot's: what is known without running the tool.
func (p *prober) installedVersion(driver string) string {
	if inv, err := p.m.engine.List(p.ctx, p.m.root); err == nil {
		for _, row := range inv.Installed {
			if row.Driver == driver && row.State == toolinstall.StateInstalled && row.Version != "" {
				return row.Version
			}
		}
	}
	if facts, ok := driverfacts.Lookup(driver); ok && facts.Registry != "" {
		if reg, ok := driverfacts.Registry(facts.Registry); ok {
			return reg.Version
		}
	}
	return ""
}

// loginCommand is the tool's own sign-in command for this instance.
func (p *prober) loginCommand(driver string) string {
	if !p.own {
		return "olivares tool login " + driver
	}
	facts, _ := driverfacts.Lookup(driver)
	facts = facts.ForRelease(p.snap.Version)
	parts := []string{facts.Program}
	for _, arg := range facts.LoginArgs {
		if strings.ContainsRune(arg, ' ') {
			arg = strconv.Quote(arg)
		}
		parts = append(parts, arg)
	}
	return strings.Join(parts, " ")
}

// status asks the tool whether it is signed in: the module's one reader, the same
// answer a sign-in status read gives. An answer it cannot recognize is an error,
// never "not signed in".
func (p *prober) status(driver string) (SignInStatus, error) {
	facts, _ := driverfacts.Lookup(driver)
	command := cmdLine(p.program, facts.ForRelease(p.snap.Version).StatusArgs...)
	p.sources = append(p.sources, command)
	st, err := p.m.readNativeStatus(p.ctx, SignInStatus{Driver: driver, Installed: true}, p.program, p.cfgDir, p.env)
	if err != nil {
		var probe *probeError
		if errors.As(err, &probe) {
			return st, err
		}
		return st, &probeError{command, err}
	}
	return st, nil
}

// readEnv is the environment of a read-only command of the tool. Reading the state
// of a tool never changes it: no session, none of the user's hooks, plugins or MCP
// servers, no login. Claude Code and Codex get their switches in the argument line of
// the one session they open. OpenCode runs the JavaScript plugins of the user's
// configuration before it answers, even for `models` (measured on 1.19.4), and
// OPENCODE_PURE=1 is its switch for none (a version without it ignores the variable).
// A model or provider that only such a plugin supplies is therefore not listed by a
// read: that is the user's code, and a read does not run it.
func readEnv(driver string, env []string) []string {
	if driver != "opencode" {
		return env
	}
	return append(slices.Clone(env), "OPENCODE_PURE=1")
}

// output runs one read-only command of the tool and returns its stdout.
func (p *prober) output(timeout time.Duration, args ...string) (string, error) {
	command := cmdLine(p.program, args...)
	p.sources = append(p.sources, command)
	ctx, cancel := context.WithTimeout(p.ctx, timeout)
	defer cancel()
	cmd, release, err := p.m.command(ctx, p.snap.Driver, p.program, p.cfgDir, readEnv(p.snap.Driver, p.env), args...)
	if err != nil {
		return "", &probeError{command, err}
	}
	defer release()
	cmd.Dir, cmd.WaitDelay = envValue(p.env, "HOME"), 200*time.Millisecond
	// A version or model listing past the bound is cut and used as far as it goes: the
	// first models of a long list are still models.
	bounded := &boundedStatusOutput{remaining: maxSignInOutput, truncate: true}
	cmd.Stdout = bounded
	stderr := &boundedStatusOutput{remaining: maxSignInOutput, truncate: true}
	cmd.Stderr = stderr
	err = cmd.Run()
	retainExitStderr(err, stderr)
	if ctx.Err() != nil {
		return "", &probeError{command, ctx.Err()}
	}
	if err != nil {
		return "", &probeError{command, commandFailure(ctx, err)}
	}
	listing := bounded.buf.Bytes()
	if bounded.exceeded { // the cut can fall inside a line: keep the whole lines
		if i := bytes.LastIndexByte(listing, '\n'); i >= 0 {
			listing = listing[:i+1]
		}
	}
	return ansiEscape.ReplaceAllString(string(listing), ""), nil
}

// models lists what the tool's `models` command prints: one model per line,
// after the heading when the tool prints one.
func (p *prober) models(heading string) {
	args := []string{"models"}
	if p.snap.Driver == "opencode" && driverfacts.AtLeast(p.snap.Version, driverfacts.OpenCode2) {
		// Without it OpenCode 2 starts its shared background service and leaves it running.
		args = append(args, "--standalone")
	}
	out, err := p.output(listTimeout, args...)
	if err != nil {
		p.note(err.Error())
		return
	}
	lines := strings.Split(out, "\n")
	if heading != "" {
		at := slices.IndexFunc(lines, func(l string) bool { return strings.TrimSpace(l) == heading })
		if at < 0 {
			p.note("`models` printed no list under " + strconv.Quote(heading))
			return
		}
		lines = lines[at+1:]
	}
	for _, line := range lines {
		// A bullet ("*" marks the default, "-" the others) is not part of the name.
		if fields := strings.Fields(strings.TrimLeft(strings.TrimSpace(line), "*- ")); len(fields) > 0 && len(p.snap.Models) < maxProviderModels {
			p.snap.Models = append(p.snap.Models, ProviderModel{ID: fields[0]})
		}
	}
}

// version is the tool's --version. A version that answers past versionTimeout says nothing about
// whether the tool works, so it is a note and the probe goes on to the tool's own status; a version
// that fails (it exits with an error, it cannot start) is the tool's failure, as before.
func (p *prober) version() (string, error) {
	out, err := p.output(versionTimeout, "--version")
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) && p.ctx.Err() == nil {
			p.note(fmt.Sprintf("%s --version did not answer within %s on this server; its version is not shown.", toolName(p.snap.Driver), versionTimeout))
			return "", nil
		}
		return "", err
	}
	version := oneLine(firstLine(out), 80)
	p.m.rememberRelease(p.snap.Driver, p.program, version)
	return version, nil
}

// toolName is a driver's product name for a note, or the driver key when it has none.
func toolName(driver string) string {
	if facts, ok := driverfacts.Lookup(driver); ok && facts.Name != "" {
		return facts.Name
	}
	return driver
}

func (p *prober) note(msg string) { p.snap.Notes = append(p.snap.Notes, oneLine(msg, maxNoteLength)) }

// --- Claude Code ---------------------------------------------------------------

func claudeReplyID(line []byte) string {
	var r struct {
		Response struct {
			ID string `json:"request_id"`
		} `json:"response"`
	}
	_ = json.Unmarshal(line, &r)
	return r.Response.ID
}

// claudeResult decodes the body of a successful control response.
func claudeResult(raw []byte, into any) error {
	var r struct {
		Response struct {
			Subtype  string          `json:"subtype"`
			Error    string          `json:"error"`
			Response json.RawMessage `json:"response"`
		} `json:"response"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return err
	}
	if r.Response.Subtype != "success" {
		return errors.New("the tool refused the request: " + oneLine(r.Response.Error, 120))
	}
	return json.Unmarshal(r.Response.Response, into)
}

// claude reads the plan windows and the models over one stream-json session: no
// prompt is sent and no model is called; hooks and MCP are off.
func (p *prober) claude() {
	args := []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--no-session-persistence",
		"--settings", `{"disableAllHooks":true}`, "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`}
	command := cmdLine(p.program, "-p", "--input-format", "stream-json") + " (get_usage, initialize)"
	request := func(id, subtype string, extra map[string]any) any {
		body := map[string]any{"subtype": subtype}
		for k, v := range extra {
			body[k] = v
		}
		return map[string]any{"type": "control_request", "request_id": id, "request": body}
	}
	replies, err := p.converse(claudeUsageTimeout, args, command, claudeReplyID, exchange{
		send: []any{request("usage", "get_usage", map[string]any{"skip_behaviors": true}), request("models", "initialize", nil)},
		wait: []string{"usage", "models"},
	})
	if raw, ok := replies["usage"]; ok {
		p.claudeUsage(command, raw)
	} else {
		p.note("plan limits: " + err.Error())
	}
	raw, ok := replies["models"]
	if !ok {
		p.note("models: " + err.Error())
		return
	}
	var init struct {
		Models []struct {
			Value       string `json:"value"`
			DisplayName string `json:"displayName"`
		} `json:"models"`
	}
	if err := claudeResult(raw, &init); err != nil {
		p.note("models: " + (&probeError{command, err}).Error())
	}
	for _, mo := range init.Models {
		if mo.Value != "" && len(p.snap.Models) < maxProviderModels {
			p.snap.Models = append(p.snap.Models, ProviderModel{ID: mo.Value, Name: mo.DisplayName})
		}
	}
}

func (p *prober) claudeUsage(command string, raw []byte) {
	var u struct {
		Plan       string `json:"subscription_type"`
		Available  bool   `json:"rate_limits_available"`
		RateLimits struct {
			ExtraUsage *struct {
				Utilization *float64 `json:"utilization"`
			} `json:"extra_usage"`
			Limits []struct {
				Kind     string   `json:"kind"`
				Group    string   `json:"group"`
				Percent  *float64 `json:"percent"`
				Severity string   `json:"severity"`
				ResetsAt string   `json:"resets_at"`
				Scope    *struct {
					Model struct {
						DisplayName string `json:"display_name"`
					} `json:"model"`
				} `json:"scope"`
			} `json:"limits"`
		} `json:"rate_limits"`
	}
	if err := claudeResult(raw, &u); err != nil {
		p.note("plan limits: " + (&probeError{command, err}).Error())
		return
	}
	if p.snap.Plan == "" {
		p.snap.Plan = u.Plan
	}
	if !u.Available {
		p.note("Claude Code reports no plan limits for this login (an API key, Bedrock or Vertex).")
		return
	}
	hasSpend := false
	for _, l := range u.RateLimits.Limits {
		if l.Percent == nil {
			p.note("plan limits: the " + l.Kind + " window reported no percent")
			continue
		}
		limit := ProviderLimit{Window: l.Kind, Label: l.Kind, Percent: *l.Percent, Severity: l.Severity}
		switch l.Kind {
		case "session":
			limit.Window, limit.Label = windowFiveHour, "5-hour"
		case "weekly_all":
			limit.Window, limit.Label = windowSevenDay, "Weekly"
		case "spend":
			hasSpend = true
			limit.Window, limit.Label = l.Group+"_spend", l.Group+" spend"
			if l.Group == "monthly" {
				limit.Label = "Monthly spend"
			}
		case "weekly_scoped":
			limit.Window, limit.Label = windowSevenDay+":scoped", "Weekly"
			if l.Scope != nil && l.Scope.Model.DisplayName != "" {
				limit.Window = windowSevenDay + ":" + strings.ToLower(strings.ReplaceAll(l.Scope.Model.DisplayName, " ", "-"))
				limit.Label += " (" + l.Scope.Model.DisplayName + ")"
			}
		}
		if t, err := time.Parse(time.RFC3339, l.ResetsAt); err == nil {
			limit.ResetsAt = &t
		}
		p.snap.Limits = append(p.snap.Limits, limit)
	}

	if e := u.RateLimits.ExtraUsage; !hasSpend && e != nil && e.Utilization != nil {
		p.snap.Limits = append(p.snap.Limits, ProviderLimit{Window: "monthly_extra_usage", Label: "Monthly extra usage", Percent: *e.Utilization})
	}
}

// --- Codex ---------------------------------------------------------------------

func codexReplyID(line []byte) string {
	var r struct {
		ID     json.Number `json:"id"`
		Method string      `json:"method"`
	}
	if json.Unmarshal(line, &r) != nil || r.Method != "" {
		return ""
	}
	return r.ID.String()
}

func rpcResult(raw []byte, into any) error {
	var r struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return err
	}
	if r.Error != nil {
		return errors.New(oneLine(r.Error.Message, 120))
	}
	return json.Unmarshal(r.Result, into)
}

// codexWindow is one rate-limit window: its length in minutes and when it resets.
type codexWindow struct {
	UsedPercent *float64 `json:"usedPercent"`
	Minutes     int      `json:"windowDurationMins"`
	ResetsAt    int64    `json:"resetsAt"`
}

func (w codexWindow) limit() ProviderLimit {
	var l ProviderLimit
	if w.UsedPercent != nil {
		l.Percent = *w.UsedPercent
	}
	switch {
	case w.Minutes == 7*24*60:
		l.Window, l.Label = windowSevenDay, "Weekly"
	case w.Minutes == 5*60:
		l.Window, l.Label = windowFiveHour, "5-hour"
	case w.Minutes > 0 && w.Minutes%(24*60) == 0:
		l.Label = fmt.Sprintf("%d-day", w.Minutes/(24*60))
	case w.Minutes > 0 && w.Minutes%60 == 0:
		l.Label = fmt.Sprintf("%d-hour", w.Minutes/60)
	default:
		l.Label = fmt.Sprintf("%d-minute", w.Minutes)
	}
	if l.Window == "" {
		l.Window = fmt.Sprintf("%dm", w.Minutes)
	}
	if w.ResetsAt > 0 {
		t := time.Unix(w.ResetsAt, 0).UTC()
		l.ResetsAt = &t
	}
	return l
}

// codex asks one `app-server` for the account, the rate limits and the models. It
// sends no thread/ or turn/ request: a thread starts the user's configured MCP
// servers and writes a rollout, and no -c switch unloads those servers (`-c
// mcp_servers={}` merges and removes nothing; `null` stops the app-server; measured
// on codex-cli 0.162.1). The exchange below starts none of them, with or without it.
func (p *prober) codex() {
	args := []string{"app-server", "--disable", "hooks"}
	command := cmdLine(p.program, "app-server") + " (initialize, account/read, account/rateLimits/read, model/list)"
	call := func(id int, method string, params any) any {
		return map[string]any{"id": id, "method": method, "params": params}
	}
	replies, err := p.converse(codexServerTimeout, args, command, codexReplyID,
		exchange{
			send: []any{call(1, "initialize", map[string]any{"clientInfo": map[string]any{"name": "olivares", "version": "1"}})},
			wait: []string{"1"},
		},
		exchange{
			send: []any{map[string]any{"method": "initialized"}, call(2, "account/read", map[string]any{"refreshToken": false}),
				call(3, "account/rateLimits/read", nil), call(4, "model/list", map[string]any{})},
			wait: []string{"2", "3", "4"},
		})
	if _, ok := replies["1"]; !ok {
		p.note("app-server: " + err.Error())
		return
	}
	// result decodes one reply into v, or notes why it is missing.
	result := func(id, what string, v any) bool {
		raw, ok := replies[id]
		if !ok {
			p.note(what + ": " + err.Error())
			return false
		}
		if err := rpcResult(raw, v); err != nil {
			p.note(what + ": " + (&probeError{command, err}).Error())
			return false
		}
		return true
	}
	var account struct {
		Account *struct {
			Type  string `json:"type"`
			Email string `json:"email"`
			Plan  string `json:"planType"`
		} `json:"account"`
	}
	if result("2", "account", &account) && account.Account != nil {
		a := account.Account
		p.snap.AuthMethod, p.snap.Plan = a.Type, a.Plan
		if a.Email != "" {
			p.snap.Email = maskEmail(a.Email)
		}
	}
	var limits struct {
		RateLimits struct {
			Primary   *codexWindow `json:"primary"`
			Secondary *codexWindow `json:"secondary"`
			Credits   *struct {
				Balance    *string `json:"balance"`
				HasCredits bool    `json:"hasCredits"`
				Unlimited  bool    `json:"unlimited"`
			} `json:"credits"`
		} `json:"rateLimits"`
	}
	if result("3", "plan limits", &limits) {
		if c := limits.RateLimits.Credits; c != nil {
			p.snap.Credits = &sessions.AccountCredit{Balance: c.Balance, HasCredits: c.HasCredits, Unlimited: c.Unlimited}
		}
		for _, w := range []*codexWindow{limits.RateLimits.Primary, limits.RateLimits.Secondary} {
			if w != nil && w.UsedPercent != nil {
				p.snap.Limits = append(p.snap.Limits, w.limit())
			}
		}
	}
	var list struct {
		Data []struct {
			Model       string `json:"model"`
			DisplayName string `json:"displayName"`
			Hidden      bool   `json:"hidden"`
		} `json:"data"`
	}
	if result("4", "models", &list) {
		for _, mo := range list.Data {
			if !mo.Hidden && mo.Model != "" && len(p.snap.Models) < maxProviderModels {
				p.snap.Models = append(p.snap.Models, ProviderModel{ID: mo.Model, Name: mo.DisplayName})
			}
		}
	}
}

// --- JSON lines over stdio -----------------------------------------------------

// exchange is one round of a stdio conversation: write the messages, then wait for
// the replies with these ids before the next round.
type exchange struct {
	send []any
	wait []string
}

// converse starts the tool, runs the rounds in order and returns the replies it
// got, by id, even when a later round failed. idOf names the id a line answers.
func (p *prober) converse(timeout time.Duration, args []string, command string, idOf func([]byte) string, rounds ...exchange) (map[string][]byte, error) {
	p.sources = append(p.sources, command)
	got := map[string][]byte{}
	ctx, cancel := context.WithTimeout(p.ctx, timeout)
	defer cancel()
	cmd, release, err := p.m.command(ctx, p.snap.Driver, p.program, p.cfgDir, readEnv(p.snap.Driver, p.env), args...)
	if err != nil {
		return got, &probeError{command, err}
	}
	defer release()
	cmd.Dir, cmd.WaitDelay = envValue(p.env, "HOME"), 200*time.Millisecond
	in, err := cmd.StdinPipe()
	if err != nil {
		return got, &probeError{command, err}
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return got, &probeError{command, err}
	}
	if err := cmd.Start(); err != nil {
		return got, &probeError{command, err}
	}
	// A child that outlives the tool and holds its stdout must not keep the read blocked.
	stop := context.AfterFunc(ctx, func() { _ = out.Close() })
	defer func() { stop(); _ = in.Close(); cancel(); _ = cmd.Wait() }()
	lines := bufio.NewScanner(out)
	lines.Buffer(make([]byte, 0, 64<<10), maxToolLine)
	for _, round := range rounds {
		for _, msg := range round.send {
			b, _ := json.Marshal(msg)
			if _, err := in.Write(append(b, '\n')); err != nil {
				return got, &probeError{command, commandFailure(ctx, err)}
			}
		}
		for pending := len(round.wait); pending > 0 && lines.Scan(); {
			if id := idOf(lines.Bytes()); slices.Contains(round.wait, id) {
				got[id] = slices.Clone(lines.Bytes())
				pending--
			}
		}
		for _, id := range round.wait {
			if _, ok := got[id]; !ok {
				err := lines.Err()
				if err == nil {
					err = io.ErrUnexpectedEOF
				}
				return got, &probeError{command, commandFailure(ctx, err)}
			}
		}
	}
	return got, nil
}

// --- small helpers -------------------------------------------------------------

// cmdLine is the command as shown to the operator: the tool's name, not its path.
func cmdLine(program string, args ...string) string {
	return strings.Join(append([]string{filepath.Base(program)}, args...), " ")
}

func commandFailure(ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return errors.New("timed out")
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		msg := "exit status " + strconv.Itoa(exit.ExitCode())
		if s := oneLine(string(exit.Stderr), 200); s != "" {
			msg += ": " + s
		}
		return errors.New(msg)
	}
	return err
}

func firstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}

// oneLine collapses whitespace and keeps at most n characters.
func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
