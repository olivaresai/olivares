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
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/cmd/olivares/internal/toolinstall"
	"github.com/olivaresai/olivares/connectors/redact"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secret"
	"github.com/olivaresai/olivares/modules/sessions"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// Signing a tool in runs the tool's OWN login on this node, as the engine's OS
// user, with the tool's standard home: Claude Code `auth login --claudeai`
// (subscription) or `--console` (an Anthropic Console account, billed by use);
// the browser shows a code the operator pastes back, and Codex
// and Grok Build `login --device-auth` (a link and a one-time code). The login is
// stored where the tool itself keeps it (~/.claude, ~/.codex, ~/.grok), which is
// the home a profile
// with auth_source provider_account_home and no named home runs under. Nothing
// here reads, copies or returns a credential: the page relays the link and the
// code, and the status read asks the tool itself.
//
// Docs: code.claude.com/docs/en/authentication (paste-code login for remote
// machines, credentials in .credentials.json under the config directory) and
// learn.chatgpt.com/docs/auth (codex login --device-auth, CODEX_HOME). Grok Build
// documents its device login in its own binary (1.0.46: "grok login --device-auth
// (or --device-code): no browser needed on the target machine"; the session token
// in ~/.grok/auth.json, refreshed by signing in again after 7 days).
// OpenCode signs in to its own providers with `auth login --provider opencode`
// (the OpenCode console key: Zen and the free models) or `--provider
// opencode-go` (the Go subscription): the tool prints its key prompt, the person
// types the key in the console or the CLI, and the engine hands it to the tool's
// stdin (needs_key) without keeping, logging or returning it. Its ChatGPT method
// is `auth login --provider openai --method "ChatGPT Pro/Plus (headless)"`: the
// tool polls its device authorization. Either way the tool stores the login
// under HOME/.local/share/opencode/auth.json; loopback browser methods are not
// relayed. Docs: opencode.ai/docs/cli/ (auth login flags, auth list, auth.json).

const (
	signInTimeout   = 15 * time.Minute
	maxSignInOutput = 64 << 10
	// maxSignInLine is the longest sign-in output line read whole: the longest URL
	// Chrome opens, 2 MiB (url::kMaxURLChars;
	// https://chromium.googlesource.com/chromium/src/+/main/docs/security/url_display_guidelines/url_display_guidelines.md).
	// A longer line is read in parts and the reading goes on.
	maxSignInLine = 2 << 20
	maxPastedCode = 2048
	maxReason     = 240
)

// statusTimeout bounds one native status process. OpenCode's `auth list` took 6 to 24 s on
// 2-vCPU servers (measured on a busy host), so 25 s leaves most reads a real answer, within
// providerProbeTimeout (1 m). A read past it is Checking, never a failure: no fixed bound
// holds on every loaded host. A variable so a test can shorten it.
var statusTimeout = 25 * time.Second

// toolOutputWait is how long a read waits for the rest of the tool's output once the tool has
// ended or was stopped. The engine copies it, which on a busy server can take longer than a
// moment, and a tool that has ended did answer in time. A child of the tool can hold the output
// open, so the wait has an end. A variable so a test can shorten it.
var toolOutputWait = 5 * time.Second

// slowStatusRead is how long a status read may take before the engine log says so: the
// console's own load target. A read that fails or the tool answers with something the
// engine cannot read is logged at any speed.
var slowStatusRead = 5 * time.Second

// statusOutcome names how a status read ended. A caller that left is "canceled"; a tool
// that answered but not in a form the engine reads is "unrecognized", whose error says only
// that the status could not be read.
func statusOutcome(err error, st SignInStatus) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, exec.ErrWaitDelay), err == nil && st.Checking:
		// A read still checking answers without an error, but its process timed out: the
		// log names that cause.
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case st.unrecognized:
		return "unrecognized"
	case err != nil:
		return "failed"
	}
	return "ok"
}

// logStatusRead says which tool's status read failed, timed out or was slow, and how long
// it took, so a stalled first hour names its cause. It never carries the tool's
// output or the error text: a status line can name an account. A fast read that succeeded,
// or that its caller abandoned (a closed page), is not a finding; an abandoned one that
// had already run past the load target is, because that is how a stall looks from a page.
func logStatusRead(what, driver string, started time.Time, err error, st SignInStatus) {
	elapsed := time.Since(started)
	outcome := statusOutcome(err, st)
	if elapsed < slowStatusRead && (outcome == "ok" || outcome == "canceled") {
		return
	}
	slog.Warn(what, "driver", driver, "elapsed_ms", elapsed.Milliseconds(), "outcome", outcome)
}

// SignIn is one login in progress. It never carries the pasted code.
type SignIn struct {
	ID         model.ID `json:"id"`
	Driver     string   `json:"driver"`
	State      string   `json:"state"`
	URL        string   `json:"url,omitempty"`
	UserCode   string   `json:"user_code,omitempty"`
	Message    string   `json:"message,omitempty"`
	AccountRef string   `json:"account_ref,omitempty"`

	stdin       io.WriteCloser
	cancel      context.CancelFunc
	expires     time.Time
	tenant      model.TenantID
	configDir   string
	geminiStage int    // expected native ACP response id; only the output reader advances it
	lastLine    string // the tool's last non-empty output line, raw: never shown as is
	keyPrompt   string // the line on which the tool waits for a typed API key; empty for other methods
	keyURL      string // the page that issues that key, when the tool prints none
	login       string // the status method this sign-in must leave listed (OpenCode); empty: any login
	// earlyCode is a device code the tool labeled ("Enter code: ABCD-12345") before it
	// printed its link, as OpenCode 2 does; it becomes UserCode once the link is known.
	earlyCode string
	// owner is the person whose own account this login signs in (signin_owner.go): only
	// that person's account routes read, complete or cancel it. Empty: an operator's login,
	// which the system routes serve and no account route sees.
	owner               string
	sharedAccount       bool // deliberately shared when the operator started this flow
	childOwner          signInCallbackOwner
	agyMethod           string
	agyNamedHome        string
	agyCallbackHost     string
	agyCallbackPort     int
	agyCallbackPath     string
	agyExpectedState    string
	agyCallbackInFlight bool
	agyCallbackUsed     bool
}

// Sign-in states. needs_code: Claude waits for the code its page shows;
// needs_key: the tool's own prompt waits for the API key its vendor issues;
// waiting: Codex waits for the operator to enter its code on the link.
const (
	signInStarting = "starting"
	signInNeedCode = "needs_code"
	signInNeedKey  = "needs_key"
	signInWaiting  = "waiting"
	signInChecking = "checking"
	signInDone     = "signed_in"
	signInFailed   = "failed"
)

// SignInStatus is what the tool itself says about its login on this node.
type SignInStatus struct {
	Driver     string  `json:"driver"`
	Installed  bool    `json:"installed"`
	SignedIn   bool    `json:"signed_in"`
	Method     string  `json:"method,omitempty"`
	Account    string  `json:"account,omitempty"`
	Plan       string  `json:"plan,omitempty"`
	AccountRef string  `json:"account_ref,omitempty"`
	Pending    *SignIn `json:"pending,omitempty"`
	// LastSignedInAt is when the product last confirmed this account's sign-in (RFC 3339),
	// for a NAMED account only; absent for the default login and for an account never signed
	// in through the product. It is what lets a console say a signed-out account was signed
	// in before; it is not a reason, which the tools' status reads do not carry.
	LastSignedInAt string `json:"last_signed_in_at,omitempty"`
	// EndedReason says why a NAMED account's sign-in ended, for an account the product
	// signed in before (LastSignedInAt) that the tool now reports signed out, by what the
	// engine sees of the tool's own credential file (never opened): "credential_removed"
	// when the file is gone (a sign-out, or the account's files were cleared), and
	// "credential_refused" when it is still there and the tool no longer accepts it (it
	// expired or was revoked). Absent otherwise, and for a tool whose login is not one file.
	EndedReason string `json:"ended_reason,omitempty"`
	// Reason says why a tool the person thinks is signed in cannot run a session here,
	// when the tool's own answers show why; absent otherwise.
	Reason string `json:"reason,omitempty"`
	// Checking says the tool's own status command did not answer within statusTimeout on
	// this node: whether it is signed in is unknown, never a failure. Nothing keeps that
	// answer, so the next read asks the tool again, and it never refuses a session's start
	// (LoginStatusForProfile). SignedIn is then false: no answer confirmed a login.
	Checking bool `json:"checking,omitempty"`

	// Methods are the official login methods the tool offers; absent for a tool with one.
	Methods []driverfacts.LoginMethodInfo `json:"methods,omitempty"`

	quota *QuotaTelemetry

	// unrecognized: the tool answered in a form this reader does not know, which is
	// not the same as "not signed in": the read returns errSignInStatus.
	unrecognized bool
	// credential is what the status read saw of the tool's credential file when the tool
	// said it was signed out; credentialUnknown otherwise.
	credential credentialState
	// serverHome is the configuration home of the engine user's own login, set when
	// that login is the answer (readLoginStatus); never sent to a client.
	serverHome string
}

var (
	errSignInStatus = errors.New("the tool's sign-in status could not be read")
	ansiEscape      = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07]*(\x07|\x1b\\)`)
	firstURL        = regexp.MustCompile(`https://[^\s\x1b]+`)
	// Native errors can name a request endpoint; it is not a sign-in prompt.
	// OpenCode prefixes its output with terminal UI markers.
	signInError = regexp.MustCompile(`(?i)^\s*[│●■✖]?\s*(?:error|fatal|failure|failed)\b`)
	deviceCode  = regexp.MustCompile(`\b[A-Z0-9]{4}-[A-Z0-9]{4,5}\b`)
	// Grok prints "Code: <code>"; its server's codes are [A-Z0-9-] (the binary
	// refuses any other), with or without a dash.
	labelledCode = regexp.MustCompile(`(?i)\bcode:\s*([A-Z0-9][A-Z0-9-]{3,15})\b`)
	// signInPrompt opens a line on which the tool waits for the person (Grok
	// 1.0.46 ends it with U+2026, Claude Code 2.1): it says nothing about a
	// failure, only what follows it on that line can.
	signInPrompt = regexp.MustCompile(`^\s*(?:Waiting for approval[.…]*|Paste code here if prompted >)`)
	// A sign-in reason keeps a URL's scheme and host only, and no query anywhere:
	// a path, query or userinfo can carry a code or token.
	urlTail  = regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://)(?:[^\s/?#@]*@)?([^\s/?#@"'()<>,;\\]*)[^\s"'()<>]*`)
	urlQuery = regexp.MustCompile(`\?[^\s"'()<>]*=[^\s"'()<>]*`)
	// Elsewhere in the reason, no user:password@ without a scheme, no value of a
	// name=value or JSON "name": value (a quoted value whole) unless the name only
	// says what went wrong, and no value a label announces (a code, token or
	// password, or a credential after an auth scheme) unless it reads as a word:
	// letters, one leading capital at most, up to 14 ("authentication") and a
	// vowel (device-code alphabets have none). An Authorization header's
	// credential goes whatever it reads as.
	// ponytail: a lowercase run of up to 14 letters with a vowel after a label
	// reads as a word; mask it if a tool's code, token or state takes that shape.
	userInfo    = regexp.MustCompile(`\b[\w.%+-]+:[^\s/@]+@`)
	assignment  = regexp.MustCompile(`(?:([\w.-]+)=|"([\w.-]+)"\s*:\s*)("[^"]*"|'[^']*'|[^\s"'()<>;&,{}\[\]]+)`)
	authHeader  = regexp.MustCompile(`(?i)\b((?:proxy-)?authorization\s*:\s*[a-z][\w-]*\s+)[\w.~+/=-]{8,}`)
	secretLabel = regexp.MustCompile(`\b((?i:(?:(?:user|device)[ _-]?)?code|otp|pin|token|password|passwd|secret|state|nonce|basic|bearer|digest|negotiate|ntlm|apikey)["']?(?:\s+is\s+|\s*[:=-]\s*|\s+)["']?)("[^"]*"|'[^']*'|[A-Z0-9]{4}[ -][A-Z0-9]{4,5}\b|[\w.~+/=-]{4,})`)
	plainWord   = regexp.MustCompile(`^[A-Za-z][a-z]{0,13}$`)
	// opaqueToken is a long run with no spaces, and mixedToken a shorter one with
	// digits and letters: a token or code no recognized shape caught. Words,
	// numbers, hosts and timestamps have neither; a model or target name such as
	// gpt-4o-mini is masked too (over-redaction is allowed, a leak is not).
	opaqueToken = regexp.MustCompile(`[A-Za-z0-9_\-+/=.~#]{32,}`)
	mixedToken  = regexp.MustCompile(`[A-Za-z0-9_\-+/~%]{8,}`)
	// reasonFields are the name=value fields that say what went wrong.
	reasonFields = map[string]bool{"status": true, "error": true, "error_description": true, "message": true}
)

