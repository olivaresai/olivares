// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package driverfacts declares the tool metadata shared by installation, host
// observation, sign-in, profile selection and session launch. It performs no I/O.
// Protocol implementations and credential values do not belong in this table.
package driverfacts

import (
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

const (
	ClaudeConfigHomeEnv      = "CLAUDE_CONFIG_DIR"
	CodexConfigHomeEnv       = "CODEX_HOME"
	GrokConfigHomeEnv        = "GROK_HOME"
	OpenCodeConfigHomeEnv    = "OPENCODE_CONFIG_DIR"
	GeminiConfigHomeEnv      = "GEMINI_CLI_HOME"
	CursorConfigHomeEnv      = "CURSOR_CONFIG_DIR"
	AntigravityConfigHomeEnv = "GEMINI_HOME"
	ClaudeRuntimeBinEnv      = "OLIVARES_SESSION_RUNTIME_CLAUDE_BIN"
	CodexRuntimeBinEnv       = "OLIVARES_SESSION_RUNTIME_CODEX_BIN"
	GrokRuntimeBinEnv        = "OLIVARES_SESSION_RUNTIME_GROK_BIN"
	OpenCodeRuntimeBinEnv    = "OLIVARES_SESSION_RUNTIME_OPENCODE_BIN"
	GeminiRuntimeBinEnv      = "OLIVARES_SESSION_RUNTIME_GEMINI_BIN"
	CursorRuntimeBinEnv      = "OLIVARES_SESSION_RUNTIME_CURSOR_BIN"
	AntigravityRuntimeBinEnv = "OLIVARES_SESSION_RUNTIME_ANTIGRAVITY_BIN"

	InstallManifest = "signed-manifest"
	InstallPackage  = "origin-package"
	InstallRelease  = "release-archive"
	// InstallOriginTarball: the vendor publishes a tarball on its own origin and no
	// checksum or signature (Cursor CLI); the install is origin-verified only.
	InstallOriginTarball = "origin-tarball"
	// InstallRegistry: the agent's build in the official ACP Registry, the archive and SHA-256
	// that this build's snapshot of the registry records (Registry, acp_registry.json).
	InstallRegistry = "acp-registry"
	SignInPaste     = "paste-code"
	SignInDevice    = "device-code"
	// SignInLink: the tool prints one link, the person approves in a browser, and the tool
	// ends on its own; there is no code to type or to paste back (Cursor CLI).
	SignInLink = "link"

	// Egress describes the endpoint a binding can configure, not an OS network
	// boundary. Native confinement and protocol enforcement remain launch work.
	EgressConfigured = "configured-endpoint"
	EgressVendor     = "vendor-default-only"
	// EgressLocal: the endpoint may be configured, but only as plain http at a loopback or
	// private-network address (a model server on this network, LocalHTTPEndpoint).
	EgressLocal = "local-endpoint-only"

	// AntigravityGoogleCredentialsFile is where an account keeps the Google Cloud Application
	// Default Credentials of Antigravity's Vertex AI method, under its GEMINI_HOME: the sign-in
	// checks that file and the session is pointed at it.
	AntigravityGoogleCredentialsFile = "antigravity-acp/application_default_credentials.json"
)

// LocalHost is the one host rule for a plain-http endpoint: localhost, a loopback
// address, or a private-network address (RFC 1918 / fc00::/7). A public host fails here,
// never by accident of a parse that accepted something else.
func LocalHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && (ip.IsLoopback() || ip.IsPrivate())
}

// LocalHTTPEndpoint reports whether baseURL is plain http at a local host, without
// credentials, query or fragment.
func LocalHTTPEndpoint(baseURL string) bool {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	return err == nil && u.Scheme == "http" && u.User == nil && u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" && u.Opaque == "" && LocalHost(u.Hostname())
}

// ProxyEnv and TrustEnv are the standard variables the tools read, in either
// case, to reach their vendor from this host: the HTTP(S) proxy, and the CA
// bundles of the TLS stacks they use. The engine's own environment is their one
// source. A tool's sign-in is given them; the egress bridge of a network of its own
// (a session's, a sign-in's) replaces the proxy with its own and goes out through that one.
var (
	ProxyEnv = []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY"}
	TrustEnv = []string{"NODE_EXTRA_CA_CERTS", "SSL_CERT_FILE", "REQUESTS_CA_BUNDLE", "CURL_CA_BUNDLE"}
)

// NetworkEnv reports which of the two families a variable name is in.
func NetworkEnv(name string) (proxy, trust bool) {
	name = strings.ToUpper(name)
	return slices.Contains(ProxyEnv, name), slices.Contains(TrustEnv, name)
}

// LoginMethod is one official way to sign a tool in: the arguments of the tool's
// own login command, with the id a client names it by and a label for a person.
// KeyPrompt, when set, is the line on which the tool's own login waits for an API
// key the person types: the engine hands it to the tool's stdin and never keeps
// it. KeyURL is the vendor's page that issues that key.
type LoginMethod struct {
	ID, Label         string
	Args              []string
	KeyPrompt, KeyURL string
	Default           bool
}

// LoginMethodInfo is what a client sees of a method. Default marks the one
// LoginArgs runs, which is what a start without a method id does; Key, a method
// whose login waits for an API key (the sign-in reaches needs_key).
type LoginMethodInfo struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Default bool   `json:"default,omitempty"`
	Key     bool   `json:"key,omitempty"`
}

type Binding struct {
	Kind   string
	Egress string
}

// ReleaseForms are a tool's login, status and login-method forms from its release From
// on (Facts.Later). Each list replaces the facts' own whole.
type ReleaseForms struct {
	From                  string
	LoginArgs, StatusArgs []string
	LoginMethods          []LoginMethod
}

// VendorInstall is what a vendor's own installer leaves in a home and how the tool then
// updates itself. Root is the directory only that installer creates: an executable whose
// real path is under it is the vendor's to update, with the tool's own UpdateArgs. Every
// path is relative to the home.
type VendorInstall struct {
	Root       string
	UpdateArgs []string
	// Writes are the directories the update changes.
	Writes []string
	// EmptyConfigHome: the update keeps nothing in the configuration home, so it gets an
	// empty one instead of the engine user's.
	EmptyConfigHome bool
	// Below, when set, is the first release whose update command this table does not know.
	Below string
}