// signInReason makes the tool's own last line safe to show and log: no entity,
// control or format character, full-width forms read as ASCII, a URL cut to its
// scheme and host, no query, userinfo, assigned or labeled secret, no recognized
// secret, no one-time code (the one it printed, or one shaped like Codex's), no
// opaque or mixed token, and at most maxReason bytes.
func signInReason(line, userCode string) string {
	line = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r), unicode.IsSpace(r):
			return ' '
		case unicode.Is(unicode.Cf, r):
			return -1
		case r >= 0xFF01 && r <= 0xFF5E: // full-width ! to ~
			return r - 0xFF01 + '!'
		}
		return r
	}, html.UnescapeString(line))
	line = urlQuery.ReplaceAllString(urlTail.ReplaceAllString(line, "$1$2"), "")
	line = opaqueToken.ReplaceAllString(redact.Clean(line), "[REDACTED]")
	line = assignment.ReplaceAllStringFunc(userInfo.ReplaceAllString(line, "[REDACTED]@"), func(m string) string {
		sub := assignment.FindStringSubmatch(m)
		if reasonFields[sub[1]+sub[2]] {
			return m
		}
		return strings.TrimSuffix(m, sub[3]) + "[REDACTED]"
	})
	if userCode != "" {
		line = strings.ReplaceAll(line, userCode, "[code]")
	}
	line = secretLabel.ReplaceAllStringFunc(authHeader.ReplaceAllString(line, "${1}[REDACTED]"), func(m string) string {
		sub := secretLabel.FindStringSubmatch(m)
		if plainWord.MatchString(sub[2]) && strings.ContainsAny(strings.ToLower(sub[2]), "aeiouy") {
			return m // "code request failed", "Basic authentication", "token rejected"
		}
		return sub[1] + "[REDACTED]"
	})
	line = mixedToken.ReplaceAllStringFunc(deviceCode.ReplaceAllString(line, "[code]"), func(run string) string {
		letter := strings.IndexFunc(run, unicode.IsLetter)
		if letter < 0 || strings.IndexFunc(run[letter+1:], unicode.IsLetter) < 0 || strings.IndexFunc(run, unicode.IsDigit) < 0 {
			return run // a word, a number, or a timestamp such as 2026-10-06T12
		}
		return "[REDACTED]"
	})
	line = strings.TrimRight(strings.Join(strings.Fields(line), " "), ".")
	if len(line) > maxReason {
		line = strings.ToValidUTF8(line[:maxReason], "") + "…"
	}
	return line
}

// signInFailure is what a login that ended without signing in tells the person:
// the tool's own reason and exit status when it exited with an error after
// printing one, else the plain sentence; always one next step. Each failure is
// logged once, with the same safe reason.
func signInFailure(driver string, err error, lastLine, userCode string) string {
	reason := signInReason(lastLine, userCode)
	status := "exit status 0"
	if err != nil {
		status = err.Error()
	}
	slog.Warn("tool sign-in failed", "driver", driver, "status", status, "reason", reason)
	var exit *exec.ExitError
	if reason == "" || !errors.As(err, &exit) || !exit.Exited() {
		return "The sign-in did not complete. Start it again."
	}
	name := driver
	if facts, ok := driverfacts.Lookup(driver); ok && facts.Name != "" {
		name = facts.Name
	}
	return name + " stopped (" + status + "): " + reason + ". Fix that, then start the sign-in again."
}

// deviceSignIn reports whether a tool's login is a device login (a link and a
// one-time code the operator enters there), as opposed to Claude's pasted code.
func deviceSignIn(driver string) bool {
	facts, _ := driverfacts.Lookup(driver)
	return facts.SignIn == driverfacts.SignInDevice
}

// linkSignIn reports whether a tool's login is a link the person approves in a browser,
// with nothing to type back: the tool ends on its own once the browser approves.
func linkSignIn(driver string) bool {
	facts, _ := driverfacts.Lookup(driver)
	return facts.SignIn == driverfacts.SignInLink
}

// userCodeIn finds a device login's one-time code in one line of its output.
func userCodeIn(driver, line string) string {
	if driver == "grok" {
		if m := labelledCode.FindStringSubmatch(line); m != nil {
			return m[1]
		}
	}
	return deviceCode.FindString(line)
}

// SetProgramResolver tells the module which executable a driver runs on this
// node (the same answer a session launch gets). Nil means "not installed".
func (m *Module) SetProgramResolver(resolve func(driver string) string) {
	m.mu.Lock()
	m.resolveProgram = resolve
	m.statusReads = nil
	m.mu.Unlock()
}

func (m *Module) program(driver string) string {
	m.mu.Lock()
	resolve := m.resolveProgram
	m.mu.Unlock()
	if resolve == nil {
		return ""
	}
	return resolve(driver)
}

// LoginHomeFunc says where a tenant's own login of a tool lives on this node: the
// HOME the product created for it and the tool's configuration directory inside
// (sessions.ToolLoginHome, under the data directory). It refuses a tenant this
// node does not serve.
type LoginHomeFunc func(ctx context.Context, tenant model.TenantID, driver, accountRef string) (home, configDir string, err error)

func loginHomeError(w http.ResponseWriter, err error) {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, exec.ErrWaitDelay) {
		fail(w, 503, "unavailable", "The tool's sign-in status check timed out. Try again.")
		return
	}
	if toolinstall.KindOf(err) == toolinstall.KindVerificationUnavailable { // the node-wide rule, with its own sentence, before a probeError wrap
		installerError(w, err)
		return
	}
	var host *confine.HostLimitError
	if errors.As(err, &host) { // what this host is missing, in its fixed sentence
		fail(w, 503, "unavailable", "The tool's sign-in status could not be read on this node: "+host.Error())
		return
	}
	var probe *probeError
	if errors.As(err, &probe) {
		fail(w, 503, "unavailable", signInReason(probe.Error(), ""))
		return
	}
	if errors.Is(err, errSignInStatus) {
		fail(w, 503, "unavailable", "The tool's sign-in status could not be read. Try again.")
		return
	}
	var refusal interface{ HTTPStatusCode() int }
	if errors.As(err, &refusal) && refusal.HTTPStatusCode() >= 400 && refusal.HTTPStatusCode() < 500 {
		code := "account_login_refused"
		if refusal.HTTPStatusCode() == 404 {
			code = "not_found"
		}
		fail(w, refusal.HTTPStatusCode(), code, err.Error())
		return
	}
	fail(w, 503, "unavailable", "This node cannot use the tool's login home.")
}

// SetPersonOwned binds the question whether an account is a person's own login.
func (m *Module) SetPersonOwned(f func(ctx context.Context, tenant model.TenantID, accountRef string) (bool, error)) {
	m.mu.Lock()
	m.personOwned = f
	m.mu.Unlock()
}

// SetSignInPlacement binds the stored account classification and the live edition.
func (m *Module) SetSignInPlacement(shared func(context.Context, model.TenantID, string) (bool, error), edition func() string) {
	m.mu.Lock()
	m.sharedAccount, m.signInEdition = shared, edition
	m.mu.Unlock()
}

// admitOperatorSignIn checks the account the flow was bound to and its current
// classification before opening a home or handing the waiting tool a code.
func (m *Module) admitOperatorSignIn(w http.ResponseWriter, r *http.Request, target *signInTarget) bool {
	if target.owner != "" || target.accountRef == "" {
		return true
	}
	m.mu.Lock()
	lookup, edition := m.sharedAccount, m.signInEdition
	m.mu.Unlock()
	if lookup == nil {
		unavailable(w)
		return false
	}
	shared, err := lookup(r.Context(), target.tenant, target.accountRef)
	if err != nil {
		unavailable(w)
		return false
	}
	target.sharedAccount = target.sharedAccount || shared
	if target.sharedAccount && (edition == nil || !license.EditionCovers(edition(), license.EditionEngineer)) {
		refusal := api.NewEditionRequired(license.EditionEngineer, "shared_providers", "Signing in a shared provider")
		write(w, http.StatusForbidden, api.EditionRefusalBody(refusal))
		return false
	}
	return true
}

// refusePersonOwned answers false after writing the refusal when accountRef is a person's
// own login: its owner signs it in, and its login state is theirs to read. The operator is
// answered as for an account that does not exist (concealAccount).
func (m *Module) refusePersonOwned(w http.ResponseWriter, r *http.Request, tenant model.TenantID, driver, accountRef string) bool {
	m.mu.Lock()
	owned := m.personOwned
	m.mu.Unlock()
	if accountRef == "" || owned == nil {
		return true
	}
	is, err := owned(r.Context(), tenant, accountRef)
	if err != nil {
		fail(w, 503, "unavailable", "Whether this account is a person's own could not be read.")
		return false
	}
	if is {
		m.concealAccount(w, r, tenant, driver)
		return false
	}
	return true
}

// errNoSuchAccount is the answer for an account reference no login home names, when the
// node's own lookup gives none (sessions.ProviderLoginHome answers this one).
var errNoSuchAccount = &concealedAccount{}

type concealedAccount struct{}

func (*concealedAccount) Error() string       { return "provider profile not found" }
func (*concealedAccount) HTTPStatusCode() int { return 404 }

// concealAccount writes, for a person's own account on the operator's routes, the answer the
// same call gets for a reference no account has (dev row 4): the node's login home is
// asked for a reference nothing has, and its refusal is written as every route writes it.
// Nothing is created: the lookup alone answers, and no home is made for that reference.
func (m *Module) concealAccount(w http.ResponseWriter, r *http.Request, tenant model.TenantID, driver string) {
	m.mu.Lock()
	loginHome := m.loginHome
	m.mu.Unlock()
	err := error(errNoSuchAccount)
	if loginHome != nil {
		if _, _, lookup := loginHome(r.Context(), tenant, driver, "ppf_"+model.NewID().String()); lookup != nil {
			err = lookup
		}
	}
	loginHomeError(w, err)
}

// SetLoginHome wires where the tools' own logins live (the composition root).
func (m *Module) SetLoginHome(f LoginHomeFunc) {
	m.mu.Lock()
	m.loginHome = f
	m.statusReads = nil
	m.mu.Unlock()
}