// Facts describes built-in capabilities, not installation or login readiness.
// Empty Installer and SignIn mean those operations are unsupported; Session
// means a session adapter exists, not that it is registered on this node.
type Facts struct {
	Key, Name, Program string
	// Vendor is the company behind the tool, in the provider kind's word where the
	// vendor has a kind (anthropic, openai, xai, gemini, ollama): a provider record of
	// that kind wears the vendor's color.
	Vendor string
	// Monogram (one or two capitals) and Color (#RRGGBB) are the tool's one mark in
	// the console and the CLI: white letters on the color, the name always beside it.
	// The console draws the vendor's own mark instead where it has one
	// (web/src/components/ui/vendor-marks.ts), in this color unless the mark is black.
	// A test holds every color to 3:1 on both console themes.
	Monogram, Color string
	// Alias is the word generated account names start from (`gemini`,
	// `gemini-b`). Empty means the Key, as for every tool whose key is its name.
	Alias                                   string
	ConfigDir, ConfigHomeEnv, RuntimeBinEnv string
	// SkillsDir is the documented native discovery folder relative to HOME.
	// Empty means no documented folder; configuration homes remain separate.
	SkillsDir                           string
	Installer, SignIn                   string
	Session                             bool
	LoginArgs, StatusArgs, AuthFailures []string
	// LoginMethods are the official login methods the engine can relay, when a tool
	// offers more than one. LoginArgs stays the default: a start without a method id
	// runs it, so a tool that lists none is signed in exactly as before.
	LoginMethods []LoginMethod
	// LoginHosts are the hosts the tool's own login names in the link it prints
	// (and the page that issues an API key): a client shows a sign-in link only
	// on one of them. Host names only, lower case, matched whole by LoginHost.
	LoginHosts                             []string
	OwnKind, KeyPhrase, BindingDescription string
	Bindings                               []Binding
	// ResponsesOnly: the tool talks to its endpoint in the OpenAI Responses API and in
	// no other (Codex). A preset whose vendor does not serve it cannot be bound to it.
	ResponsesOnly bool
	// EnvPrefixes are the tool's own credential and routing variable families. A
	// session child gets them only from that tool's governed launch values: never
	// inherited from the engine, never from a launch gate.
	EnvPrefixes []string
	// EgressMeasured: the tool completes record-bound turns with network access
	// to its record's endpoint only, measured behind the session proxy. Only then
	// is that boundary enforced; a session of another tool is held to no host, in a
	// network of its own that never reaches this server's.
	EgressMeasured bool
	// SessionHosts are the https origins a session on the tool's own sign-in reaches,
	// its API first: a session of a tool that lists them is held to them, beside its
	// folder's approved remotes, its profile's declared hosts and what a person
	// approves for it; any other host is refused, told in the session and, when it is
	// supervised, asked (modules/sessions child_launch.go). Empty: the session is held
	// to no host, in a network of its own that never reaches this server's.
	// ponytail: the lists are the vendors' documented destinations, not measured on a
	// signed-in turn behind the proxy; a host a vendor adds is refused and asked, not
	// silently reached. Upgrade trigger: the first signed-in run that is asked for one.
	SessionHosts []string
	// NoPATHFallback: the program name is too generic to resolve by name (`agent`), so the
	// tool runs only from a managed install or an executable the administrator pinned.
	NoPATHFallback bool
	// DatedReleases: the tool numbers its releases by date and commit, YYYY.MM.DD-<commit>
	// (Cursor CLI, 2026.10.22-27dcf5f). SupportedFrom is then a date, compared as a date with
	// the commit left out, and there is no SupportedBelow: a release's date says nothing of a
	// change that breaks the protocol, so only a release older than the floor is outside.
	DatedReleases bool
	// SupportedFrom and SupportedBelow bound the tool versions this engine release is
	// known to work with: from the first, inclusive, up to the second, exclusive. Empty
	// means no claim. A tool that numbers its releases by date (DatedReleases) has a floor
	// only. Compatibility reads them.
	// ponytail: the floor is the oldest release the engine's own measurements record and
	// the ceiling is the next major, not a tested ceiling; upgrade trigger: a vendor release
	// that breaks the protocol, which sets the ceiling below it.
	SupportedFrom, SupportedBelow string
	// SupportedNewest is the newest release inside that range this engine release installs
	// when the vendor's latest is at or above SupportedBelow (AboveRange): the installer reads
	// it by its exact tag instead of the latest. Empty: latest is installed as the vendor names
	// it. OpenCode names the release its 2.x forms were qualified on, so a 3.0 that this
	// release does not know installs that one.
	SupportedNewest string
	// Later are the command forms a tool's later releases take in place of LoginArgs,
	// StatusArgs and LoginMethods above, oldest first: a release from a form's From on
	// runs that form's (ForRelease). OpenCode 2 changed its command line under the same
	// program name, so the engine reads which release it runs before it builds one.
	Later []ReleaseForms
	// VendorInstall is empty for a tool whose vendor's installer leaves no directory of its
	// own, or has no update command: that installation is not updated from here.
	VendorInstall VendorInstall
	// Registry is the agent's id in the official ACP Registry when that entry is the tool's
	// install source (InstallRegistry): its archive, digest and command are the entry's in
	// this build's snapshot (Registry, registry.go), and Program is that command's name.
	Registry string
	// ACP is how the one generic ACP driver runs a registry agent that has sessions
	// (Registry set and Session true): the agent's own words for the choices a launch makes.
	ACP ACPAgent
	// NotOffered, when set, says in one sentence why this release offers the tool no more:
	// it is not installed anew, not listed where it is not installed, and not offered for a
	// new account or session. An install a server already has stays listed, runs, updates
	// and can be removed. Every list of tools (readiness, the tools read, `olivares tool`,
	// the console) reads it here.
	NotOffered string
}

// ACPAgent holds what differs between ACP Registry agents for the generic ACP driver
// (modules/sessions driver_acp.go). Everything else is the protocol's.
type ACPAgent struct {
	// AskMode is the mode a launch selects for every preset: the agent asks before each
	// tool it runs, and the session's policy answers. Required: an agent's own default
	// can approve without asking (Mistral Vibe 3.1.1 starts in accept-edits), so a launch
	// always names the mode, and an agent that does not offer it is refused.
	AskMode string
	// ReadOnlyMode, when the agent has one, is the mode of the read-only preset. Empty:
	// read-only runs AskMode, and the session folder is read-only to the operating system.
	ReadOnlyMode string
	// KeyAuthMethod, when set, is the ACP authenticate methodId selected when a session
	// runs under a server-held provider key (managed_injection).
	KeyAuthMethod string
	// CarriesModel and CarriesEffort report whether the agent accepts model and
	// thought_level selections over session/set_config_option (or session/set_model).
	CarriesModel  bool
	CarriesEffort bool
	// ForceFileStorageEnv, when set, names the environment variable set to "1" so the
	// agent keeps credentials in its per-profile file store instead of the host keyring.
	ForceFileStorageEnv string
	// NoRelaunchEnv, when set, names the environment variable set to "true" so the agent
	// runs in the process the engine started instead of re-executing its runtime (Qwen Code
	// 0.28.4 relaunches Node.js with a larger heap unless QWEN_CODE_NO_RELAUNCH is set, and
	// the operating system's confinement refuses a tool running its own program again).
	NoRelaunchEnv string
	// OffOptions are config options a launch sets to "off" whenever the agent offers them:
	// switches that would approve without asking whatever the mode (GitHub Copilot's
	// allow_all, which its own settings can turn on). An offered one without "off" refuses the
	// launch.
	OffOptions []string
	// SessionMCP: the agent answered initialize with mcpCapabilities.http (measured), so the
	// session's governed MCP server travels in its ACP session setup, as Antigravity's does.
	SessionMCP bool
}