// SetServerLoginOpen wires who may use a tool already signed in for the engine's
// own user (the composition root).
func (m *Module) SetServerLoginOpen(open func(context.Context, model.TenantID) bool) {
	m.mu.Lock()
	m.serverLoginOpen = open
	m.statusReads = nil
	m.mu.Unlock()
}

// ServerLoginHome is the configuration home of the engine user's own login when a new
// session of this tool and organization runs on it, and otherwise why that login cannot
// run one, when the tool's answers show why. Both are empty for any other case.
func (m *Module) ServerLoginHome(ctx context.Context, tenant model.TenantID, driver string) (configHome, unusable string) {
	st, err := m.readLoginStatus(ctx, tenant, driver, "")
	if err != nil {
		return "", ""
	}
	return st.serverHome, st.Reason
}

// OnSignedIn wires what a confirmed sign-in tells the rest of the engine (the
// composition root): the models module refreshes that tenant's model lists.
func (m *Module) OnSignedIn(f func(model.TenantID)) {
	m.mu.Lock()
	m.signedIn = f
	m.mu.Unlock()
}

// SetSignedInAt binds the question when the product last confirmed a named account's
// sign-in (the composition root: the sessions module keeps it).
func (m *Module) SetSignedInAt(f func(ctx context.Context, tenant model.TenantID, accountRef string) (time.Time, bool)) {
	m.mu.Lock()
	m.signedInAt = f
	m.mu.Unlock()
}

// withSignedInAt adds when the account was last signed in to a status read of a NAMED
// account; the default login (no account) asks nothing and carries nothing.
func (m *Module) withSignedInAt(ctx context.Context, tenant model.TenantID, accountRef string, st SignInStatus) SignInStatus {
	if accountRef == "" {
		return st
	}
	m.mu.Lock()
	f := m.signedInAt
	m.mu.Unlock()
	if f == nil {
		return st
	}
	if at, ok := f(ctx, tenant, accountRef); ok {
		st.LastSignedInAt = at.UTC().Format(time.RFC3339)
		if st.Installed && !st.SignedIn {
			st.EndedReason = st.credential.endedReason()
		}
	}
	return st
}

// credentialState is what a status read saw of a tool's credential file.
type credentialState int8

const (
	credentialUnknown credentialState = iota
	credentialKept
	credentialGone
)

// endedReason is the ended_reason a signed-out account's credential file says.
func (c credentialState) endedReason() string {
	switch c {
	case credentialGone:
		return "credential_removed"
	case credentialKept:
		return "credential_refused"
	}
	return ""
}

// credentialFile is the file a tool keeps its own login in, under the status read's
// environment; "" for a tool whose login is not one file the engine knows.
func credentialFile(driver, home string, env []string) string {
	switch driver {
	case "claude":
		return filepath.Join(envValue(env, "CLAUDE_CONFIG_DIR"), ".credentials.json")
	case "codex":
		return filepath.Join(envValue(env, "CODEX_HOME"), "auth.json")
	case "antigravity":
		return filepath.Join(envValue(env, "GEMINI_HOME"), "antigravity-acp", "acp_token.json")
	case "muse-code":
		configHome := envValue(env, "XDG_CONFIG_HOME")
		if configHome == "" && home != "" {
			configHome = filepath.Join(home, ".config")
		}
		if configHome == "" {
			return ""
		}
		return filepath.Join(configHome, "muse", "auth.json")
	case "opencode":
		dataHome := envValue(env, "XDG_DATA_HOME")
		if dataHome == "" {
			dataHome = filepath.Join(home, ".local", "share")
		}
		return filepath.Join(dataHome, "opencode", "auth.json")
	}
	return ""
}

// seeCredential notes, on a signed-out answer, whether the tool's credential file is still
// there. It only stats the file: a login's contents are never read.
func seeCredential(st SignInStatus, home string, env []string) SignInStatus {
	path := credentialFile(st.Driver, home, env)
	if st.SignedIn || st.Checking || path == "" || !filepath.IsAbs(path) {
		return st
	}
	switch _, err := os.Stat(path); {
	case err == nil:
		st.credential = credentialKept
	case os.IsNotExist(err):
		st.credential = credentialGone
	}
	return st
}

// OnAccountSignedIn wires what a confirmed sign-in of a NAMED account tells the rest of the
// engine (the composition root): the sessions module keeps when it completed, so the account
// reads can say when the account was last signed in here. The default login names no account
// and tells nothing. f does its own I/O; it is never called under the module's lock.
func (m *Module) OnAccountSignedIn(f func(tenant model.TenantID, accountRef string)) {
	m.mu.Lock()
	m.accountSignedIn = f
	m.mu.Unlock()
}

// tellAccountSignedIn tells OnAccountSignedIn's callback that the tool confirmed the
// sign-in of the named account; a sign-in without an account tells nothing.
func (m *Module) tellAccountSignedIn(tenant model.TenantID, accountRef string) {
	if accountRef == "" {
		return
	}
	m.mu.Lock()
	f := m.accountSignedIn
	m.mu.Unlock()
	if f != nil {
		f(tenant, accountRef)
	}
}

// toolEnv is the child's whole environment: the tenant's login home the product
// created, PATH, the tool's configuration directory inside that home and the
// host's way out (hostNetworkEnv), and nothing else. The engine's own HOME,
// CLAUDE_CONFIG_DIR, CODEX_HOME or API keys never reach it; the engine user's own
// login is read apart, under the node's rule (readLoginStatus).
func (m *Module) toolEnv(ctx context.Context, tenant model.TenantID, driver, accountRef string) (env []string, configDir string, err error) {
	m.mu.Lock()
	loginHome := m.loginHome
	m.mu.Unlock()
	if loginHome == nil {
		return nil, "", errors.New("this node has no place for the tools' own logins")
	}
	home, configDir, err := loginHome(ctx, tenant, driver, accountRef)
	if err != nil {
		return nil, "", err
	}
	for _, dir := range []string{home, configDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, "", err
		}
	}
	env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "LANG=C.UTF-8", "TERM=dumb", "NO_COLOR=1", "BROWSER=true"}
	facts, ok := driverfacts.Lookup(driver)
	if !ok || facts.SignIn == "" {
		return nil, "", errors.New("sign-in is available for " + driverfacts.JoinList(driverfacts.SignInNames(), "and"))
	}
	configValue := configDir
	if driver == "gemini-cli" {
		if filepath.Base(configDir) != ".gemini" {
			return nil, "", errors.New("Gemini CLI needs a configuration home named .gemini") //nolint:revive,staticcheck // error-strings, ST1005: starts with the proper noun Gemini CLI
		}
		configValue = filepath.Dir(configDir)
		env = append(env, "NO_BROWSER=true", "GEMINI_CLI_NO_RELAUNCH=true")
	}
	if driver == "antigravity" {
		if filepath.Base(configDir) != ".gemini" {
			return nil, "", errors.New("Antigravity needs a configuration home named .gemini") //nolint:revive,staticcheck // error-strings, ST1005: starts with the proper noun Antigravity
		}
		env = append(env, "AGY_ACP_FORCE_FILE_STORAGE=1", "PYTHONUNBUFFERED=1", "PYTHONWARNINGS=ignore", "NO_OPEN_BROWSER=1")
	}
	if strings.HasPrefix(facts.ConfigHomeEnv, "XDG_") {
		// An XDG base directory (Muse Code's XDG_DATA_HOME) holds the tool's own folder, the
		// configuration home's last element: the tool appends that name itself, as in a
		// session (sessions' child_launch.go).
		configValue = filepath.Dir(configDir)
	}
	env = append(env, facts.ConfigHomeEnv+"="+configValue)
	env = append(env, hostNetworkEnv()...)
	if driver == "cursor" {
		// The file store keeps the login inside this home; the default store may reach for the
		// host's keyring. The link is printed for the person, never opened on this host.
		env = append(env, "AGENT_CLI_CREDENTIAL_STORE=file", "NO_OPEN_BROWSER=1")
	}
	if driver == "opencode" {
		env = append(env, "XDG_CONFIG_HOME="+filepath.Join(home, ".config"),
			"XDG_DATA_HOME="+filepath.Join(home, ".local", "share"),
			"XDG_STATE_HOME="+filepath.Join(home, ".local", "state"),
			"XDG_CACHE_HOME="+filepath.Join(home, ".cache"), "OPENCODE_DISABLE_AUTOUPDATE=1")
	}
	return env, configDir, nil
}

// hostNetworkEnv is the engine's proxy and CA variables (driverfacts.NetworkEnv),
// which a tool needs to reach its vendor from a host that goes out only through
// a proxy. A variable the engine reads as a secret stays behind, in
// either case: https_proxy usually repeats HTTPS_PROXY.
func hostNetworkEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if proxy, trust := driverfacts.NetworkEnv(name); (proxy || trust) && !secret.EnvReferenced(name) &&
			!secret.EnvReferenced(strings.ToUpper(name)) && !secret.EnvReferenced(strings.ToLower(name)) {
			env = append(env, kv)
		}
	}
	return env
}

// toolLoginLink is whether link may be relayed as the tool's sign-in link: on a host the
// tool's own login names (driverfacts LoginHosts), whole, as the terminal's safeLink
// requires; an address a tool prints before it (a notice, a release note) is not its
// sign-in. A tool that names no login host keeps the first link it prints.
func toolLoginLink(facts driverfacts.Facts, link string) bool {
	if len(facts.LoginHosts) == 0 {
		return true
	}
	u, err := url.Parse(link)
	return err == nil && facts.LoginHost(u.Hostname())
}

// hasUserInfo reports a URL that names a user (and maybe a password).
func hasUserInfo(raw string) bool {
	u, err := url.Parse(raw)
	return err != nil || u.User != nil
}

// envValue is one variable of a child environment built here.
func envValue(env []string, name string) string {
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, name+"="); ok {
			return v
		}
	}
	return ""
}

// tenantOf reads the organization a sign-in or its status is for. These are system
// routes, which ignore the tenant selection, so the tenant is named explicitly.
func tenantOf(raw string) (model.TenantID, bool) {
	t, err := model.ParseTenantID(strings.TrimSpace(raw))
	if err != nil || t.IsZero() || t.IsSystem() {
		return "", false
	}
	return t, true
}

// signInMethodRefusal is the sentence for a method id the tool does not offer: the
// valid ids when it offers several, or that it has one.
func signInMethodRefusal(facts driverfacts.Facts, method string) string {
	if len(method) > 64 {
		method = method[:64]
	}
	ids := facts.LoginMethodIDs()
	if len(ids) == 0 {
		return facts.Name + " has one sign-in method; leave method out."
	}
	return fmt.Sprintf("%s has no sign-in method %q. Use one of: %s.", facts.Name, method, strings.Join(ids, ", "))
}

// readStatus asks the installed tool whether it is signed in. A read that fails or is
// slow is logged with the whole time it took (the login home, a shared read it waited
// for, the tool's process); readNativeStatus logs the process alone.
func (m *Module) readStatus(ctx context.Context, tenant model.TenantID, driver, accountRef string) (SignInStatus, error) {
	started := time.Now()
	st, err := m.readStatusUnlogged(ctx, tenant, driver, accountRef)
	logStatusRead("tool sign-in status read", driver, started, err, st)
	return st, err
}