// openCodeHeadlessLogin is OpenCode's default login: its built-in ChatGPT device
// method, picked by the label the tool prints.
var openCodeHeadlessLogin = []string{"auth", "login", "--provider", "openai", "--method", "ChatGPT Pro/Plus (headless)"}

// openCodeKeyPrompt is the line OpenCode's own login prints when it waits for a
// provider's API key (measured on v1.18.34 for --provider opencode and opencode-go).
const openCodeKeyPrompt = "Enter your API key"

// OpenCode2 is the first release of OpenCode's second command line. Measured on 2.2.0 (its
// first release on GitHub), 2.3.2 and 2.4.5: `auth login` takes the integration as its
// argument and a method id (`--provider` is refused), a key method needs an interactive
// terminal, which a relayed login does not have, and every command but `acp` and `--version`
// talks to a shared background service it starts and leaves running (`opencode serve
// --service`, parent pid 1) unless it is given --standalone, which runs a private server
// for that command alone. So a read or a login of the engine always passes --standalone.
const OpenCode2 = "2.0.0"

// openCode2Login is OpenCode 2's ChatGPT device login (method ids measured on 2.2.0 and
// 2.4.5: chatgpt-token-sharing, chatgpt-browser, chatgpt-headless, key). It prints "Enter
// code:" and then https://auth.openai.com/codex/device, and stops when its stdin closes.
var openCode2Login = []string{"auth", "login", "openai", "--method", "chatgpt-headless", "--standalone"}