// readLoginStatus is the login a session of this tool and organization runs on: the
// organization's own (readStatus), otherwise the one the tool already has for the
// engine's user, where the node's rule allows it. A sign-in flow reads readStatus: this
// answer never completes one.
func (m *Module) readLoginStatus(ctx context.Context, tenant model.TenantID, driver, accountRef string) (SignInStatus, error) {
	st, err := m.readStatus(ctx, tenant, driver, accountRef)
	if err != nil || st.SignedIn || !st.Installed || accountRef != "" {
		return st, err
	}
	m.mu.Lock()
	open := m.serverLoginOpen
	m.mu.Unlock()
	if open == nil || (driver != "claude" && driver != "codex") || !open(ctx, tenant) {
		return st, nil
	}
	server, err := m.readServerLogin(ctx, tenant, st)
	if err != nil { // The organization's answer stands; readNativeStatus logged this read.
		return st, nil
	}
	return server, nil
}

// readServerLogin asks the tool about the engine user's own login, under what a session on
// it runs with: its own home named by its own variable. Claude Code and Codex keep their
// login there, and the session's HOME is the product's. The tool answers; the engine opens
// no file of it and keeps nothing. A login that is not there is not signed in, and its
// home is not created.
func (m *Module) readServerLogin(ctx context.Context, tenant model.TenantID, st SignInStatus) (SignInStatus, error) {
	home, configDir, err := serverLoginDir(st.Driver)
	if err != nil {
		return st, err
	}
	facts, _ := driverfacts.Lookup(st.Driver)
	if info, err := os.Stat(configDir); err != nil || !info.IsDir() {
		return st, nil
	}
	env := []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "LANG=C.UTF-8", "TERM=dumb", "NO_COLOR=1", facts.ConfigHomeEnv + "=" + configDir}
	st.serverHome = configDir
	read, err := m.readCachedStatus(ctx, tenant, st, m.program(st.Driver), configDir, append(env, hostNetworkEnv()...))
	if err != nil {
		return st, err
	}
	if !read.SignedIn {
		read.serverHome = ""
		if st.Driver == "claude" {
			// Signed in only with its settings on: the tool says so, and no governed session can
			// use it. Its answer is kept as a yes or no; the settings themselves are not read.
			st.serverHome = ""
			if withSettings, err := m.readCachedStatus(ctx, tenant, st, m.program(st.Driver), configDir, append(env, hostNetworkEnv()...)); err == nil && withSettings.SignedIn {
				read.Reason = claudeSettingsOnlyLogin
			}
		}
	}
	return read, nil
}

// claudeSettingsOnlyLogin is why a Claude Code that logs in only through the user's
// settings cannot run a session here.
const claudeSettingsOnlyLogin = "Claude Code authentication exists only in user settings, which governed sessions disable; sign in through AI tools or add an Anthropic key in Providers."

// serverLoginDir is where the tool keeps the login it has for the engine's own user.
func serverLoginDir(driver string) (home, configDir string, err error) {
	if home, err = os.UserHomeDir(); err != nil {
		return "", "", err
	}
	facts, _ := driverfacts.Lookup(driver)
	return home, filepath.Join(home, facts.ConfigDir), nil
}

// isServerLoginDir reports the configuration home of that login, through links. Only
// paths are compared; no file under it is opened.
func isServerLoginDir(driver, dir string) bool {
	_, own, err := serverLoginDir(driver)
	if err != nil {
		return false
	}
	if resolved, err := filepath.EvalSymlinks(own); err == nil {
		own = resolved
	}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	return filepath.Clean(dir) == filepath.Clean(own)
}

func (m *Module) readStatusUnlogged(ctx context.Context, tenant model.TenantID, driver, accountRef string) (SignInStatus, error) {
	out := SignInStatus{Driver: driver, AccountRef: accountRef}
	program := m.program(driver)
	if program == "" && accountRef == "" {
		return out, nil
	}
	env, configDir, err := m.toolEnv(ctx, tenant, driver, accountRef)
	if err != nil {
		return out, err
	}
	if program == "" {
		return out, nil
	}
	out.Installed = true
	if accountRef != "" && isServerLoginDir(driver, configDir) {
		out.serverHome = configDir // A profile on it reads as its session would.
	}
	return m.readResolvedStatus(ctx, tenant, out, program, configDir, env)
}

func (m *Module) readResolvedStatus(ctx context.Context, tenant model.TenantID, out SignInStatus, program, configDir string, env []string) (SignInStatus, error) {
	driver := out.Driver
	if driver == "gemini-cli" {
		return geminiSignInStatus(out, configDir)
	}
	if driver == "antigravity" {
		st, err := inspectAntigravityHome(out, configDir, antigravityNamedHome(driver, out.AccountRef, envValue(env, "HOME")))
		if err != nil || st.Reason != "" {
			return st, err
		}
		return seeCredential(st, envValue(env, "HOME"), env), nil
	}
	if driver == "grok" {
		// Grok Build has no status command; its login is the session token file
		// `grok login` writes. Only its presence is checked: it is never opened.
		_, serr := os.Lstat(filepath.Join(configDir, "auth.json"))
		out.SignedIn = serr == nil
		if out.SignedIn {
			out.Method = "xAI account"
		}
		return out, nil
	}
	if driver == "github-copilot" {
		return copilotSignInStatus(out, configDir), nil
	}
	if st, ok := loginFileStatus(out, configDir, env); ok {
		return st, nil
	}
	st, err := m.readCachedStatus(ctx, tenant, out, program, configDir, env)
	if err != nil {
		return st, err
	}
	return seeCredential(st, envValue(env, "HOME"), env), nil
}

// loginFileStatus is the sign-in of a tool with no status command whose login is a file of
// its own: Kimi Code and Muse Code. Nothing runs and the file is never opened: only its
// presence is checked, so the tool's account is not known and a token the vendor revoked
// still reads as signed in until a session says otherwise. ok is false for any other tool.
func loginFileStatus(out SignInStatus, configDir string, env []string) (st SignInStatus, ok bool) {
	switch out.Driver {
	case "kimi-code":
		// Kimi Code has no status command that leaves its terminal UI alone; `kimi login`
		// keeps its token in KIMI_CODE_HOME/credentials/<name>.json.
		out.SignedIn = nonEmptyFileIn(filepath.Join(configDir, "credentials"), ".json")
		if out.SignedIn {
			out.Method = "Kimi account"
		}
	case "muse-code":
		// Muse Code keeps its login in auth.json under its configuration root
		// ($XDG_CONFIG_HOME/muse, else $HOME/.config/muse, its own documentation), beside
		// the data home XDG_DATA_HOME names.
		out.SignedIn = nonEmptyFile(credentialFile(out.Driver, envValue(env, "HOME"), env))
		if out.SignedIn {
			out.Method = "Meta account"
		}
	default:
		return out, false
	}
	return out, true
}

// nonEmptyFile reports whether path is a regular, non-empty file. It only stats it.
func nonEmptyFile(path string) bool {
	if path == "" || !filepath.IsAbs(path) {
		return false
	}
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}

// nonEmptyFileIn reports whether dir holds a regular, non-empty file whose name ends in
// suffix. It lists dir and stats its entries; it opens none.
func nonEmptyFileIn(dir, suffix string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), suffix) || !e.Type().IsRegular() {
			continue
		}
		if info, err := e.Info(); err == nil && info.Size() > 0 {
			return true
		}
	}
	return false
}

// copilotSignInStatus checks COPILOT_HOME for a non-empty OAuth device login file
// (hosts.json or apps.json) without spawning a process or exposing credential bytes.
// Non-auth preference files such as config.json and empty "{}" files are ignored.
func copilotSignInStatus(out SignInStatus, configDir string) SignInStatus {
	root, err := os.OpenRoot(configDir)
	if err != nil {
		return out
	}
	defer root.Close()
	for _, candidate := range []string{"hosts.json", "apps.json"} {
		info, serr := root.Lstat(candidate)
		if serr != nil || !info.Mode().IsRegular() || info.Size() <= 2 {
			continue
		}
		f, oerr := root.Open(candidate)
		if oerr != nil {
			continue
		}
		raw, rerr := io.ReadAll(io.LimitReader(f, 64<<10+1))
		_ = f.Close()
		if rerr != nil || len(raw) == 0 || len(raw) > 64<<10 {
			continue
		}
		var entries map[string]json.RawMessage
		if json.Unmarshal(raw, &entries) == nil && len(entries) > 0 {
			out.SignedIn, out.Method = true, "GitHub account"
			break
		}
	}
	return out
}

// readNativeStatus runs the tool's own status command, logging it when it fails or is slow.
// An answer it cannot recognize is an error, never "not signed in", for every reader.
func (m *Module) readNativeStatus(ctx context.Context, out SignInStatus, program, configDir string, env []string) (SignInStatus, error) {
	started := time.Now()
	st, err := m.runNativeStatus(ctx, out, program, configDir, env)
	logStatusRead("tool sign-in status process", out.Driver, started, err, st)
	if err != nil && ctx.Err() == nil && (errors.Is(err, context.DeadlineExceeded) || errors.Is(err, exec.ErrWaitDelay)) {
		// The tool did not answer in time (a slow start on a small or busy server): unknown,
		// still checking, never the tool's failure. The caller's own end is still an error.
		st, err = out, nil
		st.Checking = true
	}
	if err == nil && st.unrecognized {
		err = errSignInStatus
	}
	return st, err
}

var errSignInOutputLimit = errors.New("tool status output exceeded 64 KiB")

// boundedStatusOutput stops an untrusted status process from growing engine memory
// without bound. Returning the error also gives the child a broken pipe instead of
// letting it continue writing after the limit. With truncate set the excess is dropped and
// the child carries on: a listing keeps its first bytes, as before the bound existed.
type boundedStatusOutput struct {
	buf       bytes.Buffer
	remaining int
	exceeded  bool
	truncate  bool
}

func (w *boundedStatusOutput) Write(p []byte) (int, error) {
	if w.exceeded && !w.truncate {
		return 0, errSignInOutputLimit
	}
	if len(p) > w.remaining {
		n, _ := w.buf.Write(p[:w.remaining])
		w.remaining = 0
		w.exceeded = true
		if w.truncate {
			return len(p), nil
		}
		return n, errSignInOutputLimit
	}
	n, err := w.buf.Write(p)
	w.remaining -= n
	return n, err
}

// retainExitStderr keeps the diagnostic cmd.Output used to collect, but bounded.
func retainExitStderr(err error, stderr *boundedStatusOutput) {
	var exit *exec.ExitError
	if errors.As(err, &exit) && len(exit.Stderr) == 0 {
		exit.Stderr = stderr.buf.Bytes()
	}
}