var rows = []Facts{
	{
		Key: "claude", Name: "Claude Code", Program: "claude", Session: true,
		Vendor: "anthropic", Monogram: "CC", Color: "#CA7152",
		SkillsDir:   ".claude/skills",
		EnvPrefixes: []string{"ANTHROPIC_", "CLAUDE_CODE_"},
		ConfigDir:   ".claude", ConfigHomeEnv: ClaudeConfigHomeEnv, RuntimeBinEnv: ClaudeRuntimeBinEnv,
		Installer: InstallManifest, SignIn: SignInPaste,
		LoginArgs: []string{"auth", "login", "--claudeai"}, StatusArgs: []string{"auth", "status", "--json"},
		// claude.com: https://claude.com/cai/oauth/authorize, printed by Claude Code
		// 2.1.316. 2.1.353 prints https://claude.ai/oauth/authorize for a subscription and
		// https://platform.claude.com/oauth/authorize for a Console account.
		LoginHosts: []string{"claude.com", "claude.ai", "platform.claude.com"},
		// Both logins of `claude auth login --help` (2.1.353): the same link and pasted code.
		// The subscription is the tool's own default and stays the engine's.
		LoginMethods: []LoginMethod{
			{ID: "claudeai", Label: "Claude subscription", Args: []string{"auth", "login", "--claudeai"}},
			{ID: "console", Label: "Anthropic Console (pay by use)", Args: []string{"auth", "login", "--console"}},
		},
		AuthFailures: []string{"not logged in", "please run /login", "invalid api key", "oauth token has expired", "authentication_error"},
		OwnKind:      "anthropic", KeyPhrase: "an Anthropic key",
		BindingDescription: "Claude Code runs only on an Anthropic key",
		Bindings:           []Binding{{"anthropic", EgressConfigured}},
		EgressMeasured:     true,
		// code.claude.com/docs/en/network-config (read 2026-11-13): the API, and the
		// account sign-in and token refresh of claude.ai and Console accounts.
		SessionHosts: []string{"https://api.anthropic.com", "https://claude.ai", "https://platform.claude.com"},
		VendorInstall: VendorInstall{Root: ".local/share/claude/versions", UpdateArgs: []string{"update"}, EmptyConfigHome: true,
			Writes: []string{".local/share/claude", ".local/state/claude", ".cache/claude", ".local/bin"}},
		SupportedFrom: "2.1.275", SupportedBelow: "3.0.0",
	},
	{
		Key: "codex", Name: "Codex", Program: "codex", Session: true,
		Vendor: "openai", Monogram: "CX", Color: "#129C6E",
		SkillsDir:   ".agents/skills",
		EnvPrefixes: []string{"CODEX_", "OPENAI_"},
		ConfigDir:   ".codex", ConfigHomeEnv: CodexConfigHomeEnv, RuntimeBinEnv: CodexRuntimeBinEnv,
		Installer: InstallRelease, SignIn: SignInDevice,
		LoginArgs: []string{"login", "--device-auth"}, StatusArgs: []string{"login", "status"},
		// https://auth.openai.com/codex/device, printed by Codex 0.166.0.
		LoginHosts:   []string{"auth.openai.com"},
		AuthFailures: []string{"not logged in", "codex login", "please log in", "unauthorized"},
		OwnKind:      "openai", KeyPhrase: "an OpenAI key",
		BindingDescription: "Codex runs only on an OpenAI key, an OpenAI-compatible endpoint or a local model (Ollama)",
		Bindings:           []Binding{{"openai", EgressConfigured}, {"openai_compatible", EgressConfigured}, {"ollama", EgressConfigured}},
		ResponsesOnly:      true,
		EgressMeasured:     true,
		// A ChatGPT sign-in samples at chatgpt.com (OpenAI's network recommendations,
		// read 2026-11-13) and refreshes its token at auth.openai.com, as OpenCode's
		// ChatGPT login was measured to; an API key sign-in calls api.openai.com.
		SessionHosts: []string{"https://chatgpt.com", "https://auth.openai.com", "https://api.openai.com"},
		VendorInstall: VendorInstall{Root: ".codex/packages/standalone", UpdateArgs: []string{"update"},
			Writes: []string{".codex", ".local/bin"}},
		SupportedFrom: "0.162.1", SupportedBelow: "1.0.0",
	},
	{
		Key: "grok", Name: "Grok Build", Program: "grok", Session: true,
		Vendor: "xai", Monogram: "GB", Color: "#888892",
		SkillsDir:   ".agents/skills",
		EnvPrefixes: []string{"GROK_", "XAI_"},
		ConfigDir:   ".grok", ConfigHomeEnv: GrokConfigHomeEnv, RuntimeBinEnv: GrokRuntimeBinEnv,
		Installer: InstallPackage, SignIn: SignInDevice,
		LoginArgs: []string{"login", "--device-auth"},
		// https://accounts.x.ai/device, as Grok Build 1.0.46 printed it (the recorded
		// prompt the engine's tests read); not re-measured on a newer release.
		LoginHosts:   []string{"accounts.x.ai"},
		AuthFailures: []string{"not logged in", "grok login", "unauthenticated", "unauthorized"},
		// OwnKind names the vendor its own sign-in uses. No binding: a key from Providers
		// stays in the server, which adds it to a session's requests, and Grok Build's
		// requests do not go through the server (since 0.10).
		// The description is the cause only: the next step depends on the record (which
		// tools run on its kind and base_url), so the refusal adds it.
		OwnKind: "xai", KeyPhrase: "an xAI key",
		BindingDescription: "Grok Build runs only on its own sign-in. A key from Providers stays in the server, " +
			"and Grok Build's requests do not go through the server",
		VendorInstall: VendorInstall{Root: ".grok", UpdateArgs: []string{"update"}, Writes: []string{".grok"}},
		SupportedFrom: "1.0.46", SupportedBelow: "2.0.0",
	},
	{
		Key: "opencode", Name: "OpenCode", Program: "opencode", Session: true,
		Vendor: "opencode", Monogram: "OC", Color: "#8679F1",
		// Its own configuration folder: sessions turn the .agents/.claude scans off.
		SkillsDir:   ".opencode/skills",
		EnvPrefixes: []string{"OPENCODE_"},
		ConfigDir:   ".config/opencode", ConfigHomeEnv: OpenCodeConfigHomeEnv, RuntimeBinEnv: OpenCodeRuntimeBinEnv,
		// Only the first command line's upgrade is known: OpenCode 2 starts a shared service.
		VendorInstall: VendorInstall{Root: ".opencode", UpdateArgs: []string{"upgrade"}, Below: OpenCode2,
			Writes: []string{".opencode", ".config/opencode", ".local/share/opencode", ".local/state/opencode", ".cache/opencode"}},
		Installer: InstallRelease, SignIn: SignInDevice,
		LoginArgs: openCodeHeadlessLogin,
		// OpenCode's own providers come first (; opencode.ai/docs/cli, measured
		// on v1.18.34): `auth login --provider opencode` takes the OpenCode console
		// key (Zen and the free models), `--provider opencode-go` the Go
		// subscription key; each prints openCodeKeyPrompt, reads the key on stdin
		// and stores it in its auth.json. `--provider openai` offers "ChatGPT
		// Pro/Plus (browser)", "(headless)" and "Manually enter API Key"; only the
		// headless one is relayed, because the browser method waits for a callback
		// on the engine host. The default stays the ChatGPT one: a start without a
		// method runs what it always ran.
		LoginMethods: []LoginMethod{
			{ID: "opencode", Label: "OpenCode Zen and free models (API key)", Args: []string{"auth", "login", "--provider", "opencode"},
				KeyPrompt: openCodeKeyPrompt, KeyURL: "https://opencode.ai/auth"},
			{ID: "opencode-go", Label: "OpenCode Go (API key)", Args: []string{"auth", "login", "--provider", "opencode-go"},
				KeyPrompt: openCodeKeyPrompt, KeyURL: "https://opencode.ai/console"},
			{ID: "chatgpt-headless", Label: "ChatGPT Pro/Plus (headless)", Args: openCodeHeadlessLogin},
		},
		// opencode.ai: the two key pages above. auth.openai.com: the ChatGPT headless
		// method relays OpenAI's own device login, the page Codex prints.
		LoginHosts:         []string{"opencode.ai", "auth.openai.com"},
		StatusArgs:         []string{"auth", "list"},
		AuthFailures:       []string{"no provider", "api key", "unauthorized", "not authenticated"},
		KeyPhrase:          "a key or a local model (Ollama)",
		BindingDescription: "OpenCode runs only on an Anthropic, OpenAI or xAI key at the provider's own address, an OpenRouter, DeepSeek, Mistral, Moonshot or Z.ai key at its documented address, or on a local model (Ollama, or an OpenAI-compatible server at a local address)",
		Bindings:           []Binding{{"anthropic", EgressVendor}, {"openai", EgressVendor}, {"xai", EgressVendor}, {"ollama", EgressConfigured}, {"openai_compatible", EgressLocal}},
		// Record-bound turns reach only their provider's host: inventoried on 1.18.34
		// with an egress probe (modules/sessions/driver_opencode.go). The own sign-in
		// and OpenCode's local server port were measured behind the session proxy on
		// 1.19.4; a record-bound turn behind the proxy is not.
		// OpenCode 2 (2.4.5) reaches the same hosts on its own sign-in, behind a refusing
		// proxy: Zen and Go opencode.ai and models.opencode.ai, ChatGPT chatgpt.com,
		// auth.openai.com for an expired token and models.opencode.ai; a record-bound turn
		// reached none but its provider.
		EgressMeasured: true,
		SupportedFrom:  "1.18.34", SupportedBelow: "3.0.0", SupportedNewest: "2.4.5",
		Later: []ReleaseForms{{
			From:      OpenCode2,
			LoginArgs: openCode2Login,
			// auth list --format json names each integration by id with its connections
			// ([] when none); the plain form prints a table.
			StatusArgs: []string{"auth", "list", "--standalone", "--format", "json"},
			// The OpenCode account signs in by a device link (opencode.ai/console/device,
			// the code in the link): Zen, the free models and, since 2.4.0, Go ("OpenCode
			// Go connects through OpenCode"). Its key method and Go's only method read the
			// key from a terminal, so neither is relayed.
			LoginMethods: []LoginMethod{
				{ID: "opencode", Label: "OpenCode Zen, Go and free models (device link)", Args: []string{"auth", "login", "opencode", "--method", "device", "--standalone"}},
				{ID: "chatgpt-headless", Label: "ChatGPT Pro/Plus (headless)", Args: openCode2Login},
			},
		}},
	},
	// GEMINI_CLI_HOME names the home that holds .gemini, not .gemini itself.
	{
		Key: "gemini-cli", Alias: "gemini", Name: "Gemini CLI", Program: "gemini", Session: true,
		Vendor: "gemini", Monogram: "GC", Color: "#5087E8",
		SkillsDir:   ".agents/skills",
		EnvPrefixes: []string{"GEMINI_CLI_"},
		ConfigDir:   ".gemini", ConfigHomeEnv: GeminiConfigHomeEnv, RuntimeBinEnv: GeminiRuntimeBinEnv,
		Installer: InstallRelease, SignIn: SignInPaste, LoginArgs: []string{"--acp"},
		// Google's OAuth page, the one host the engine accepts for this tool's link.
		LoginHosts:   []string{"accounts.google.com"},
		AuthFailures: []string{"api key is missing", "authentication required", "invalid api key", "unauthenticated"},
		OwnKind:      "gemini", KeyPhrase: "a Gemini API key",
		BindingDescription: "Gemini CLI runs on a Gemini API key at Google's own address",
		Bindings:           []Binding{{"gemini", EgressVendor}},
		EgressMeasured:     true,
		// A Google sign-in calls the Code Assist API and refreshes its token at Google's
		// OAuth endpoint; a Gemini API key calls the Gemini API.
		SessionHosts:  []string{"https://cloudcode-pa.googleapis.com", "https://oauth2.googleapis.com", "https://generativelanguage.googleapis.com"},
		SupportedFrom: "0.62.0", SupportedBelow: "1.0.0",
		NotOffered: "Google's official tool is Antigravity.",
	},
	// Cursor CLI (cursor.com/docs/cli): `agent login` prints one link and waits for the
	// browser; its credential is the account, so no provider kind binds it. CURSOR_CONFIG_DIR
	// moves cli-config.json; the rest of its state follows HOME, which a login home sets.
	// The vendor bundle's src/utils/service-urls.ts names its fixed production service URLs;
	// child_launch holds account sessions to them (api2.cursor.sh, api3.cursor.sh, cursor.com).
	// ponytail: the three hosts are read from that bundle; no signed-in turn has run behind the
	// session proxy yet, so EgressMeasured here means enforced, not measured with an account.
	// Upgrade trigger: the first account run, which may name another host.
	{
		Key: "cursor", Name: "Cursor CLI", Program: "agent", Session: true,
		Vendor: "cursor", Monogram: "CU", Color: "#A3845D",
		// The floor is the release the engine's driver and installer were measured on.
		SupportedFrom: "2026.10.22", DatedReleases: true,
		VendorInstall: VendorInstall{Root: ".local/share/cursor-agent/versions", UpdateArgs: []string{"update"},
			Writes: []string{".local/share/cursor-agent", ".local/bin", ".cursor"}},
		// No SkillsDir: Cursor documents ~/.agents/skills for its skills, not that the CLI
		// reads it, and delivering skills replaces HOME, which holds this tool's login.
		EnvPrefixes: []string{"CURSOR_"},
		ConfigDir:   ".cursor", ConfigHomeEnv: CursorConfigHomeEnv, RuntimeBinEnv: CursorRuntimeBinEnv,
		Installer: InstallOriginTarball, SignIn: SignInLink,
		LoginArgs: []string{"login"}, StatusArgs: []string{"status", "--format", "json"},
		// https://cursor.com/loginDeepControl, measured on 2026.10.22-27dcf5f.
		LoginHosts:     []string{"cursor.com"},
		AuthFailures:   []string{"authentication required", "not logged in", "agent login", "unauthenticated"},
		EgressMeasured: true, NoPATHFallback: true,
	},
	// Antigravity: Google's agent, through the ACP server Google publishes in the official ACP
	// Registry (antigravity-acp). GEMINI_HOME points directly at .gemini (unlike GEMINI_CLI_HOME,
	// which names .gemini's parent), keeping <GEMINI_HOME>/antigravity-acp/settings.json and
	// acp_token.json isolated per profile.
	{
		Key: "antigravity", Name: "Antigravity", Program: "agy_acp_server.par", Registry: "antigravity-acp", Session: true,
		Vendor: "antigravity", Monogram: "AG", Color: "#4285F4",
		SkillsDir:   ".gemini/skills",
		EnvPrefixes: []string{"AGY_", "ANTIGRAVITY_"},
		ConfigDir:   ".gemini", ConfigHomeEnv: AntigravityConfigHomeEnv, RuntimeBinEnv: AntigravityRuntimeBinEnv,
		Installer: InstallRegistry, SignIn: SignInPaste,
		LoginArgs: []string{"--uid="},
		LoginMethods: []LoginMethod{
			{ID: "oauth-personal", Label: "Google account", Args: []string{"--uid="}, Default: true},
			{ID: "oauth-business", Label: "Gemini Enterprise (Google Cloud)", Args: []string{"--uid="}},
			{ID: "agent-platform", Label: "Vertex AI / Agent Platform", Args: []string{"--uid="}},
		},
		// Measured on 1.5.0: Google OAuth and the Google AI Studio API-key page.
		LoginHosts:   []string{"accounts.google.com", "aistudio.google.com"},
		AuthFailures: []string{"authentication required", "not logged in", "invalid api key", "unauthenticated", "oauth token has expired"},
		OwnKind:      "gemini", KeyPhrase: "a Gemini API key",
		BindingDescription: "Antigravity runs on a Gemini API key at Google's own address",
		Bindings:           []Binding{{"gemini", EgressVendor}},
		ACP: ACPAgent{
			AskMode:             "default",
			KeyAuthMethod:       "gemini-api-key",
			CarriesModel:        true,
			CarriesEffort:       true,
			ForceFileStorageEnv: "AGY_ACP_FORCE_FILE_STORAGE",
		},
		// Record-bound Gemini API-key turns reach only https://generativelanguage.googleapis.com
		// with X-Goog-Api-Key token swap and zero other hosts: measured on 1.5.0
		// (agy_acp_server.par sha256 8a35f63dd228) behind confine.Command + egress.Wrap
		// (CLONE_NEWNET) and the session HTTPS MITM proxy. Own-login turns have no signed-in
		// proxy measurement yet, so SessionHosts is empty and they are held to no host.
		EgressMeasured: true,
		SupportedFrom:  "1.5.0", SupportedBelow: "2.0.0",
	},
	// The course's third tier (Muse Code, Qwen Code, Kimi Code, GLM, GitHub Copilot), each
	// through the ACP server its vendor publishes in the official ACP Registry, on the generic
	// ACP driver. What each row says was measured on 2026-11-24 against the registry's own
	// build (initialize and session/new with an empty home and no account): every one speaks
	// protocol 1 and answers mcpCapabilities.http, so the session's MCP server travels in
	// session setup (SessionMCP). Their sign-in through Olivares AI is a later step; a session
	// runs on the login its home holds, and the agent's own answer that it has none (-32000)
	// makes readiness required.
	//
	// Muse Code: Meta's agent, the registry's single program run as `muse acp` with
	// MUSE_EXPERIMENTAL_ACP=on. Without a login, session/new answers -32000 "log in to Muse
	// before opening a session"; it offers the method muse-login (a device code). On its own
	// built-in echo provider (a lab double: no account, no model) its modes are allowAll,
	// promptUnmatched (asks when no permission rule covers the action), onRequest (its
	// default: asks only when the action requires it) and denyUnmatched. It keeps its data
	// under XDG_DATA_HOME/muse (it names that variable when it cannot resolve it).
	{
		Key: "muse-code", Name: "Muse Code", Program: "muse", Registry: "muse-code", Session: true,
		Vendor: "muse", Monogram: "MC", Color: "#0082FB",
		EnvPrefixes: []string{"MUSE_", "META_"},
		ConfigDir:   ".local/share/muse", ConfigHomeEnv: "XDG_DATA_HOME",
		Installer: InstallRegistry, SignIn: SignInDevice,
		// `muse login` (measured on 1.4.24): "Open this page to sign in:
		// https://auth.meta.com/oauth/device/?code=XXXX-XXXX", the same code on the next lines,
		// then it waits for the approval and ends; META_API_KEY takes priority over it.
		LoginArgs:     []string{"login"},
		LoginHosts:    []string{"auth.meta.com"},
		AuthFailures:  []string{"log in to muse"},
		ACP:           ACPAgent{AskMode: "promptUnmatched", SessionMCP: true},
		SupportedFrom: "1.4.24", SupportedBelow: "2.0.0",
	},
	// Qwen Code: Alibaba's agent (Apache-2.0), the registry's npm package @qwen-code/qwen-code
	// run as `qwen --acp --experimental-skills` on Node.js 22 or newer. QWEN_HOME is its home.
	// Without a login, session/new answers -32000 "Authentication required"; it offers the
	// method openai (an OpenAI-compatible key in OPENAI_API_KEY). Signed in that way (a lab
	// double: a dummy key at an unreachable local address) its modes are plan, default (asks
	// before file edits and shell commands), auto-edit, auto (its default, in which a model
	// classifier approves) and yolo; QWEN_HOME is the .qwen directory itself.
	{
		Key: "qwen-code", Name: "Qwen Code", Program: "qwen", Registry: "qwen-code", Session: true,
		Vendor: "qwen", Monogram: "QC", Color: "#7773F0",
		SkillsDir:   ".agents/skills",
		EnvPrefixes: []string{"QWEN_", "DASHSCOPE_"},
		ConfigDir:   ".qwen", ConfigHomeEnv: "QWEN_HOME",
		Installer:          InstallRegistry,
		AuthFailures:       []string{"authentication required"},
		OwnKind:            "openai_compatible",
		KeyPhrase:          "an OpenAI-compatible key or a local model",
		BindingDescription: "Qwen Code runs on an OpenAI key, an OpenAI-compatible endpoint or a local model (Ollama)",
		Bindings:           []Binding{{"openai", EgressConfigured}, {"openai_compatible", EgressConfigured}, {"ollama", EgressConfigured}},
		ACP:                ACPAgent{AskMode: "default", KeyAuthMethod: "openai", CarriesModel: true, SessionMCP: true, NoRelaunchEnv: "QWEN_CODE_NO_RELAUNCH"},
		EgressMeasured:     true,
		SupportedFrom:      "0.28.4", SupportedBelow: "1.0.0",
	},
	// Mistral Vibe: Mistral's open-source agent (Apache-2.0), through its ACP server vibe-acp
	// from the official ACP Registry (mistral-vibe), on the generic ACP driver. Measured on
	// 3.1.1: initialize offers browser-auth only while no key is configured, session/new
	// answers -32000 "Missing API key" without one, the modes are ask, accept-edits
	// (its default, which approves edits without asking) and auto-approve, and a permission
	// request names only its tool call, whose facts came in the tool_call update before it.
	// VIBE_HOME is the home itself (config.toml, .env, logs).
	{
		Key: "mistral-vibe", Name: "Mistral Vibe", Program: "vibe-acp", Registry: "mistral-vibe", Session: true,
		Vendor: "mistral", Monogram: "MV", Color: "#FA500F",
		EnvPrefixes: []string{"VIBE_", "MISTRAL_"},
		ConfigDir:   ".vibe", ConfigHomeEnv: "VIBE_HOME",
		Installer:          InstallRegistry,
		AuthFailures:       []string{"missing api key"},
		OwnKind:            "openai_compatible",
		KeyPhrase:          "a Mistral or OpenAI-compatible key",
		BindingDescription: "Mistral Vibe runs on a Mistral or OpenAI-compatible key",
		Bindings:           []Binding{{"openai_compatible", EgressConfigured}},
		ACP:                ACPAgent{AskMode: "ask"},
		EgressMeasured:     true,
		SupportedFrom:      "3.1.1", SupportedBelow: "4.0.0",
	},
	// Kimi Code: Moonshot AI's agent (MIT), the registry's npm package @moonshot-ai/kimi-code run
	// as `kimi acp` on Node.js 22.19 or newer; it runs without its postinstall script. KIMI_CODE_HOME
	// is its home (default ~/.kimi-code). Without a login, session/new answers -32000
	// "Authentication required"; it offers the method login (a device code in a terminal).
	// Its modes, as its own code declares them (DEFAULT_MODE_ID): default, plan, auto, yolo;
	// no session was opened without an account, and a launch is refused if default is not
	// offered.
	{
		Key: "kimi-code", Name: "Kimi Code", Program: "kimi", Registry: "kimi-code", Session: true,
		Vendor: "moonshot", Monogram: "KC", Color: "#1783FF",
		EnvPrefixes: []string{"KIMI_", "MOONSHOT_"},
		ConfigDir:   ".kimi-code", ConfigHomeEnv: "KIMI_CODE_HOME",
		Installer: InstallRegistry, SignIn: SignInDevice,
		// `kimi login` (measured on 2.7.3): the RFC 8628 device flow without its terminal UI,
		// "https://www.kimi.com/code/authorize_device?user_code=XXXX-XXXX" and the code, then it
		// waits for the approval; its token lands in KIMI_CODE_HOME/credentials.
		LoginArgs:          []string{"login"},
		LoginHosts:         []string{"www.kimi.com"},
		AuthFailures:       []string{"authentication required"},
		OwnKind:            "anthropic",
		KeyPhrase:          "a Kimi Code, Moonshot or Anthropic-compatible key",
		BindingDescription: "Kimi Code runs on a Kimi Code, Anthropic or OpenAI-compatible key",
		Bindings:           []Binding{{"anthropic", EgressConfigured}, {"openai_compatible", EgressConfigured}},
		ACP:                ACPAgent{AskMode: "default", SessionMCP: true},
		EgressMeasured:     true,
		SupportedFrom:      "2.7.3", SupportedBelow: "3.0.0",
	},
	// GLM Agent: the registry's agent for Z.ai's GLM Coding Plan (Apache-2.0, npm package
	// glm-acp-agent, on Node.js 20.19+, 22.13+ or 24+). session/new opens without a key: its
	// modes are default (asks before edits and commands, its own default), accept_edits and
	// bypass_permissions; it offers the thought_level option (minimal to max) and its models.
	// The key is Z_AI_API_KEY (its method z-ai-api-key), or the file `glm-acp-agent --setup`
	// writes under XDG_CONFIG_HOME ("Where to read/write credentials.json", its help).
	{
		Key: "glm-agent", Name: "GLM Agent", Program: "glm-acp-agent", Registry: "glm-acp-agent", Session: true,
		Vendor: "zai", Monogram: "GL", Color: "#329797",
		EnvPrefixes: []string{"Z_AI_", "GLM_"},
		ConfigDir:   ".config/glm-acp-agent", ConfigHomeEnv: "XDG_CONFIG_HOME",
		Installer:          InstallRegistry,
		OwnKind:            "openai_compatible",
		KeyPhrase:          "a Z.ai or Anthropic-compatible key",
		BindingDescription: "GLM Agent runs on a Z.ai, OpenAI-compatible or Anthropic-compatible key",
		Bindings:           []Binding{{"openai_compatible", EgressConfigured}, {"anthropic", EgressConfigured}},
		ACP:                ACPAgent{AskMode: "default", KeyAuthMethod: "z-ai-api-key", CarriesModel: true, CarriesEffort: true, SessionMCP: true},
		EgressMeasured:     true,
		SupportedFrom:      "1.17.1", SupportedBelow: "2.0.0",
	},
	// GitHub Copilot: GitHub's Copilot CLI, the registry's npm package @github/copilot run as
	// `copilot --acp` (its loader runs the platform's native program, @github/copilot-linux-x64
	// or -arm64). COPILOT_HOME is its configuration and state directory (default ~/.copilot,
	// GitHub's CLI reference). Without a login, session/new answers -32000 "Authentication
	// required"; it offers the method copilot-login (`copilot login`). On a BYOK provider (a lab
	// double: providers.json with a dummy key at an unreachable local address, the documented
	// way to run without a GitHub login) its modes are .../session-modes#agent (its default),
	// #plan and #autopilot (which enables allow-all), beside the allow_all option (off).
	{
		Key: "github-copilot", Name: "GitHub Copilot", Program: "copilot", Registry: "github-copilot-cli", Session: true,
		Vendor: "githubcopilot", Monogram: "CP", Color: "#88919C",
		EnvPrefixes: []string{"COPILOT_"},
		ConfigDir:   ".copilot", ConfigHomeEnv: "COPILOT_HOME",
		Installer: InstallRegistry, SignIn: SignInDevice,
		// --device-code: since 1.0.115 a bare `copilot login` opens a loopback browser flow
		// (redirect_uri http://127.0.0.1:<port>/callback) wherever it does not detect a
		// remote host, which a person's browser on another machine cannot complete; the
		// device code works from any browser (its own `copilot login --help`).
		LoginArgs:     []string{"login", "--device-code"},
		LoginHosts:    []string{"github.com"},
		AuthFailures:  []string{"authentication required"},
		ACP:           ACPAgent{AskMode: "https://agentclientprotocol.com/protocol/session-modes#agent", OffOptions: []string{"allow_all"}, SessionMCP: true},
		SupportedFrom: "1.0.115", SupportedBelow: "2.0.0",
	},
	// Ollama is the local model service used by session drivers.
	{Key: "ollama", Name: "Ollama", Program: "ollama", Installer: InstallRelease, Vendor: "ollama", Monogram: "OL", Color: "#6B8F97"},
}

// CanBind preserves the closed set of provider kinds and endpoint restrictions.
// Unknown drivers, kinds and endpoint policies cannot authorize a binding.
func (f Facts) CanBind(kind, baseURL string) bool {
	for _, b := range f.Bindings {
		if b.Kind == kind {
			return b.Egress == EgressConfigured || b.Egress == EgressVendor && strings.TrimSpace(baseURL) == "" ||
				b.Egress == EgressLocal && LocalHTTPEndpoint(baseURL)
		}
	}
	return false
}

// Compatibility states a tool version can have against the range this engine release declares.
const (
	CompatSupported   = "supported"
	CompatUnsupported = "unsupported"
)

// Compatibility says whether version is inside the range this release supports, and for
// an unsupported one gives the sentence a person reads, naming the range. It returns no
// state when the row declares no range or the version has no semantic form. It only
// informs: nothing refuses a launch because of it.
func (f Facts) Compatibility(version string) (state, note string) {
	if f.DatedReleases {
		return f.datedCompatibility(version)
	}
	v := "v" + strings.TrimPrefix(version, "v")
	if f.SupportedFrom == "" || f.SupportedBelow == "" || !semver.IsValid(v) {
		return "", ""
	}
	if semver.Compare(v, "v"+f.SupportedFrom) >= 0 && semver.Compare(v, "v"+f.SupportedBelow) < 0 {
		return CompatSupported, ""
	}
	return CompatUnsupported, fmt.Sprintf("%s %s is outside what this release supports (%s up to, not including, %s); sessions still start on it but may fail. Install a supported version from AI tools.",
		f.Name, version, f.SupportedFrom, f.SupportedBelow)
}