func (m *Module) runNativeStatus(ctx context.Context, out SignInStatus, program, configDir string, env []string) (SignInStatus, error) {
	driver := out.Driver
	ctx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()
	version := m.release(ctx, driver, program)
	facts, ok := driverfacts.Lookup(driver)
	facts = facts.ForRelease(version)
	if !ok || len(facts.StatusArgs) == 0 {
		return out, errSignInStatus
	}
	args := facts.StatusArgs
	if driver == "claude" && out.serverHome != "" {
		// A governed session reads none of the user's settings (ConfigureClaudeHookPEP), so a
		// login only in them is one it cannot use: the tool answers for the same sources.
		args = append([]string{"--setting-sources", ""}, args...)
	}
	env = readEnv(driver, env)
	if driver == "opencode" {
		// A status read must not refresh the native model catalog.
		env = append(env, "OPENCODE_DISABLE_MODELS_FETCH=1")
	}
	cmd, release, err := m.command(ctx, driver, program, configDir, env, args...)
	if err != nil {
		if ctx.Err() != nil {
			// The time ended before the child was built. How many people this server has cannot be read
			// then, so the child is refused: that is no reason of the tool or the host.
			return out, ctx.Err()
		}
		return out, err
	}
	defer release()
	cmd.WaitDelay = toolOutputWait
	var raw []byte
	var runErr error
	bounded := &boundedStatusOutput{remaining: maxSignInOutput}
	cmd.Stdout = bounded
	stderr := &boundedStatusOutput{remaining: maxSignInOutput}
	cmd.Stderr = stderr
	if driver == "codex" || driver == "cursor" {
		// `codex login status` prints its answer on stderr (codex-cli 0.160), so
		// reading stdout alone reported every signed-in Codex as signed out. Cursor's
		// signed-out answer was seen as JSON on stdout and as an error line.
		cmd.Stderr = bounded
	}
	runErr = cmd.Run()
	retainExitStderr(runErr, stderr)
	raw = bounded.buf.Bytes()
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	if bounded.exceeded || stderr.exceeded {
		return out, &probeError{cmdLine(program, args...), errSignInOutputLimit}
	}
	if errors.Is(runErr, exec.ErrWaitDelay) {
		return out, runErr
	}
	if driver == "codex" {
		// The answer is a line of its own: codex-cli 0.166, confined with a home it may not
		// write, first warns on the same stream that it could not create its PATH aliases.
		for _, line := range strings.Split(ansiEscape.ReplaceAllString(string(raw), ""), "\n") {
			line = strings.TrimSpace(line)
			switch lower := strings.ToLower(line); {
			case strings.HasPrefix(lower, "not logged in"):
				return out, nil
			case strings.HasPrefix(lower, "logged in") && runErr == nil:
				out.SignedIn = true
				out.Method = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(line, "Logged in using"), "Logged in"))
				return out, nil
			case strings.HasPrefix(lower, "api key configured") && runErr == nil:
				// This line names the key, masked: only that it is a key is kept (codex-cli 0.166).
				out.SignedIn, out.Method = true, "API key"
				return out, nil
			}
		}
		out.unrecognized = true
		return out, nil
	}
	if driver == "cursor" {
		// The tool answers a signed-out login with exit status 0 (measured), so a command that
		// failed has not said anything about the login.
		if runErr != nil {
			return out, &probeError{cmdLine(program, args...), commandFailure(ctx, runErr)}
		}
		return cursorSignInStatus(out, raw), nil
	}
	if driver == "opencode" {
		if runErr != nil {
			return out, &probeError{cmdLine(program, args...), commandFailure(ctx, runErr)}
		}
		if driverfacts.AtLeast(version, driverfacts.OpenCode2) {
			return openCode2SignInStatus(out, raw), nil
		}
		// auth list prints provider + credential type, never the credential. A
		// file's mere presence (including an empty auth.json) is not a login, nor
		// is a key for a provider the sign-in does not offer.
		listed := map[string]bool{}
		for _, line := range strings.Split(ansiEscape.ReplaceAllString(string(raw), ""), "\n") {
			listed[strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "│●"))] = true
		}
		var methods []string
		for _, login := range openCodeLogins {
			if listed[login.line] {
				methods = append(methods, login.method)
			}
		}
		out.SignedIn, out.Method = len(methods) > 0, strings.Join(methods, ", ")
		return out, nil
	}
	var st struct {
		LoggedIn   bool   `json:"loggedIn"`
		AuthMethod string `json:"authMethod"`
		KeySource  string `json:"apiKeySource"`
		Email      string `json:"email"`
		Plan       string `json:"subscriptionType"`
	}
	if json.Unmarshal(raw, &st) != nil {
		out.unrecognized = true
		return out, nil
	}
	out.SignedIn = st.LoggedIn
	if st.LoggedIn {
		out.Method, out.Account, out.Plan = st.AuthMethod, st.Email, st.Plan
		if out.Plan == "" && st.KeySource == claudeConsoleKeySource {
			out.Plan = claudeConsolePlan
		}
	}
	return out, nil
}

// claudeConsoleKeySource is the apiKeySource by which `claude auth status --json` tells a
// Console login, for which the tool keeps a key of its own, from an API key somebody set:
// both are authMethod api_key, and neither has a plan (measured on 2.1.353). claudeConsolePlan
// is the plan such an account shows.
const (
	claudeConsoleKeySource = "/login managed key"
	claudeConsolePlan      = "console (pay by use)"
)

// keyPromptWait bounds how long a key method's login may run before the tool
// shows its key prompt: a prompt the engine does not recognize fails the sign-in
// with a reason instead of leaving it "starting" until it expires.
var keyPromptWait = time.Minute

// openCodeLogins are the `auth list` lines of the logins OpenCode's sign-in offers
// (provider name and credential type, measured on v1.18.34), OpenCode's own
// providers first, with the method a person reads.
var openCodeLogins = []struct{ id, line, method, integration string }{
	{"opencode", "OpenCode api", "OpenCode Zen", "opencode"}, {"opencode-go", "OpenCode Go api", "OpenCode Go", "opencode-go"},
	{"chatgpt-headless", "OpenAI oauth", "ChatGPT", "openai"},
}