// AboveRange reports whether version is at or above SupportedBelow, the first version this
// release does not support; false without a ceiling or a semantic version.
func (f Facts) AboveRange(version string) bool {
	v := "v" + strings.TrimPrefix(version, "v")
	return f.SupportedBelow != "" && semver.IsValid(v) && semver.Compare(v, "v"+f.SupportedBelow) >= 0
}

// ForRelease is f as the tool's release version runs it (a version or the tool's --version
// line): the latest of f.Later whose From version is at or below it replaces the login,
// status and login-method forms. A version that is not semantic (unknown, unread) keeps
// f's own forms, which is what the engine ran before it read versions.
func (f Facts) ForRelease(version string) Facts {
	v := releaseSemver(version)
	if v == "" {
		return f
	}
	for _, later := range f.Later {
		if semver.Compare(v, "v"+later.From) >= 0 {
			f.LoginArgs, f.StatusArgs = slices.Clone(later.LoginArgs), slices.Clone(later.StatusArgs)
			f.LoginMethods = slices.Clone(later.LoginMethods)
			for i := range f.LoginMethods {
				f.LoginMethods[i].Args = slices.Clone(f.LoginMethods[i].Args)
			}
		}
	}
	return f
}

// AtLeast reports whether version is a semantic version at or above from; false when
// either is not one.
func AtLeast(version, from string) bool {
	v, f := releaseSemver(version), releaseSemver(from)
	return v != "" && f != "" && semver.Compare(v, f) >= 0
}

// releaseSemver is the version a tool's --version line reports, as "v" and its semantic
// version: the first field of that form, a leading v allowed ("2.4.5", "opencode v2.4.5",
// "codex-cli 0.154.0"); "" when the line has none.
func releaseSemver(line string) string {
	for _, field := range strings.Fields(line) {
		if v := "v" + strings.TrimPrefix(field, "v"); semver.IsValid(v) {
			return v
		}
	}
	return ""
}

// datedRelease is a release numbered by date, with or without its commit as the tool
// prints it (2026.10.22-27dcf5f).
var datedRelease = regexp.MustCompile(`^([0-9]{4})\.([0-9]{1,2})\.([0-9]{1,2})(?:-[0-9a-f]{7,40})?$`)

// releaseDate is the date of a dated release as YYYYMMDD, which orders as the dates do;
// false for anything that is not a calendar date.
func releaseDate(version string) (string, bool) {
	m := datedRelease.FindStringSubmatch(version)
	if m == nil {
		return "", false
	}
	day, err := time.Parse("2006-1-2", m[1]+"-"+m[2]+"-"+m[3])
	if err != nil {
		return "", false
	}
	return day.Format("20060102"), true
}

// datedCompatibility is Compatibility for a tool that numbers its releases by date: a
// release from the floor's date on is supported, an older one is not, and a version that is
// not a dated release gives no state.
func (f Facts) datedCompatibility(version string) (state, note string) {
	floor, ok := releaseDate(f.SupportedFrom)
	have, valid := releaseDate(version)
	if !ok || !valid {
		return "", ""
	}
	if have >= floor {
		return CompatSupported, ""
	}
	return CompatUnsupported, fmt.Sprintf("%s %s is older than what this release supports (%s and later); sessions still start on it but may fail. Install a supported version from AI tools.",
		f.Name, version, f.SupportedFrom)
}