// openCode2SignInStatus reads OpenCode 2's `auth list --format json`: an array of the
// integrations that hold a credential, each by id with its connections and their method
// ("key", "oauth"), never the credential ([] when none; measured on 2.2.0 and 2.4.5).
// A login counts when its integration lists a connection: any for OpenCode's own two, and
// for OpenAI only one that is not an API key, which is a key from Providers' kind, not the
// ChatGPT login. An answer that is not that array is not recognized, never "signed out".
func openCode2SignInStatus(out SignInStatus, raw []byte) SignInStatus {
	type connection struct {
		Method string `json:"method"`
	}
	var integrations []struct {
		ID          string       `json:"id"`
		Connections []connection `json:"connections"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(raw), &integrations); err != nil || integrations == nil {
		out.unrecognized = true
		return out
	}
	var methods []string
	for _, login := range openCodeLogins {
		counts := func(c connection) bool { return login.integration != "openai" || c.Method != "key" }
		for _, in := range integrations {
			if in.ID == login.integration && slices.ContainsFunc(in.Connections, counts) {
				methods = append(methods, login.method)
				break
			}
		}
	}
	out.SignedIn, out.Method = len(methods) > 0, strings.Join(methods, ", ")
	return out
}

// openCodeLoginFor is the status method an OpenCode sign-in with the login method
// id must leave listed (the default method for an empty id); empty for other tools.
func openCodeLoginFor(driver, id string) string {
	if driver != "opencode" {
		return ""
	}
	if id == "" {
		facts, _ := driverfacts.Lookup(driver)
		for _, m := range facts.LoginMethodList() {
			if m.Default {
				id = m.ID
			}
		}
	}
	for _, login := range openCodeLogins {
		if login.id == id {
			return login.method
		}
	}
	return id // a method without a known auth list line never counts as signed in
}

// errStatusChecking: the tool's status command did not answer within statusTimeout.
var errStatusChecking = errors.New("the tool's sign-in status did not answer in time")

// LocalLoginStatus reads a workstation's native login using its resolved
// configuration directories. Only the sign-in bit leaves the native status reader.
// Callers supply a sanitized environment, never provider keys or inherited secrets.
func LocalLoginStatus(ctx context.Context, engine *toolinstall.Engine, child ChildCommand, driver, program, configDir string, env []string) (bool, error) {
	if engine == nil || child == nil || !filepath.IsAbs(program) {
		return false, errors.New("local tool status requires an engine, confined child builder and absolute executable")
	}
	ctx, cancel := context.WithCancel(ctx)
	m := &Module{engine: engine, ctx: ctx, cancel: cancel, childCommand: wrapChildCommand(child), hostAdministrator: true}
	defer m.Close()
	if !filepath.IsAbs(configDir) || !filepath.IsAbs(envValue(env, "HOME")) {
		return false, errors.New("local tool login directories must be absolute")
	}
	if err := os.MkdirAll(configDir, 0700); err != nil {
		return false, err
	}
	st, err := m.readResolvedStatus(ctx, "", SignInStatus{Driver: driver, Installed: true}, program, configDir, env)
	if err == nil && st.Checking {
		return false, errStatusChecking // a check-in reports an unanswered status as unknown, as before
	}
	return st.SignedIn, err
}

// LoginStatus reports whether a driver's tool is installed on this node and, for
// a tool with its own login, whether the tenant's own login is signed in: the
// answer GET sign-in gives, for the sessions module's rule that picks a new
// session's profile.
// OpenCode reports its own provider keys and its ChatGPT OAuth credential through
// its native auth list.
func (m *Module) LoginStatus(ctx context.Context, tenant model.TenantID, driver string) (installed, signedIn bool, err error) {
	return m.LoginStatusForProfile(ctx, tenant, driver, "")
}

// LoginStatusForProfile reads the same native status in the selected profile's
// authorized home. Another profile's login cannot qualify this one.
func (m *Module) LoginStatusForProfile(ctx context.Context, tenant model.TenantID, driver, profileRef string) (installed, signedIn bool, err error) {
	if !validSignInDriver(driver) {
		return m.program(driver) != "", false, nil
	}
	st, err := m.readLoginStatus(ctx, tenant, driver, profileRef)
	// A status the tool did not answer in time never refuses a start: only an answer that
	// says signed out does. The session's tool then reads its own login as it starts.
	return st.Installed, st.SignedIn || st.Checking, err
}

// chooseSignInTool is the refusal for a driver that cannot sign in: it names the
// ones that can, from the driver facts.
func chooseSignInTool() string {
	return "Choose " + driverfacts.JoinList(driverfacts.SignInKeys(), "or") + "."
}

func validSignInDriver(driver string) bool {
	facts, _ := driverfacts.Lookup(driver)
	return facts.SignIn != ""
}

// ChildCommand builds a child with the paths it may write (rw) and read (ro);
// the composition confines it there like a session child, which also clears a
// root engine's capabilities. The program itself is readable.
type ChildCommand = toolinstall.ChildCommand

// TrackedChildCommand is ChildCommand returning an idempotent release function
// called on start error or after the child exits.
type TrackedChildCommand = toolinstall.TrackedChildCommand

func wrapChildCommand(f ChildCommand) TrackedChildCommand {
	if f == nil {
		return nil
	}
	return func(ctx context.Context, rw, ro []string, program string, args ...string) (*exec.Cmd, func(), error) {
		cmd, err := f(ctx, rw, ro, program, args...)
		return cmd, func() {}, err
	}
}

// SetChildCommand wires how every child this module starts is built: the tool's
// login, its status read, the provider probes, Ollama and the version probe of
// an install or a detection, which its engine runs. Without it they run
// unconfined, as the engine user.
func (m *Module) SetChildCommand(f ChildCommand) {
	m.mu.Lock()
	m.childCommand = wrapChildCommand(f)
	m.mu.Unlock()
	m.engine.SetChildCommand(f)
}

// SetTrackedChildCommand wires a tracked child builder whose release function
// is called on start error or once each child has exited.
func (m *Module) SetTrackedChildCommand(f TrackedChildCommand) {
	m.mu.Lock()
	m.childCommand = f
	m.mu.Unlock()
	m.engine.SetTrackedChildCommand(f)
}

// toolCommand builds an unconfined child when the composition wired no
// ChildCommand (tests substitute it).
var toolCommand = exec.CommandContext

// hostConfinement is how this module reads what the host can enforce; tests
// substitute it. The rule itself is toolinstall.RefuseUnconfinedUnsigned.
var hostConfinement = confine.Probe

// build is the composition's TrackedChildCommand, or an unconfined one when none is wired.
func (m *Module) build() TrackedChildCommand {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.childCommand != nil {
		return m.childCommand
	}
	return func(ctx context.Context, _, _ []string, program string, args ...string) (*exec.Cmd, func(), error) {
		return toolCommand(ctx, program, args...), func() {}, nil
	}
}

// command builds a child of a driver's tool with env, as for a session child: it
// may write the tool's configuration home, its login home unless that is the
// engine user's own home (granting it would let the tool write every project and
// key in it), and a private temporary directory (TMPDIR) that release removes once
// the child has exited. The login, the status read and the provider probes of an
// unsigned install go through the node-wide rule first: while this host cannot
// confine a child, they are refused rather than run.
//
// The child runs in a network of its own (toolChild): a session can write these homes, so what it
// left in the tool's configuration reaches nothing of this server from here either. A command an
// administrator runs on the host with their own rights (LocalLoginStatus) keeps the host's.
func (m *Module) command(ctx context.Context, driver, program, configDir string, env []string, args ...string) (*toolChild, func(), error) {
	cmd, release, err := m.confined(ctx, driver, program, configDir, env, args...)
	if err != nil {
		return nil, nil, err
	}
	child := &toolChild{Cmd: cmd}
	if m.hostAdministrator {
		return child, release, nil
	}
	if child.network, err = sessions.WallToolChild(ctx, toolReadWhat, cmd); err != nil {
		release()
		return nil, nil, err
	}
	return child, func() { child.network.Release(); release() }, nil
}

// toolReadWhat names these children where their network is refused or cannot be given.
const toolReadWhat = "a tool's login, sign-in check or probe"

// toolChild is a child of a driver's tool and the network of its own it runs in, if its host gives
// one (sessions.WallToolChild). Start and Run are the command's, and also wait for that network.
type toolChild struct {
	*exec.Cmd
	network *sessions.ToolChildNetwork
}

// Start starts the child and waits until its network stands; on an error no child is left running.
func (c *toolChild) Start() error {
	if err := c.Cmd.Start(); err != nil {
		return err
	}
	if err := c.network.Ready(); err != nil {
		if c.Cancel == nil || c.Cancel() != nil {
			_ = c.Process.Kill()
		}
		_ = c.Wait()
		return err
	}
	return nil
}

// Run is Start and Wait.
func (c *toolChild) Run() error {
	if err := c.Start(); err != nil {
		return err
	}
	return c.Wait()
}

// confined is command's child on this server's own network: the version check, which reads an
// empty home no session writes, runs so.
func (m *Module) confined(ctx context.Context, driver, program, configDir string, env []string, args ...string) (*exec.Cmd, func(), error) {
	if err := toolinstall.RefuseUnconfinedUnsigned(m.engine.VerificationLevels()[driver], driver, hostConfinement()); err != nil {
		return nil, nil, err
	}
	tmp, err := confine.ChildTempDir()
	if err != nil {
		return nil, nil, fmt.Errorf("the tool's temporary directory: %w", err)
	}
	release := func() { confine.RemoveChildTemp(tmp) }
	rw := []string{configDir, tmp}
	home := envValue(env, "HOME")
	if home != "" && !isEngineUserHome(home) {
		rw = append(rw, home)
	}
	if driver == "opencode" {
		// OpenCode keeps its login in its data home and writes its state and cache:
		// below the login home for an organization, in the engine user's home for its own.
		for name, dir := range map[string]string{"XDG_CONFIG_HOME": ".config", "XDG_DATA_HOME": ".local/share", "XDG_STATE_HOME": ".local/state", "XDG_CACHE_HOME": ".cache"} {
			if base := envValue(env, name); base != "" {
				rw = append(rw, filepath.Join(base, "opencode"))
			} else if home != "" {
				rw = append(rw, filepath.Join(home, dir, "opencode"))
			}
		}
		// Landlock can grant only existing paths. Prepare the tool's exact
		// directories before building the child, without granting their parents
		// or the engine user's whole home.
		for _, dir := range rw {
			if !filepath.IsAbs(dir) {
				release()
				return nil, nil, fmt.Errorf("the tool's directory %q is not an absolute path", dir)
			}
		}
		for _, dir := range rw {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				release()
				return nil, nil, fmt.Errorf("prepare the tool's directory: %w", err)
			}
		}
	}
	if m.root != "" {
		ctx = confine.WithManagedToolsRoot(ctx, m.root)
	}
	cmd, releaseCmd, err := m.build()(ctx, rw, nil, program, args...)
	if err != nil {
		release()
		return nil, nil, err
	}
	if releaseCmd != nil {
		prev := release
		release = func() { releaseCmd(); prev() }
	}
	cmd.Env = append(append([]string{}, env...), "TMPDIR="+tmp)
	// Run inside the organization's login home when it is not the engine user's
	// own home (for example /var/lib/olivares, olivares_var_lib_t). Default
	// server-home probes run in their private TMPDIR so tools that scan their
	// working directory (such as OpenCode standalone) never read the engine data
	// directory.
	if home != "" && !isEngineUserHome(home) {
		cmd.Dir = home
	} else {
		cmd.Dir = tmp
	}
	return cmd, release, nil
}

// isEngineUserHome reports the engine user's own home directory.
func isEngineUserHome(path string) bool {
	home, err := os.UserHomeDir()
	return err == nil && filepath.Clean(path) == filepath.Clean(home)
}

// handleSignInStatus reports the tool's native login status and the active flow
// for this selection, so a reloaded page can continue polling the same flow.
func (m *Module) handleSignInStatus(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	m.guard(false, func(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
		driver := r.URL.Query().Get("driver")
		if !validSignInDriver(driver) {
			fail(w, 400, "bad_request", chooseSignInTool())
			return
		}
		tenant, ok := tenantOf(r.URL.Query().Get("tenant_id"))
		if !ok {
			fail(w, 400, "bad_request", "Name the organization the login is for (tenant_id).")
			return
		}
		accountRef := r.URL.Query().Get("account_ref")
		if !m.refusePersonOwned(w, r, tenant, driver, accountRef) {
			return
		}
		st, err := m.readLoginStatus(r.Context(), tenant, driver, accountRef)
		if err != nil {
			loginHomeError(w, err)
			return
		}
		st.Pending = m.pendingSignIn(tenant, driver, accountRef, "")
		st.Methods = m.facts(r.Context(), driver, m.program(driver)).LoginMethodList()
		write(w, 200, m.withSignedInAt(r.Context(), tenant, accountRef, st))
	})(w, r, mc)
}

// handleSignInStart starts the tool's own login on this node (claude auth login,
// codex or grok login --device-auth) and returns its sign-in page link, plus the
// device code for Codex and Grok Build. A new start replaces a pending login of the same account (or of the default login); other accounts keep theirs. A login expires after 15 minutes. The optional method names one of the tool's official login methods; without it the default runs.
func (m *Module) handleSignInStart(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	m.guard(true, func(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
		var in struct {
			Driver     string `json:"driver"`
			TenantID   string `json:"tenant_id"`
			AccountRef string `json:"account_ref,omitempty"`
			// Method is one of the tool's login method ids; omitted, the default.
			Method      string `json:"method,omitempty"`
			GCPProject  string `json:"gcp_project,omitempty"`
			GCPLocation string `json:"gcp_location,omitempty"`
		}
		// The module's one strict decoder: unknown fields refused, one JSON value, 4 KiB.
		if !decode(w, r, &in) {
			return
		}
		if !validSignInDriver(in.Driver) {
			fail(w, 400, "bad_request", chooseSignInTool())
			return
		}
		facts := m.facts(r.Context(), in.Driver, m.program(in.Driver))
		args, known := facts.LoginArgsFor(in.Method)
		if !known {
			fail(w, 400, "bad_request", signInMethodRefusal(facts, in.Method))
			return
		}
		resolvedMethod, gcpProject, gcpLocation, optErr := validateAntigravitySignInOptions(in.Driver, in.Method, in.GCPProject, in.GCPLocation)
		if optErr != nil {
			fail(w, 400, "bad_request", optErr.Error())
			return
		}
		tenant, ok := tenantOf(in.TenantID)
		if !ok {
			fail(w, 400, "bad_request", "Name the organization the login is for (tenant_id).")
			return
		}
		m.startFlow(w, r, mc, signInTarget{
			tenant:      tenant,
			driver:      in.Driver,
			accountRef:  in.AccountRef,
			gcpProject:  gcpProject,
			gcpLocation: gcpLocation,
		}, resolvedMethod, args)
	})(w, r, mc)
}

// signInTarget is the login a sign-in flow is for: an organization's tool, one of its
// accounts, and the person whose own account that is (empty for an operator's login).
type signInTarget struct {
	tenant        model.TenantID
	driver        string
	accountRef    string
	owner         string
	sharedAccount bool
	gcpProject    string
	gcpLocation   string

	// stillAssigned, for a person's own login, says whether the tool is still theirs.
	stillAssigned func(context.Context) bool
}

// startFlow starts the tool's own login for target once the caller was admitted to it,
// audits it in mc's ledger and answers 202 with the flow once the tool printed its link.
func (m *Module) startFlow(w http.ResponseWriter, r *http.Request, mc api.ModuleContext, target signInTarget, method string, args []string) {
	tenant := target.tenant
	facts, _ := driverfacts.Lookup(target.driver)
	if m.readOnly {
		fail(w, 409, "read_only", "This server cannot sign a tool in.")
		return
	}
	program := m.program(target.driver)
	if program == "" {
		fail(w, 409, "tool_not_installed", "Install the tool first, then sign in.")
		return
	}
	// The operator's start: a person's own account answers where an unknown one would, at
	// the account's lookup, so every check before it answers both the same.
	if target.owner == "" && !m.refusePersonOwned(w, r, tenant, target.driver, target.accountRef) {
		return
	}
	if !m.admitOperatorSignIn(w, r, &target) {
		return
	}
	env, configDir, err := m.toolEnv(r.Context(), tenant, target.driver, target.accountRef)
	if err != nil {
		loginHomeError(w, err)
		return
	}
	if isServerLoginDir(target.driver, configDir) {
		// A session may run on the login the tool has for the engine's user; a sign-in
		// never runs over it.
		fail(w, 409, "account_login_refused", "This account is the login "+facts.Name+" already has on this server. Sign in without naming it to add one for this organization.")
		return
	}
	if target.driver == "gemini-cli" {
		if err := geminiSignInStartRefusal(configDir, envValue(env, "HOME")); err != nil {
			if errors.Is(err, errGeminiSavedGoogleLogin) {
				fail(w, 409, "account_login_refused", err.Error())
			} else {
				loginHomeError(w, err)
			}
			return
		}
	}
	if target.driver == "antigravity" {
		if method == "agent-platform" {
			// Before the settings are written: a check that does not pass changes nothing.
			if refusal := m.checkAntigravityVertex(r.Context(), target, configDir, envValue(env, "HOME")); refusal != nil {
				if refusal.refused {
					fail(w, 409, "account_login_refused", refusal.message)
				} else {
					fail(w, 503, "unavailable", refusal.message)
				}
				return
			}
		}
		if err := writeAntigravitySignInSettings(configDir, method, target.gcpProject, target.gcpLocation); err != nil {
			loginHomeError(w, err)
			return
		}
	}
	s, err := m.startSignIn(target, configDir, program, args, env, method)
	if err != nil {
		var mismatch *confine.ManagedLauncherMismatchError
		if errors.As(err, &mismatch) {
			fail(w, 503, "launcher_mismatch", mismatch.Error())
			return
		}
		if toolinstall.KindOf(err) == toolinstall.KindVerificationUnavailable { // the node-wide rule, with its own sentence
			installerError(w, err)
			return
		}
		var host *confine.HostLimitError
		if errors.As(err, &host) { // what this host is missing, in its fixed sentence
			fail(w, 503, "unavailable", "The tool's sign-in could not be started on this node: "+host.Error())
			return
		}
		fail(w, 503, "unavailable", "The tool's sign-in could not be started on this node.")
		return
	}
	// The account is read again now that the login is registered: a retire or claim that
	// committed after toolEnv read it, and stopped the account's logins before this one was
	// registered, is seen here, so one of the two always ends the login.
	if !m.accountTakesCode(w, r, s.ID, target, configDir) {
		m.cancelSignIn(s.ID)
		return
	}
	if target.stillAssigned != nil {
		m.wg.Add(1)
		go m.watchAssignment(s.ID, target.stillAssigned)
	}
	meta := map[string]any{"driver": target.driver, "tenant_id": tenant.String()}
	if target.accountRef != "" {
		meta["account_ref"] = target.accountRef
	}
	if method != "" {
		meta["method"] = method
	}
	if err := audit(r.Context(), mc, "signin.start", s.ID, meta); err != nil {
		m.cancelSignIn(s.ID)
		unavailable(w)
		return
	}
	write(w, 202, m.waitForLink(r.Context(), s.ID))
}

// handleSignInGet reads one login in progress: its state, link and device code.
func (m *Module) handleSignInGet(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	m.guard(false, func(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
		m.readFlow(w, model.ID(chi.URLParam(r, "id")), "")
	})(w, r, mc)
}

// readFlow answers one login in progress to whoever owner names: a person's own login to
// that person, an operator's to the system routes (owner ""). Any other flow reads as gone.
func (m *Module) readFlow(w http.ResponseWriter, id model.ID, owner string) {
	s, ok := m.signInViewFor(id, owner)
	if !ok {
		fail(w, 404, "not_found", "This sign-in is no longer running. Start it again.")
		return
	}
	write(w, 200, s)
}

// handleSignInCode hands the code shown on Claude's sign-in page, or the API key
// a needs_key login waits for, to the waiting login and answers once the tool says
// whether it is signed in. The code or key is never logged, stored or returned:
// the tool's own login reads it on stdin and keeps it where it keeps its logins.
func (m *Module) handleSignInCode(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	m.guard(true, func(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
		m.submitCode(w, r, model.ID(chi.URLParam(r, "id")), "")
	})(w, r, mc)
}

// submitCode hands a pasted code or key to the waiting login owner names (readFlow).
func (m *Module) submitCode(w http.ResponseWriter, r *http.Request, id model.ID, owner string) {
	var in struct {
		Code string `json:"code"`
	}
	if !decode(w, r, &in) {
		return
	}
	code := strings.TrimSpace(in.Code)
	if code == "" || len(code) > maxPastedCode || strings.ContainsAny(code, "\r\n") {
		fail(w, 400, "bad_request", "Paste the code the sign-in page shows, or the API key, on one line.")
		return
	}
	m.mu.Lock()
	s, ok := m.signIns[id]
	ok = ok && s.owner == owner
	var target signInTarget
	var configDir string
	if ok {
		target, configDir = signInTarget{tenant: s.tenant, driver: s.Driver, accountRef: s.AccountRef, owner: s.owner, sharedAccount: s.sharedAccount}, s.configDir
	}
	m.mu.Unlock()
	if !ok {
		fail(w, 404, "not_found", "This sign-in is no longer running. Start it again.")
		return
	}
	// The account is read again, outside the lock: a code reaches the tool only for an
	// account that still takes this login.
	if !m.accountTakesCode(w, r, id, target, configDir) {
		return
	}
	if target.driver == "antigravity" {
		m.submitAntigravityCode(w, r, id, owner, code)
		return
	}
	m.mu.Lock()
	s, ok = m.signIns[id]
	ok = ok && s.owner == owner
	var stdin io.WriteCloser
	end := "\n"
	if ok && (s.State == signInNeedCode || s.State == signInNeedKey) {
		if s.State == signInNeedKey {
			end = "\r" // OpenCode's key prompt takes the key at a carriage return, as a terminal's Enter sends
		}
		stdin = s.stdin
		s.State, s.Message = signInChecking, ""
	}
	m.mu.Unlock()
	if !ok {
		fail(w, 404, "not_found", "This sign-in is no longer running. Start it again.")
		return
	}
	if stdin == nil {
		fail(w, 409, "not_waiting", "This sign-in is not waiting for a code.")
		return
	}
	if _, err := io.WriteString(stdin, code+end); err != nil {
		m.finishSignIn(id, signInFailed, "The tool stopped before it read the code. Start the sign-in again.")
	}
	write(w, 202, m.waitForOutcome(r.Context(), id, 20*time.Second))
}

// accountTakesCode answers false after the refusal when the login's account no longer
// takes this login, when a code is pasted and again once a start registered the login: an operator's login on an account that became a person's own (it was
// claimed), or a login whose account the node no longer signs in (retired, disabled) or
// whose home moved. Such a login ends; a read that failed leaves it to be retried.
func (m *Module) accountTakesCode(w http.ResponseWriter, r *http.Request, id model.ID, target signInTarget, configDir string) bool {
	m.mu.Lock()
	owned, loginHome := m.personOwned, m.loginHome
	m.mu.Unlock()
	if target.owner == "" && target.accountRef != "" && owned != nil {
		is, err := owned(r.Context(), target.tenant, target.accountRef)
		if err != nil {
			fail(w, 503, "unavailable", "Whether this account is a person's own could not be read.")
			return false
		}
		if is {
			// For the operator it is now an account that does not exist: the login ends, and
			// the answer is the one a login whose account is gone gets.
			m.cancelSignIn(id)
			m.concealAccount(w, r, target.tenant, target.driver)
			return false
		}
	}
	if !m.admitOperatorSignIn(w, r, &target) {
		return false
	}
	if loginHome == nil {
		fail(w, 503, "unavailable", "This node has no place for the tools' own logins.")
		return false
	}
	_, dir, err := loginHome(r.Context(), target.tenant, target.driver, target.accountRef)
	if err != nil {
		var refusal interface{ HTTPStatusCode() int }
		if errors.As(err, &refusal) && refusal.HTTPStatusCode() >= 400 && refusal.HTTPStatusCode() < 500 {
			m.cancelSignIn(id)
		}
		loginHomeError(w, err)
		return false
	}
	if filepath.Clean(dir) != filepath.Clean(configDir) {
		m.cancelSignIn(id)
		fail(w, 409, "account_login_refused", "This account's login home changed since the sign-in started. Start it again.")
		return false
	}
	return true
}

// CancelAccountSignIns stops every login in progress for one account of one organization,
// whoever started it (sessions.AccountSignIn): the account was retired, disabled or
// claimed, so a login started before is no longer theirs to finish.
func (m *Module) CancelAccountSignIns(tenant model.TenantID, accountRef string) {
	if accountRef == "" {
		return
	}
	m.mu.Lock()
	var stop []context.CancelFunc
	for id, s := range m.signIns {
		if s.tenant == tenant && s.AccountRef == accountRef {
			stop = append(stop, s.cancel)
			delete(m.signIns, id)
		}
	}
	m.mu.Unlock()
	for _, cancel := range stop {
		cancel()
	}
}

// handleSignInCancel stops a login in progress: the tool's login process ends on
// this node and the pending login is forgotten.
func (m *Module) handleSignInCancel(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	m.guard(false, func(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
		// A person's own login is not the operator's to stop: it answers as an id that is gone.
		m.cancelSignInFor(model.ID(chi.URLParam(r, "id")), "")
		write(w, 200, map[string]any{"ok": true})
	})(w, r, mc)
}

// signInLineParts hands a line longer than maxSignInLine to the reader in parts
// instead of stopping it (bufio.ErrTooLong), and says so in the engine log once.
func signInLineParts(split bufio.SplitFunc, driver string) bufio.SplitFunc {
	logged := false
	return func(data []byte, atEOF bool) (int, []byte, error) {
		advance, token, err := split(data, atEOF)
		if advance == 0 && token == nil && err == nil && len(data) >= maxSignInLine {
			if !logged {
				logged = true
				slog.Warn("tool sign-in line read in parts", "driver", driver, "max_bytes", maxSignInLine)
			}
			return maxSignInLine, data[:maxSignInLine], nil
		}
		return advance, token, err
	}
}

// startSignIn starts the tool's login. A new start replaces a pending login in
// the same tenant, driver and configuration home; other accounts keep theirs.
func (m *Module) startSignIn(target signInTarget, configDir, program string, args, env []string, method string) (*SignIn, error) {
	tenant, driver, accountRef := target.tenant, target.driver, target.accountRef
	ctx, cancel := context.WithTimeout(m.ctx, signInTimeout)
	cmd, release, err := m.command(ctx, driver, program, configDir, env, args...)
	if err != nil {
		cancel()
		return nil, err
	}
	// Cancel and expiry kill the login; its output pipe must not keep Wait waiting.
	cmd.WaitDelay = 5 * time.Second
	configureSignInChildProcess(cmd.Cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		release()
		return nil, err
	}
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	if err := cmd.Start(); err != nil {
		cancel()
		release()
		return nil, err
	}
	childOwner := captureSignInCallbackOwner(cmd.Process.Pid)
	childOwner.network = cmd.network
	s := &SignIn{ID: model.NewID(), Driver: driver, AccountRef: accountRef, tenant: tenant, owner: target.owner, sharedAccount: target.sharedAccount, childOwner: childOwner, configDir: configDir, State: signInStarting, stdin: stdin, cancel: cancel, expires: time.Now().Add(signInTimeout), login: openCodeLoginFor(driver, method)}
	facts := m.facts(ctx, driver, program)
	s.keyPrompt, s.keyURL = facts.KeyPromptFor(method)
	m.mu.Lock()
	if m.signIns == nil {
		m.signIns = map[model.ID]*SignIn{}
	}
	for id, old := range m.signIns {
		if old.tenant == tenant && old.Driver == driver && old.configDir == configDir {
			old.cancel()
			delete(m.signIns, id)
		}
	}
	m.signIns[s.ID] = s
	m.mu.Unlock()
	if driver == "gemini-cli" {
		s.geminiStage = 1
		if _, err := io.WriteString(stdin, geminiSignInInitialize); err != nil {
			cancel()
			_ = pw.Close()
			_ = pr.Close()
			_ = cmd.Wait()
			release()
			m.cancelSignIn(s.ID)
			return nil, err
		}
	}
	if driver == "antigravity" {
		s.geminiStage = 1
		s.agyMethod = method
		s.agyNamedHome = antigravityNamedHome(driver, target.accountRef, envValue(env, "HOME"))
		if _, err := io.WriteString(stdin, antigravitySignInInitialize); err != nil {
			cancel()
			_ = pw.Close()
			_ = pr.Close()
			_ = cmd.Wait()
			release()
			m.cancelSignIn(s.ID)
			return nil, err
		}
	}

	if s.keyPrompt != "" {
		time.AfterFunc(keyPromptWait, func() {
			m.mu.Lock()
			defer m.mu.Unlock()
			if cur, ok := m.signIns[s.ID]; ok && cur.State == signInStarting {
				slog.Warn("tool sign-in failed", "driver", driver, "status", "no key prompt", "reason", signInReason(cur.lastLine, ""))
				m.finishLocked(cur, signInFailed, facts.Name+" did not ask for the API key within "+keyPromptWait.String()+". Start the sign-in again; if this repeats, update "+facts.Name+" or choose another sign-in method.")
			}
		})
	}
	m.wg.Add(2)
	read := make(chan struct{})
	go func() { // read the tool's output: the link, and Codex's one-time code
		defer m.wg.Done()
		defer close(read)
		// The whole output is read until the login ends: the link, the code or
		// the tool's refusal may come after any amount of other output.
		scanner := bufio.NewScanner(pr)
		scanner.Buffer(nil, maxSignInLine)
		split := bufio.ScanLines
		if driver == "gemini-cli" {
			split = geminiSignInSplit
		}
		scanner.Split(signInLineParts(split, driver))
		for scanner.Scan() {
			line := ansiEscape.ReplaceAllString(scanner.Text(), "")
			if driver == "gemini-cli" && m.geminiSignInResponse(s, line) {
				continue
			}
			if driver == "antigravity" && m.antigravitySignInResponse(s, line) {
				continue
			}
			m.mu.Lock()
			if cur, ok := m.signIns[s.ID]; ok {
				if (cur.URL == "" || driver == "gemini-cli") && !signInError.MatchString(line) {
					// A URL with userinfo is never the sign-in link: it is the
					// host proxy's, with its credential.
					if u := firstURL.FindString(line); u != "" && !hasUserInfo(u) {
						cleaned := strings.TrimRight(u, ".,)\"\\")
						switch driver {
						case "antigravity":
							if authURL, cbHost, cbPort, cbPath, cbState, ok := parseAntigravityAuthURL(cleaned); ok {
								cur.URL = authURL
								cur.agyCallbackHost = cbHost
								cur.agyCallbackPort = cbPort
								cur.agyCallbackPath = cbPath
								cur.agyExpectedState = cbState
								m.serveCallbackHere(ctx, cur)
							}
						case "gemini-cli":
							if geminiAuthorizationURL(u) {
								cur.URL = strings.TrimRight(u, ".,)")
							}
						case "cursor":
							if cursorLoginURL(strings.TrimRight(u, ".,)")) {
								cur.URL = strings.TrimRight(u, ".,)")
							}
						default:
							if link := strings.TrimRight(u, ".,)"); toolLoginLink(facts, link) {
								cur.URL = link
							}
						}
					}
				}
				if deviceSignIn(driver) && cur.UserCode == "" && cur.URL == "" && cur.earlyCode == "" {
					if m := labelledCode.FindStringSubmatch(line); m != nil && deviceCode.MatchString(m[1]) {
						cur.earlyCode = m[1]
					}
				}
				if deviceSignIn(driver) && cur.UserCode == "" && cur.URL != "" {
					cur.UserCode = userCodeIn(driver, line)
					if cur.UserCode == "" {
						cur.UserCode = cur.earlyCode
					}
				}
				prompted := cur.State == signInStarting && cur.keyPrompt == "" && cur.URL != "" && (pasteSignIn(driver) || linkSignIn(driver) || cur.UserCode != "")
				if prompted {
					cur.State = signInNeedCode
					if deviceSignIn(driver) || linkSignIn(driver) {
						cur.State = signInWaiting
					}
				}
				// A key method waits at the tool's own key prompt, with or without a link.
				if cur.State == signInStarting && cur.keyPrompt != "" && strings.Contains(line, cur.keyPrompt) {
					prompted, cur.State = true, signInNeedKey
					if cur.URL == "" {
						cur.URL = cur.keyURL
					}
				}
				// The reason is the last line after the prompt that relays the link
				// and the code, without the prompt that waits for the person: a tool
				// that waits again has left any earlier error behind. A URL in an
				// error printed before the prompt does not end that error.
				if prompted {
					cur.lastLine = ""
				} else if driver != "gemini-cli" && strings.TrimSpace(line) != "" {
					cur.lastLine = strings.TrimSpace(signInPrompt.ReplaceAllString(line, ""))
				}
				if driver == "gemini-cli" && cur.State == signInChecking && strings.Contains(line, "Enter the authorization code:") {
					cur.State, cur.Message = signInNeedCode, "That code was not accepted. Paste the newest code from the sign-in page."
				}
				if driver == "claude" && cur.State == signInChecking && strings.Contains(strings.ToLower(line), "invalid") {
					cur.State, cur.Message = signInNeedCode, "That code was not accepted. Paste the newest code from the sign-in page."
				}
			}
			m.mu.Unlock()
		}
		_, _ = io.Copy(io.Discard, pr)
	}()
	go func() { // the login ends: confirm with the tool itself
		defer m.wg.Done()
		err := cmd.Wait()
		release()
		_ = pw.Close()
		<-read // the last line is read before the outcome is told
		// Even a failed or canceled native login may have changed its credentials.
		m.mu.Lock()
		for key := range m.statusReads {
			if key.tenant == tenant && key.driver == driver && key.accountRef == accountRef {
				delete(m.statusReads, key)
			}
		}
		m.mu.Unlock()
		m.forgetProviders(driver)
		if driver == "gemini-cli" || driver == "antigravity" {
			if view, ok := m.signInView(s.ID); ok && view.State == signInDone {
				m.mu.Lock()
				signedIn := m.signedIn
				m.mu.Unlock()
				if signedIn != nil {
					signedIn(tenant)
				}
				m.tellAccountSignedIn(tenant, accountRef)
				return
			}
		}
		if err == nil && driver != "gemini-cli" && driver != "antigravity" {
			// A tool that lists several logins signs in only with the one this
			// sign-in started: a key login that stored no key is not signed in
			// because the home holds another login.
			st, serr := m.readStatus(m.ctx, tenant, driver, accountRef)
			if driver == "cursor" && serr != nil {
				m.finishSignIn(s.ID, signInFailed, "The tool's sign-in status could not be read after the login ended. Start it again or update Cursor CLI.")
				return
			}
			listed := serr == nil && st.SignedIn
			if listed && s.login != "" && !slices.Contains(strings.Split(st.Method, ", "), s.login) {
				slog.Warn("tool sign-in failed", "driver", driver, "status", "exit status 0", "want", s.login, "listed", st.Method)
				m.finishSignIn(s.ID, signInFailed, "The tool ended without storing the "+s.login+" login. Check the key and start the sign-in again.")
				return
			}
			if listed {
				m.finishSignIn(s.ID, signInDone, "")
				m.mu.Lock()
				signedIn := m.signedIn
				m.mu.Unlock()
				if signedIn != nil {
					signedIn(tenant)
				}
				m.tellAccountSignedIn(tenant, accountRef)
				return
			}
		}
		switch ctx.Err() {
		case context.DeadlineExceeded:
			m.finishSignIn(s.ID, signInFailed, "The sign-in expired after 15 minutes. Start it again.")
			return
		case context.Canceled: // stopped here (cancel, a new start, shutdown): no tool reason
			m.finishSignIn(s.ID, signInFailed, "The sign-in did not complete. Start it again.")
			return
		}
		m.mu.Lock()
		lastLine, userCode := s.lastLine, s.UserCode
		m.mu.Unlock()
		m.finishSignIn(s.ID, signInFailed, signInFailure(driver, err, lastLine, userCode))
	}()
	return s, nil
}

// accessRecheck is how often a person's own login in progress asks whether its tool is
// still assigned to them.
var accessRecheck = 2 * time.Second

// watchAssignment ends a person's own login once its tool is withdrawn from them:
// a device or link login completes with no further request of theirs, so no refusal of a
// request would stop it. A failed read is asked again; the login's end stops the watch.
func (m *Module) watchAssignment(id model.ID, stillAssigned func(context.Context) bool) {
	defer m.wg.Done()
	tick := time.NewTicker(accessRecheck)
	defer tick.Stop()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-tick.C:
		}
		if s, ok := m.signInView(id); !ok || s.State == signInDone || s.State == signInFailed {
			return
		}
		ctx, cancel := context.WithTimeout(m.ctx, accessRecheck)
		still := stillAssigned(ctx)
		cancel()
		if !still {
			m.finishSignIn(id, signInFailed, "This tool is no longer assigned to you, so its sign-in was stopped.")
			return
		}
	}
}

func (m *Module) finishSignIn(id model.ID, state, msg string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.signIns[id]; ok {
		m.finishLocked(s, state, msg)
	}
}

// finishLocked ends a sign-in that has not ended yet; the caller holds m.mu.
func (m *Module) finishLocked(s *SignIn, state, msg string) {
	if s.State != signInDone && s.State != signInFailed {
		s.State, s.Message = state, msg
		_ = s.stdin.Close()
		s.cancel()
		if state == signInDone {
			// A new login: the tool's verified release is checked in full again.
			m.engine.ForgetVerified(s.Driver)
		}
	}
}

func (m *Module) cancelSignIn(id model.ID) {
	m.mu.Lock()
	s, ok := m.signIns[id]
	if ok {
		delete(m.signIns, id)
	}
	m.mu.Unlock()
	if ok {
		s.cancel()
	}
}

// cancelSignInFor stops a login only for whoever owner names (readFlow).
func (m *Module) cancelSignInFor(id model.ID, owner string) {
	m.mu.Lock()
	s, ok := m.signIns[id]
	ok = ok && s.owner == owner
	m.mu.Unlock()
	if ok {
		m.cancelSignIn(id)
	}
}

// signInViewFor is signInView for whoever owner names (readFlow).
func (m *Module) signInViewFor(id model.ID, owner string) (SignIn, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.signIns[id]
	if !ok || s.owner != owner {
		return SignIn{}, false
	}
	return publicSignIn(s), true
}

func (m *Module) signInView(id model.ID) (SignIn, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.signIns[id]
	if !ok {
		return SignIn{}, false
	}
	return publicSignIn(s), true
}

// pendingSignIn returns a detached public view from the node's live registry, of a login
// owner started (readFlow).
// A completed, failed, canceled or expired flow cannot be resumed.
func (m *Module) pendingSignIn(tenant model.TenantID, driver, accountRef, owner string) *SignIn {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.signIns {
		if s.tenant != tenant || s.Driver != driver || s.AccountRef != accountRef || s.owner != owner || !s.expires.After(time.Now()) {
			continue
		}
		switch s.State {
		case signInStarting, signInNeedCode, signInNeedKey, signInWaiting, signInChecking:
			view := publicSignIn(s)
			return &view
		}
	}
	return nil
}

// Callers hold m.mu while taking this view; no process handle or home is shared.
func publicSignIn(s *SignIn) SignIn {
	return SignIn{ID: s.ID, Driver: s.Driver, AccountRef: s.AccountRef, State: s.State, URL: s.URL, UserCode: s.UserCode, Message: s.Message}
}

// waitForLink returns once the tool printed its link (or ended), within 10 s.
func (m *Module) waitForLink(ctx context.Context, id model.ID) SignIn {
	return m.waitUntil(ctx, id, 10*time.Second, func(s SignIn) bool { return s.State != signInStarting })
}

// waitForOutcome returns once a pasted code was accepted or refused.
func (m *Module) waitForOutcome(ctx context.Context, id model.ID, limit time.Duration) SignIn {
	return m.waitUntil(ctx, id, limit, func(s SignIn) bool { return s.State != signInChecking })
}

func (m *Module) waitUntil(ctx context.Context, id model.ID, limit time.Duration, done func(SignIn) bool) SignIn {
	deadline := time.Now().Add(limit)
	for {
		s, ok := m.signInView(id)
		if !ok || done(s) || time.Now().After(deadline) {
			return s
		}
		select {
		case <-ctx.Done():
			return s
		case <-time.After(100 * time.Millisecond):
		}
	}
}