// LoginHost reports whether host is one the tool's own login names: the whole
// host, so a lookalike (auth.openai.com.example, a trailing dot) is not.
func (f Facts) LoginHost(host string) bool {
	return slices.Contains(f.LoginHosts, strings.ToLower(host))
}

// NameStem is the word a generated account name starts from: the Alias when the
// tool has one, else its Key.
func (f Facts) NameStem() string {
	if f.Alias != "" {
		return f.Alias
	}
	return f.Key
}

// LoginArgsFor returns the arguments of the login method id. The empty id is the
// default (LoginArgs); any other id must be one of LoginMethods.
func (f Facts) LoginArgsFor(id string) ([]string, bool) {
	if id == "" {
		return f.LoginArgs, true
	}
	for _, m := range f.LoginMethods {
		if m.ID == id {
			return m.Args, true
		}
	}
	return nil, false
}

// KeyPromptFor returns the key prompt and the key's page of the login method id:
// empty for the default and for a method that takes no typed key.
func (f Facts) KeyPromptFor(id string) (prompt, keyURL string) {
	for _, m := range f.LoginMethods {
		if id != "" && m.ID == id {
			return m.KeyPrompt, m.KeyURL
		}
	}
	return "", ""
}

// LoginMethodIDs are the ids LoginArgsFor accepts besides the empty one.
func (f Facts) LoginMethodIDs() []string {
	ids := make([]string, 0, len(f.LoginMethods))
	for _, m := range f.LoginMethods {
		ids = append(ids, m.ID)
	}
	return ids
}

// LoginMethodList describes the methods to a client; empty when the tool has one.
func (f Facts) LoginMethodList() []LoginMethodInfo {
	explicitDefault := false
	for _, m := range f.LoginMethods {
		explicitDefault = explicitDefault || m.Default
	}
	var out []LoginMethodInfo
	for _, m := range f.LoginMethods {
		def := m.Default
		if !explicitDefault {
			def = slices.Equal(m.Args, f.LoginArgs)
		}
		out = append(out, LoginMethodInfo{ID: m.ID, Label: m.Label, Default: def, Key: m.KeyPrompt != ""})
	}
	return out
}

var vertexRegionPattern = regexp.MustCompile(`^[a-z]{2,20}-[a-z0-9]{2,20}$`)

// VertexEndpointForLocation returns the explicit HTTPS Vertex AI origin for a
// Google Cloud location ("global" or a regional name such as "us-central1").
// Wildcard origins are never emitted.
func VertexEndpointForLocation(location string) (string, error) {
	loc := strings.ToLower(strings.TrimSpace(location))
	if loc == "" || loc == "global" {
		return "https://aiplatform.googleapis.com", nil
	}
	if !vertexRegionPattern.MatchString(loc) {
		return "", fmt.Errorf("invalid Google Cloud location %q", location)
	}
	return "https://" + loc + "-aiplatform.googleapis.com", nil
}

// SignInKeys are the keys of the tools the engine can sign in (rows with a
// SignIn), in declaration order. It is the one place that set is read from.
func SignInKeys() []string {
	var keys []string
	for _, row := range rows {
		if row.SignIn != "" {
			keys = append(keys, row.Key)
		}
	}
	return keys
}

// SignInNames are the display names of those tools, in the same order.
func SignInNames() []string {
	var names []string
	for _, row := range rows {
		if row.SignIn != "" {
			names = append(names, row.Name)
		}
	}
	return names
}

// SessionKeys are the keys of the tools a session can run (rows with a Session),
// in declaration order.
func SessionKeys() []string {
	var keys []string
	for _, row := range rows {
		if row.Session {
			keys = append(keys, row.Key)
		}
	}
	return keys
}

// InstallerKeys are the keys of the tools the engine can install (rows with an
// Installer), in declaration order.
func InstallerKeys() []string {
	var keys []string
	for _, row := range rows {
		if row.Installer != "" {
			keys = append(keys, row.Key)
		}
	}
	return keys
}

// JoinList writes items as a sentence list: "a", "a or b", "a, b or c".
func JoinList(items []string, conjunction string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " " + conjunction + " " + items[len(items)-1]
}

// OlivaresLoginInstance names the AI tools instance of an organization's own login
// of a tool, the one made through Olivares under the data directory: "<key>/olivares".
// The tool's default instance, the engine user's own login, is the bare key. The
// providers view lists instances by this name and a session's run names the one it
// runs on.
func OlivaresLoginInstance(key string) string { return key + "/olivares" }

// Lookup returns independent data: callers cannot change another reader's facts.
func Lookup(key string) (Facts, bool) {
	for _, row := range rows {
		if row.Key == key {
			return clone(row), true
		}
	}
	return Facts{}, false
}

// ProviderNames lists the names the spend of one provider is recorded under, name among
// them, sorted: a session carries its tool's key (claude) and a call to the same company's
// API the company's name (anthropic). A name that is no tool's and no tool's company's
// stands alone.
func ProviderNames(name string) []string {
	for _, row := range rows {
		names := []string{row.Key, row.Vendor}
		if row.Vendor == "gemini" {
			names = append(names, "google") // Google Cloud's name for the same models
		}
		if row.Vendor != "" && slices.Contains(names, name) {
			slices.Sort(names)
			return slices.Compact(names)
		}
	}
	return []string{name}
}

// All returns the declaration order, with no writable aliases to the table.
func All() []Facts {
	out := make([]Facts, len(rows))
	for i, row := range rows {
		out[i] = clone(row)
	}
	return out
}

func clone(f Facts) Facts {
	f.LoginArgs = slices.Clone(f.LoginArgs)
	f.LoginMethods = slices.Clone(f.LoginMethods)
	for i := range f.LoginMethods {
		f.LoginMethods[i].Args = slices.Clone(f.LoginMethods[i].Args)
	}
	f.LoginHosts = slices.Clone(f.LoginHosts)
	f.StatusArgs = slices.Clone(f.StatusArgs)
	f.AuthFailures = slices.Clone(f.AuthFailures)
	f.Bindings = slices.Clone(f.Bindings)
	f.EnvPrefixes = slices.Clone(f.EnvPrefixes)
	f.SessionHosts = slices.Clone(f.SessionHosts)
	f.ACP.OffOptions = slices.Clone(f.ACP.OffOptions)
	f.Later = slices.Clone(f.Later)
	return f
}
