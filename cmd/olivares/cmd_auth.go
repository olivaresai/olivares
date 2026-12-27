// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/core/envconfig"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

type authClientFlags struct {
	server string
	token  string
	// signIn marks `olivares login`: it saves a sign-in of its own, so it never takes
	// the local operator's credential (a saved copy would outrank the engine's file
	// and outlive its replacement).
	signIn bool
	// tokenFile is the bearer's file/stdin form. The bearer is the ONE secret this
	// CLI used to accept only in argv, where every process on the host can read it
	// out of /proc and the shell writes it to history — while the password and the
	// setup token next to it already had a --*-file form.
	tokenFile string
	// tokenFileValue caches the file read. resolveCLIConfig runs more than once in
	// a single command (`tokens issue` resolves the tenant, then the client
	// resolves again), and `--token-file -` can only be read ONCE: the second read
	// of a consumed stdin returns empty, which would look exactly like "no
	// credential" and refuse a caller who supplied one.
	tokenFileValue string
	tokenFileRead  bool
	// warnedTokenArgv keeps the --token exposure warning to ONE line per run.
	// resolutionOptions is called more than once in a single command (`tokens
	// issue` resolves the tenant, then the client resolves again), and a warning
	// printed twice reads like two different events.
	warnedTokenArgv bool
	// allowCleartext is the explicit, dangerous opt-in for sending a credential to
	// a non-loopback host over plain HTTP (clitransport.go).
	allowCleartext bool
	tenant         string
	caCert         string
	pins           []string
	insecure       bool
	timeout        time.Duration
	// totpCode and totpCodeFile give `olivares login` the account's second factor
	// (a code of its authenticator app, or one of its recovery codes) without a terminal.
	totpCode, totpCodeFile string
	// localOrigin is set when no server was given anywhere and resolve() used the
	// engine this host's data directory recorded (localEngine).
	localOrigin string
}

type authWhoamiResponse struct {
	Kind        string            `json:"kind"`
	UserID      string            `json:"user_id"`
	Actor       string            `json:"actor"`
	DisplayName string            `json:"display_name"`
	Superadmin  bool              `json:"superadmin"`
	Grants      []authWhoamiGrant `json:"grants"`
	// OnlyTenant is the installation's only organization, for a superadmin that belongs to none.
	OnlyTenant string `json:"only_tenant"`
}

type authWhoamiGrant struct {
	Tenant     string `json:"tenant"`
	TenantName string `json:"tenant_name"`
	Role       string `json:"role"`
	// Permissions is the effective permission set the principal holds in Tenant.
	Permissions []string `json:"permissions"`
}

// The three CLI-STATE DTOs. auth login/logout/use-context change
// one thing — which client context this machine will use next — and reported it
// only as a sentence. Every field below is a value the command already had in
// hand; none of them is re-derived, and every string goes through safeCLIValue so
// the credential redaction and the control-character stripping are properties of
// the VALUE, not of the text formatter (the same rule `auth status` follows).

// authLoginResult is what `auth login -o json` reports.
//
// Server, Tenant and Actor are in here although the text line names NONE of them,
// and Tenant is the reason this DTO is worth having: when the caller passed no
// --tenant and the token carries exactly one grant, login SELECTS that tenant and
// writes it into the context (see the RunE below). That inference decides which
// tenant every later command talks to, and until now the only way to learn it was
// to read the config file the command had just written.
type authLoginResult struct {
	// Validated is always true: the field exists because a script's first
	// question is not "which context" but "did the server accept the token", and
	// a document that answers it explicitly does not have to be inspected for
	// absent keys. login never emits this DTO on a rejected credential — the
	// whoami call fails first and nothing is written.
	Validated bool   `json:"validated"`
	Context   string `json:"context"`
	Server    string `json:"server"`
	Tenant    string `json:"tenant"`
	Actor     string `json:"actor"`
	// InsecureNotPersisted mirrors the stderr NOTE below: the context that was
	// just written carries no CA certificate and no pin, so --insecure was applied
	// to THIS command only and the next command will fail TLS verification. A
	// script that provisions a context needs to branch on that, and grepping a
	// human note for it is not a contract.
	InsecureNotPersisted bool `json:"insecure_not_persisted"`
}

// authLogoutResult is what `auth logout -o json` reports. Purged carries exactly
// the fact the text line's verb carries: false is "token removed from", true is
// "purged" (the whole context deleted).
type authLogoutResult struct {
	Context string `json:"context"`
	Purged  bool   `json:"purged"`
}

// authUseContextResult is what `auth use-context -o json` reports.
//
// The key is `context`, not `current_context`: the fact this command reports —
// which client context this machine will use next — already has that spelling in
// `auth status -o json` and in the two sibling DTOs above, so `login → use-context →
// status` hands a script one name for one value.
// The Go field keeps the config file's name (cliConfig.CurrentContext) because that
// is what it is assigned from.
type authUseContextResult struct {
	CurrentContext string `json:"context"`
}

func newAuthCmd() *cobra.Command {
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "auth",
		Short:       "Sign-in details: status, saved contexts, first-boot setup",
		Long: "Manage credentials and saved sign-ins (contexts) for engines.\n\n" +
			"Client values resolve in this order: explicit flag > OLIVARES_SERVER_URL,\n" +
			"OLIVARES_TOKEN, or OLIVARES_TENANT environment variable > current context in\n" +
			"~/.config/olivares/config.yaml. The use-context command lives under auth because\n" +
			"the existing top-level config command manages engine configuration, not CLI state.",
		Example: `  olivares login
  olivares auth login --server https://olivares.example.com --token-file ./token
  olivares auth status
  olivares auth use-context production`,
	}
	cmd.AddCommand(newAuthBootstrapCmd(), newAuthLoginCmd(), newAuthLogoutCmd(), newAuthStatusCmd(),
		newAuthUseContextCmd(), newAuthSessionsCmd(), newAuthTOTPPolicyCmd(), newAuthOSAccountCmd())
	return cmd
}

// authSetupPath is the ONE route that works before any account exists: it is
// exempt from the setup gate (core/api/middleware.go:197) and its gate is the
// one-time setup token in the body, verified in constant time.
const authSetupPath = "/v1/setup"

// setupTokenRefused is what `auth bootstrap` says for the engine's plain 403 on
// authSetupPath, the console's "That setup token is not valid." with the ways
// forward.
const setupTokenRefused = "the setup token is not valid: it is mistyped or was replaced, or setup is already complete. " +
	"While no administrator exists, mint a replacement on the engine's host with `olivares first-boot --new-token`; " +
	"after setup, sign in with `olivares login`"

// authLoginPath exchanges email+password for an opaque session credential.
const authLoginPath = "/v1/auth/login"

// authSetupResult is the reply of POST /v1/setup: the created superadmin (the flat
// historical user shape) plus the organization created with it. The tenant id
// matters — every tenant-scoped route resolves a tenant, so an install whose
// operator does not know it has nothing to select (core/api/handlers_auth.go:48).
type authSetupResult struct {
	ID           string    `json:"id"`
	Email        string    `json:"email"`
	IsSuperadmin bool      `json:"is_superadmin"`
	Organization cliOrgRow `json:"organization"`
}

type authSessionResult struct {
	Token     string `json:"token"`
	SessionID string `json:"session_id"`
	ExpiresAt string `json:"expires_at"`
	// The password was right and the account's second factor gates the sign-in: the
	// engine answers the pending challenge, completed at authTOTPChallengePath.
	MFARequired       bool   `json:"mfa_required"`
	MFAToken          string `json:"mfa_token"`
	EnrolmentRequired bool   `json:"enrolment_required"`
}

// authTOTPChallengePath completes a sign-in that the account's authenticator gates.
const authTOTPChallengePath = "/v1/auth/totp/challenge"

// newAuthBootstrapCmd redeems the one-time first-boot token WITHOUT a browser.
//
// This is the step the product had no CLI verb for. `olivares serve` prints the
// token and says "open the console and create the first administrator"
// (cmd_serve.go:522); until this command existed, an install with no browser could
// only proceed by hand-writing the POST. Everything after it — tenants, users,
// memberships, API tokens — was already unreachable for want of a credential.
//
// It is deliberately NOT called `setup`: the top-level `olivares setup` is the
// env-file wizard that runs BEFORE the engine starts, and the two must never be
// confused. This one talks to a running engine.
func newAuthBootstrapCmd() *cobra.Command {
	var (
		flags                                           authClientFlags
		setupToken, setupTokenFile                      string
		email, password, passwordFile, organizationName string
		displayName                                     string
		contextName                                     string
		save                                            bool
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "bootstrap",
		Short:       "Redeem the one-time first-boot token: create the first organization and superadmin",
		Long: "Complete first-boot setup against a running engine, without opening the console. It\n" +
			"redeems the single-use token `olivares serve` prints on a fresh data directory and\n" +
			"creates BOTH halves an install needs to be usable: the first organization and the\n" +
			"superadmin that owns it. The token is consumed on success and setup closes.\n\n" +
			"Read both secrets from files (or - for stdin) so they never enter the process table.\n" +
			"With --save-context it then logs in and stores the session in a client context, so the\n" +
			"very next command is already authenticated.",
		Example: `  olivares auth bootstrap --server https://127.0.0.1:8443 --ca-cert ./engine-ca.pem \
    --setup-token-file ./setup.token --email admin@example.com --password-file ./admin.pw
  olivares auth bootstrap --server https://127.0.0.1:8443 --setup-token-file - \
    --email admin@example.com --password-file ./admin.pw --organization "Acme GmbH" --name "Emma Carter" --save-context`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// Both secrets can be read from stdin in principle, but not BOTH at once:
			// one stream cannot be split into two values without inventing a
			// framing convention the rest of this CLI does not have.
			if setupTokenFile == "-" && passwordFile == "-" {
				return exitcode.New(exitcode.Usage, errors.New(
					"--setup-token-file and --password-file cannot both read stdin; put one in a file"))
			}
			token, err := readSecretValue(cmd, setupToken, setupTokenFile)
			if err != nil {
				return err
			}
			pw, err := readSecretValue(cmd, password, passwordFile)
			if err != nil {
				return err
			}
			if setupToken != "" || password != "" {
				fmt.Fprintln(cmd.ErrOrStderr(),
					"WARNING: a secret passed as a flag is visible in this host's process table; prefer the --*-file forms (or - for stdin)")
			}
			if strings.TrimSpace(token) == "" {
				return exitcode.New(exitcode.Usage, errors.New(
					"the one-time setup token is required: pass --setup-token-file <file> (or - for stdin). "+
						"`olivares serve` on a terminal prints it once, under \"=== FIRST-BOOT SETUP ===\"; "+
						"under systemd, `sudo olivares first-boot --new-token` mints one (the journal never shows it)"))
			}
			if strings.TrimSpace(email) == "" {
				return exitcode.New(exitcode.Usage, errors.New("--email is required: it identifies the first superadmin"))
			}
			if pw == "" {
				return exitcode.New(exitcode.Usage, errors.New(
					"a password is required: pass --password-file <file> (or - for stdin)"))
			}
			client := bootstrapClient{flags: &flags, surface: "setup", anonymous: true, carriesSecret: true}
			body := map[string]any{"token": token, "email": email, "password": pw}
			if org := strings.TrimSpace(organizationName); org != "" {
				body["organization"] = org
			}
			if name := strings.TrimSpace(displayName); name != "" {
				body["display_name"] = name
			}
			raw, err := client.expect(cmd, http.MethodPost, authSetupPath, body, http.StatusCreated)
			if err != nil {
				// The engine's plain 403 here means it did not accept the setup token:
				// mistyped, replaced, or setup is complete and the token was used. It
				// answers all of them alike (core/api/handlers_auth.go); the console
				// names the token for this 403 (web/src/app/pages/setup.tsx), and so
				// does this. The sentence is ours and carries nothing the caller sent,
				// so it is not redacted: a short mistyped token found in it would
				// otherwise withhold it. Any other 403 keeps its text.
				var refusal *apiRefusal
				if errors.As(err, &refusal) && refusal.status == http.StatusForbidden && refusal.code == "forbidden" {
					return exitcode.New(exitcode.Auth, &apiRefusal{status: refusal.status, code: refusal.code, text: setupTokenRefused})
				}
				// The setup token and the password both traveled in that body.
				return redactCoded(err, token, pw)
			}
			var result authSetupResult
			if err := decodeBootstrapJSON("setup", raw, &result); err != nil {
				return err
			}
			if err := renderOut(cmd, func(out io.Writer) error {
				_, werr := fmt.Fprintf(out,
					"setup complete — organization %q (tenant %s) and superadmin %s (id %s)\n",
					safeCLIValue(result.Organization.Name, token),
					safeCLIValue(result.Organization.TenantID, token),
					safeCLIValue(result.Email, token), safeCLIValue(result.ID, token))
				return werr
			}, json.RawMessage(raw)); err != nil {
				return err
			}
			if !save {
				fmt.Fprintf(cmd.ErrOrStderr(),
					"NEXT: authenticate with the account you just created —\n"+
						"      olivares auth login --server %s --email %s --password-file <file>\n",
					safeCLIValue(flags.server, token), safeCLIValue(email, token))
				return nil
			}
			return saveSessionContext(cmd, &flags, contextName, email, pw, result.Organization.TenantID)
		},
	}
	flags.add(cmd)
	cmd.Flags().StringVar(&setupToken, "setup-token", "", "the one-time first-boot token (prefer --setup-token-file: this form is visible in the process table)")
	cmd.Flags().StringVar(&setupTokenFile, "setup-token-file", "", "read the one-time first-boot token from a file, or - for stdin")
	cmd.Flags().StringVar(&email, "email", "", "email address of the first superadmin (required)")
	cmd.Flags().StringVar(&password, "password", "", "password of the first superadmin (prefer --password-file)")
	cmd.Flags().StringVar(&passwordFile, "password-file", "", "read the first superadmin's password from a file, or - for stdin")
	cmd.Flags().StringVar(&organizationName, "organization", "", "name of the first organization (default: \"Default Organization\")")
	cmd.Flags().StringVar(&displayName, "name", "", "the first superadmin's name, shown where they invite or act (default: \"Administrator\")")
	cmd.Flags().BoolVar(&save, "save-context", false, "log in as the new superadmin and save the session in a client context")
	cmd.Flags().StringVar(&contextName, "context", "", "context name to create or update with --save-context (default: server hostname)")
	return cmd
}

func newAuthLoginCmd() *cobra.Command {
	var (
		flags                         authClientFlags
		contextName                   string
		email, password, passwordFile string
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "login",
		Short:       "Sign in to an engine and keep the sign-in for the next commands",
		Long: "Sign in and save the sign-in as a client context that the next commands use.\n" +
			"On the engine's own host, run it with no flags: it finds the engine and its\n" +
			"certificate, and asks for your email and password. Given one of that engine's\n" +
			"own addresses with --server (https://127.0.0.1:8443, or a name its certificate\n" +
			"lists for this machine), it trusts the same certificate and says so.\n" +
			"The account that owns the engine's data directory needs no sign-in there: its\n" +
			"commands reach that engine as the local operator, in the first organization\n" +
			"unless --tenant or OLIVARES_TENANT names another.\n\n" +
			"For another engine, pass --server: it asks the same, or only for the password when you\n" +
			"pass --email, but only on a terminal. A self-signed engine also needs --ca-cert <its tls.crt>\n" +
			"or --pin-sha256 <pin> (the engine logs the pin when it starts; server-info carries it as\n" +
			"tls_pin_sha256).\n" +
			"Scripts have no terminal: they sign in with --email and --password-file (- reads standard\n" +
			"input), or with an API token (--token-file).\n" +
			"An account with a second factor is asked for its authenticator code on a terminal;\n" +
			"a script passes it, or one of the account's recovery codes, with --totp-code-file\n" +
			"(- reads standard input) or --totp-code.\n" +
			"Nothing is saved unless the engine accepts the credential; the context is named\n" +
			"after the server's host unless you pass --context.\n\n" +
			"Every command also takes --server, --tenant, --token-file, --ca-cert, --pin-sha256,\n" +
			"--insecure and --timeout, as listed below, to reach an engine without a saved sign-in\n" +
			"(scripts); without --tenant it works in your only organization. They are not repeated in\n" +
			"each command's help.",
		Example: `  olivares login
  olivares login --server https://olivares.example.com --email ana@example.com
  olivares login --server https://olivares.example.com --email ana@example.com --password-file ./pw --totp-code-file -
  olivares login --server https://olivares.example.com --token-file ./token --context prod`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			flags.signIn = true
			resolved, err := flags.resolve(cmd)
			if err != nil {
				return redactCoded(err, flags.effectiveToken())
			}
			if resolved.Server == "" {
				if packagedDataDirUnreadable() {
					return sentence(exitcode.Usage,
						"No readable engine state found on this machine (%s is restricted to the service account). Sign in as root with sudo olivares login, or give the server address: olivares login --server https://<host>:8443",
						packagedDataDir)
				}
				return sentence(exitcode.Usage,
					"No engine found on this machine. Give its address: olivares login --server https://<host>:8443")
			}
			if flags.localOrigin != "" {
				// The address people know the server by, when it declared one: the CLI dials
				// its listener and checks the certificate as that name.
				where := flags.localOrigin
				if resolved.ServerName != "" {
					where += " (" + resolved.ServerName + ")"
				}
				fmt.Fprintf(cmd.ErrOrStderr(), "Using the engine on this machine: %s\n", where)
			}
			// The password leg. It runs only when the operator asked for it, so the
			// bearer-token path above and below is byte-for-byte the one it always
			// was — this ADDS a way in, it does not reroute the existing one.
			if passwordFile == "-" && flags.totpCodeFile == "-" {
				return sentence(exitcode.Usage,
					"--password-file - and --totp-code-file - both read standard input: give one of them a file.")
			}
			password, pwErr := resolveLoginPassword(cmd, password, passwordFile)
			if pwErr != nil {
				return pwErr
			}
			// A person at a terminal who gave --email is asked for its password; a script
			// without a terminal keeps the refusal that names --password-file.
			if strings.TrimSpace(email) != "" && password == "" {
				pw, asked, perr := promptPassword(cmd)
				if perr != nil {
					return perr
				}
				if asked {
					password = pw
				}
			}
			// A person at a terminal who passed no credential is asked for one.
			// Scripts, and anyone who set OLIVARES_TOKEN, keep the flag paths below.
			noTerminal := false
			if email == "" && password == "" && !cmd.Flags().Changed("token") &&
				flags.tokenFile == "" && envconfig.Get("OLIVARES_TOKEN") == "" {
				e, p, asked, perr := promptCredentials(cmd)
				if perr != nil {
					return perr
				}
				if asked {
					email, password = e, p
				}
				noTerminal = !asked
			}
			identityExchanged := false
			if strings.TrimSpace(email) != "" || password != "" {
				sessionToken, lerr := passwordLogin(cmd, &flags, email, password)
				if lerr != nil {
					return lerr
				}
				resolved.Token = sessionToken
				identityExchanged = true
				// THE TENANT RESOLVED A MOMENT AGO BELONGS TO WHOEVER WAS CONFIGURED
				// BEFORE THIS EXCHANGE. Keeping it would bind the NEW identity's
				// context to the OLD identity's tenant — a value the new account may
				// hold no membership in — and every later command would come back 403
				// or "tenant required" with nothing on screen connecting it to the
				// login. Drop it and re-derive from whoami below; an explicit
				// --tenant survives and is validated against what this identity holds.
				if !cmd.Flags().Changed("tenant") {
					resolved.Tenant = ""
				}
			}
			if resolved.Token == "" && noTerminal {
				return errors.New("no credential: login asks for your email and password only on a terminal; without one " +
					"pass --email and --password-file (- reads standard input), or --token-file, or set OLIVARES_TOKEN")
			}
			if resolved.Token == "" {
				return errors.New("no credential: set --token-file, OLIVARES_TOKEN, a token in the active client context, " +
					"or sign in with --email and --password-file")
			}
			whoami, err := fetchAuthWhoami(cmd.Context(), resolved, &flags, cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			name := strings.TrimSpace(contextName)
			if name == "" {
				u, parseErr := url.Parse(resolved.Server)
				if parseErr != nil || u.Hostname() == "" {
					return errors.New("cannot derive a context name from the server; pass --context")
				}
				name = u.Hostname()
				if resolved.ServerName != "" {
					name = resolved.ServerName
				}
			}
			if strings.ContainsAny(name, "\r\n") {
				return errors.New("context name must not contain newline characters")
			}
			if identityExchanged && resolved.Tenant != "" {
				if err := whoamiHoldsTenant(whoami, resolved.Tenant); err != nil {
					return err
				}
			}
			if resolved.Tenant == "" && len(whoami.Grants) == 1 {
				resolved.Tenant = whoami.Grants[0].Tenant
			}
			if resolved.Tenant == "" && len(whoami.Grants) == 0 {
				resolved.Tenant = whoami.OnlyTenant
			}
			// An address of the engine on this machine was trusted through its certificate
			// (localEngineTrust): the sign-in keeps that trust, as the form without --server does.
			if resolved.CACert == "" && len(resolved.PinSHA256) == 0 && !flags.insecure {
				if engine, serverName, ok := localEngineTrust(resolved.Server); ok {
					resolved.CACert = engine.caCert
					if resolved.ServerName == "" {
						resolved.ServerName = serverName
					}
				}
			}
			cfg, path, err := loadCLIConfig()
			if err != nil {
				return redactCoded(err, resolved.Token)
			}
			cfg.upsertContext(cliContext{
				Name:      name,
				Server:    resolved.Server,
				Token:     resolved.Token,
				Tenant:    resolved.Tenant,
				CACert:    resolved.CACert,
				PinSHA256: append([]string(nil), resolved.PinSHA256...),
				// Saved only for the server it was found for: localEngineFallback.
				TLSServerName: resolved.ServerName,
			})
			cfg.CurrentContext = name
			if err := writeCLIConfig(path, cfg); err != nil {
				return redactCoded(err, resolved.Token)
			}
			insecureNotPersisted := flags.insecure && resolved.CACert == "" && len(resolved.PinSHA256) == 0
			if err = renderOut(cmd, func(out io.Writer) error {
				_, werr := fmt.Fprintf(out, "Saved as context %q. The next commands use it.\n", safeCLIValue(name, resolved.Token))
				return werr
			}, authLoginResult{
				Validated:            true,
				Context:              safeCLIValue(name, resolved.Token),
				Server:               safeCLIValue(resolved.Server, resolved.Token),
				Tenant:               safeCLIValue(resolved.Tenant, resolved.Token),
				Actor:                safeCLIValue(firstNonEmptyCLI(whoami.Actor, whoami.DisplayName, whoami.UserID, whoami.Kind), resolved.Token),
				InsecureNotPersisted: insecureNotPersisted,
			}); err != nil {
				return err
			}
			// A CONTEXT THAT CANNOT BE USED MUST NOT REPORT ONLY SUCCESS.
			//
			// --insecure is deliberately NOT a field of cliContext: durably storing
			// "skip TLS verification" in a file is worse than typing it. But the
			// consequence was silent, and it lands on the DEFAULT first-run path —
			// `olivares quickstart` mints a self-signed certificate and says so, so
			// the first `auth login` an evaluator runs is very likely this one.
			//
			// Against a quickstart engine:
			//   $ olivares auth login --server https://127.0.0.1:8473 --token ... --insecure
			//   login validated; current context set to "127.0.0.1"      <- exit 0
			//   $ olivares status
			//   Error: Get "https://127.0.0.1:8473/status": tls: failed to verify
			//   certificate: x509: certificate signed by unknown authority   <- exit 6
			//
			// Every later command failed the same way, and nothing in either message
			// connected the second to the first: the x509 error is about a
			// certificate, and the operator's question is "what happened to my
			// login". Saying it here, once, at the moment the context is written, is
			// the only place that can name both halves.
			//
			// ONE condition drives BOTH the note and the DTO's
			// insecure_not_persisted field (computed above): a second copy of this
			// predicate is how the human note and the machine document would come to
			// disagree about whether the context is usable.
			if insecureNotPersisted {
				w := cmd.ErrOrStderr()
				fmt.Fprintf(w, "NOTE: --insecure applied to THIS command only — it is not saved in the context.\n")
				fmt.Fprintf(w, "      The context carries no CA certificate and no pin, so the next command will\n")
				fmt.Fprintf(w, "      fail TLS verification (exit 6, \"certificate signed by unknown authority\").\n")
				fmt.Fprintf(w, "      Either pass --insecure to each command, or re-run with --ca-cert <pem>\n")
				fmt.Fprintf(w, "      so the trust is stored once and every later command works.\n")
			}
			return nil
		},
	}
	flags.add(cmd)
	showConnectionFlags(cmd.Flags())
	cmd.Flags().StringVar(&contextName, "context", "", "context name to create or update (default: server hostname)")
	cmd.Flags().StringVar(&email, "email", "", "sign in with this account's password instead of a bearer token")
	cmd.Flags().StringVar(&password, "password", "", "password for --email (prefer --password-file: this form is visible in the process table)")
	cmd.Flags().StringVar(&passwordFile, "password-file", "", "read the password for --email from a file, or - for stdin")
	cmd.Flags().StringVar(&flags.totpCode, "totp-code", "", "the code of the account's authenticator app, or one of its recovery codes, when it signs in with a second factor")
	cmd.Flags().StringVar(&flags.totpCodeFile, "totp-code-file", "", "read the second-factor code from a file, or - for stdin")
	return cmd
}

// resolveLoginPassword reads the password through the house helper and warns about
// the flag form, which every process on the host can read out of /proc.
func resolveLoginPassword(cmd *cobra.Command, password, passwordFile string) (string, error) {
	pw, err := readSecretValue(cmd, password, passwordFile)
	if err != nil {
		return "", err
	}
	if password != "" {
		fmt.Fprintln(cmd.ErrOrStderr(),
			"WARNING: --password is visible in this host's process table; prefer --password-file (or - for stdin)")
	}
	return pw, nil
}

// passwordLogin exchanges email+password for an opaque SESSION credential.
//
// It refuses to run alongside an explicit --token for a reason that is not
// pedantry: the two are different credentials with different lifetimes and
// different authority, and silently preferring one would save a context the
// operator did not ask for. Say which one you mean.
func passwordLogin(cmd *cobra.Command, flags *authClientFlags, email, password string) (string, error) {
	email = strings.TrimSpace(email)
	if email == "" {
		return "", exitcode.New(exitcode.Usage, errors.New("--password/--password-file needs --email: whose password is it?"))
	}
	if password == "" {
		return "", exitcode.New(exitcode.Usage, errors.New(
			"--email needs a password: pass --password-file <file> (or - for stdin)"))
	}
	// AN EXPLICITLY EMPTY --token IS NOT A SECOND CREDENTIAL. The refusal is about
	// ambiguity — two credentials, one context to save — and `--token ""` states
	// the opposite: "use none of the inherited ones". The resolver documents that
	// exact meaning for an explicit empty value (cliconfig.go:38), so refusing it
	// here denied the one spelling an operator has for "ignore my environment",
	// which is precisely what somebody with a stale OLIVARES_TOKEN reaches for.
	if cmd.Flags().Changed("token") && strings.TrimSpace(flags.token) != "" {
		return "", exitcode.New(exitcode.Usage, errors.New(
			"--token and --email are two different credentials; pass one of them"))
	}
	if flags.tokenFile != "" {
		return "", exitcode.New(exitcode.Usage, errors.New(
			"--token-file and --email are two different credentials; pass one of them"))
	}
	client := bootstrapClient{flags: flags, surface: "login", anonymous: true, carriesSecret: true}
	raw, err := client.expect(cmd, http.MethodPost, authLoginPath,
		map[string]any{"email": email, "password": password}, http.StatusOK)
	if err != nil {
		return "", redactCoded(err, password)
	}
	var session authSessionResult
	if err := decodeBootstrapJSON("login", raw, &session); err != nil {
		return "", err
	}
	if session.MFARequired {
		if session.Token, session.ExpiresAt, err = secondFactorLogin(cmd, flags, client, session, password); err != nil {
			return "", err
		}
	}
	if session.Token == "" {
		return "", exitcode.New(exitcode.Server, errors.New("the engine accepted the password but returned no session"))
	}
	until := session.ExpiresAt
	if t, perr := time.Parse(time.RFC3339Nano, until); perr == nil {
		until = t.UTC().Format("2006-01-02 15:04 UTC")
	}
	fmt.Fprintf(cmd.ErrOrStderr(), "Signed in as %s until %s.\n",
		safeCLIValue(email, password), safeCLIValue(until, password))
	return session.Token, nil
}

// secondFactorLogin completes a sign-in that the account's second factor gates:
// the code of its authenticator app, or one of its recovery codes, from
// --totp-code-file, --totp-code or, at a terminal, asked for. It returns the session.
func secondFactorLogin(cmd *cobra.Command, flags *authClientFlags, client bootstrapClient, pending authSessionResult, password string) (token, expiresAt string, err error) {
	if pending.EnrolmentRequired {
		return "", "", sentence(exitcode.Auth,
			"This account must set up its authenticator app before it signs in. Sign in once in the browser, "+
				"set it up there, then sign in here again.")
	}
	if pending.MFAToken == "" {
		return "", "", exitcode.New(exitcode.Server, errors.New("the engine asked for a second factor but sent no challenge"))
	}
	code, err := secondFactorCode(cmd, flags)
	if err != nil {
		return "", "", err
	}
	body := map[string]any{"mfa_token": pending.MFAToken}
	if normalized := strings.NewReplacer(" ", "", "-", "").Replace(code); len(normalized) == 6 && strings.Trim(normalized, "0123456789") == "" {
		body["code"] = normalized
	} else {
		body["recovery_code"] = code
	}
	raw, status, _, err := client.do(cmd, http.MethodPost, authTOTPChallengePath, body, http.StatusOK, http.StatusUnauthorized)
	if err != nil {
		return "", "", redactCoded(err, password, code, pending.MFAToken)
	}
	if status == http.StatusUnauthorized {
		// A code the engine refused, not a session that ended: the generic 401
		// sentence would send the person to sign in again, which is what they did.
		var refusal struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(raw, &refusal)
		why := strings.TrimSpace(refusal.Error.Message)
		if why == "" {
			why = "The code was not accepted."
		} else if !strings.HasSuffix(why, ".") && !strings.HasSuffix(why, "!") && !strings.HasSuffix(why, "?") {
			why += "."
		}
		return "", "", sentence(exitcode.Auth, "%s Sign in again with a current code of the authenticator app, or one of the account's recovery codes.",
			safeCLIValue(why, password))
	}
	if status != http.StatusOK {
		return "", "", redactCoded(bootstrapHTTPError(status, raw), password, code, pending.MFAToken)
	}
	var session authSessionResult
	if err := decodeBootstrapJSON("login", raw, &session); err != nil {
		return "", "", err
	}
	return session.Token, session.ExpiresAt, nil
}

// secondFactorCode is the code that completes the sign-in: --totp-code-file (- reads
// standard input), else --totp-code, else asked for at a terminal. Without any of them
// the refusal says what to pass.
func secondFactorCode(cmd *cobra.Command, flags *authClientFlags) (string, error) {
	if flags.totpCodeFile != "" {
		code, err := readSecretValue(cmd, "", flags.totpCodeFile)
		if err != nil {
			return "", exitcode.New(exitcode.Usage, fmt.Errorf("read --totp-code-file %s: %w", flags.totpCodeFile, err))
		}
		if code = strings.TrimSpace(code); code == "" {
			return "", sentence(exitcode.Usage, "--totp-code-file %s holds no code.", flags.totpCodeFile)
		}
		return code, nil
	}
	if code := strings.TrimSpace(flags.totpCode); code != "" {
		return code, nil
	}
	in := cmd.InOrStdin()
	if !interactiveStdin(in) {
		return "", sentence(exitcode.Auth,
			"This account signs in with a second factor. Pass the code of its authenticator app, or one of "+
				"its recovery codes: --totp-code-file <file> (- reads standard input) or --totp-code <code>.")
	}
	fmt.Fprint(cmd.ErrOrStderr(), "Authenticator code (or a recovery code): ")
	code, err := readHiddenInput(in, bufio.NewReader(in))
	fmt.Fprintln(cmd.ErrOrStderr())
	if err != nil {
		return "", sentence(exitcode.Usage,
			"Could not read the code from this terminal (%v). Use --totp-code-file <file>.", err)
	}
	if code = strings.TrimSpace(code); code == "" {
		return "", sentence(exitcode.Usage, "A code is required: the account signs in with a second factor.")
	}
	return code, nil
}

// whoamiHoldsTenant checks an EXPLICIT --tenant against the identity that just
// signed in, and it is deliberately not an authorization decision — the engine
// makes those, and this cannot grant anything. It refuses to WRITE a context that
// is already known to be unusable, and it refuses only on positive evidence:
//
//   - a superadmin is cross-tenant, so any tenant is legitimate for it;
//   - an identity whose whoami reports no grants at all proves nothing, so the
//     value is kept and the engine gets to answer;
//   - only when whoami lists grants and the requested tenant is not among them is
//     the mismatch certain, and then saying so here beats a 403 three commands
//     later with nothing on screen linking the two.
func whoamiHoldsTenant(whoami authWhoamiResponse, tenant string) error {
	if whoami.Superadmin || len(whoami.Grants) == 0 {
		return nil
	}
	held := make([]string, 0, len(whoami.Grants))
	for _, grant := range whoami.Grants {
		if grant.Tenant == tenant {
			return nil
		}
		held = append(held, grant.Tenant)
	}
	return exitcode.New(exitcode.Usage, fmt.Errorf(
		"--tenant %s: this account holds no membership there (it holds: %s). "+
			"Saving that context would fail every later command with 403",
		safeCLIValue(tenant, ""), strings.Join(held, ", ")))
}

// saveSessionContext is the --save-context tail of `auth bootstrap`: sign in with
// the account just created and store the session, so the next command in a script
// is already authenticated. It goes through the SAME `auth login` code path rather
// than writing the config itself — a second writer of the client context is a
// second set of rules for it.
func saveSessionContext(cmd *cobra.Command, flags *authClientFlags, contextName, email, password, tenant string) error {
	resolved, err := flags.resolve(cmd)
	if err != nil {
		return redactCoded(err, password)
	}
	token, err := passwordLogin(cmd, flags, email, password)
	if err != nil {
		return err
	}
	resolved.Token = token
	// THE TENANT IS THE ONE SETUP JUST CREATED, not the one the environment or a
	// previous context happened to name. This used to prefer the ambient value and
	// fall back to setup's only when it was empty, so a machine with OLIVARES_TENANT
	// still set from an earlier install saved the brand-new superadmin against a
	// tenant it has no membership in. An explicit --tenant still wins: that is the
	// operator saying it on purpose.
	if !cmd.Flags().Changed("tenant") {
		resolved.Tenant = tenant
	}
	// AND THE SESSION IS VALIDATED BEFORE IT IS STORED. The comment above says this
	// goes through the same path as `auth login`; it did not — it wrote the config
	// directly, skipping the whoami check that is the whole reason `auth login`
	// exists ("No credential is saved unless the server accepts it"). Two writers,
	// two sets of rules. This one now runs the same check.
	if _, err := fetchAuthWhoami(cmd.Context(), resolved, flags, cmd.ErrOrStderr()); err != nil {
		return redactCoded(err, password, token)
	}
	name := strings.TrimSpace(contextName)
	if name == "" {
		u, perr := url.Parse(resolved.Server)
		if perr != nil || u.Hostname() == "" {
			return errors.New("cannot derive a context name from the server; pass --context")
		}
		name = u.Hostname()
	}
	if strings.ContainsAny(name, "\r\n") {
		return errors.New("context name must not contain newline characters")
	}
	cfg, path, err := loadCLIConfig()
	if err != nil {
		return redactCoded(err, resolved.Token)
	}
	cfg.upsertContext(cliContext{
		Name:      name,
		Server:    resolved.Server,
		Token:     resolved.Token,
		Tenant:    resolved.Tenant,
		CACert:    resolved.CACert,
		PinSHA256: append([]string(nil), resolved.PinSHA256...),
		// The name the local engine's certificate is checked as (localEngineFallback).
		TLSServerName: resolved.ServerName,
	})
	cfg.CurrentContext = name
	if err := writeCLIConfig(path, cfg); err != nil {
		return redactCoded(err, resolved.Token)
	}
	_, err = fmt.Fprintf(cmd.ErrOrStderr(), "Saved as context %q (tenant %s). The next commands use it.\n",
		safeCLIValue(name, resolved.Token), safeCLIValue(resolved.Tenant, resolved.Token))
	return err
}

func newAuthLogoutCmd() *cobra.Command {
	var (
		contextName string
		purge       bool
		insecure    bool
	)
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "delete"},
		Use:         "logout",
		Short:       "Sign out: end the sign-in on the engine and remove it from this computer",
		Long: "End the selected or named client context's sign-in on the engine, then remove its\n" +
			"token while preserving its server, tenant and TLS trust settings. When the engine\n" +
			"cannot end it, the token is still removed here and a warning says the sign-in stays\n" +
			"valid on the engine. Pass --purge to delete the whole context; purging the current\n" +
			"context leaves no context selected.",
		Example: `  olivares auth logout
  olivares auth logout --context lab
  olivares auth logout --context retired --purge`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, path, err := loadCLIConfig()
			if err != nil {
				return err
			}
			name := strings.TrimSpace(contextName)
			if name == "" {
				name = cfg.CurrentContext
			}
			if name == "" {
				// The same lead and exit code as every "not signed in" refusal.
				return sentence(exitcode.Usage, "Not signed in: there is no saved sign-in to remove.")
			}
			saved, ok := cfg.context(name)
			if !ok {
				return exitcode.New(exitcode.NotFound, fmt.Errorf("client context %q does not exist", name))
			}
			if saved.Token != "" {
				if err := endEngineSignIn(cmd.Context(), saved, insecure, cmd.ErrOrStderr()); err != nil {
					fmt.Fprintf(cmd.ErrOrStderr(),
						"WARNING: the engine did not end this sign-in (%s); it is still valid on the engine until it expires or is revoked.\n",
						safeCLIValue(err.Error(), saved.Token))
				}
			}
			if purge {
				cfg.removeContext(name)
			} else {
				for i := range cfg.Contexts {
					if cfg.Contexts[i].Name == name {
						cfg.Contexts[i].Token = ""
						break
					}
				}
			}
			if err := writeCLIConfig(path, cfg); err != nil {
				return err
			}
			action := "token removed from"
			if purge {
				action = "purged"
			}
			return renderOut(cmd, func(out io.Writer) error {
				_, werr := fmt.Fprintf(out, "%s client context %q\n", action, safeCLIValue(name, ""))
				return werr
			}, authLogoutResult{Context: safeCLIValue(name, ""), Purged: purge})
		},
	}
	cmd.Flags().StringVar(&contextName, "context", "", "context to log out (default: current context)")
	cmd.Flags().BoolVar(&purge, "purge", false, "delete the entire context instead of only its token")
	cmd.Flags().BoolVar(&insecure, "insecure", false, "skip TLS certificate verification (DANGEROUS; development only)")
	return cmd
}

// endEngineSignIn revokes a saved context's sign-in on the engine
// (POST /v1/auth/logout) with the context's own server, token and TLS trust. A 401
// counts as ended: the engine already refuses the token. An API token is not a
// session, so the engine answers 400 and the token stays valid there, as it should.
func endEngineSignIn(ctx context.Context, c cliContext, insecure bool, stderr io.Writer) error {
	client, headers, err := cliTransport(cliTransportOptions{
		Resolved: cliResolvedConfig{Server: c.Server, Token: c.Token, CACert: c.CACert, PinSHA256: c.PinSHA256},
		Insecure: insecure, Stderr: stderr,
	})
	if err != nil {
		return redactCodedServer(err, c.Token)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Server+"/v1/auth/logout", nil)
	if err != nil {
		return redactCoded(err, c.Token)
	}
	req.Header = headers.Clone()
	resp, err := cliDo(client, req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusUnauthorized {
		return nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	return errors.New(describeAPIRefusal(resp.StatusCode, body))
}

func newAuthStatusCmd() *cobra.Command {
	var flags authClientFlags
	cmd := &cobra.Command{
		Annotations: map[string]string{"changes_data": "read"},
		Use:         "status",
		Short:       "Show the effective CLI identity and authentication context",
		Long: "Resolve the effective server, token and tenant, call GET /v1/auth/whoami, and\n" +
			"print the actor, effective tenant, role, server and active context. The bearer\n" +
			"token is always redacted and is never written in full to command output.",
		Example: `  olivares auth status
  olivares auth status --server https://olivares.example.com --token-file ./token --tenant tenant-a`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runAuthStatus(cmd, &flags) },
	}
	flags.add(cmd)
	return cmd
}

// runAuthStatus is `auth status` and `account show`: who this CLI is signed in as.
func runAuthStatus(cmd *cobra.Command, flags *authClientFlags) error {
	resolved, err := flags.resolve(cmd)
	if err != nil {
		return redactCoded(err, flags.effectiveToken())
	}
	if resolved.Server == "" {
		return notSignedIn("--server", "OLIVARES_SERVER_URL")
	}
	if resolved.Token == "" {
		return notSignedIn("--token-file", "OLIVARES_TOKEN")
	}
	whoami, err := fetchAuthWhoami(cmd.Context(), resolved, flags, cmd.ErrOrStderr())
	if err != nil {
		return err
	}
	tenant, role := effectiveWhoamiGrant(whoami, resolved.Tenant)
	actor := whoami.Actor
	if actor == "" {
		actor = firstNonEmptyCLI(whoami.DisplayName, whoami.UserID, whoami.Kind)
	}
	if role == "" && whoami.Superadmin {
		role = "superadmin"
	}
	contextDisplay := resolved.ContextName
	if contextDisplay == "" {
		contextDisplay = "<none>"
	}
	if tenant == "" {
		tenant = "<none>"
	}
	if role == "" {
		role = "<none>"
	}
	// The global -o/--output flag is honored here: `auth status -o json` is
	// JSON, so a caller piping it to jq never gets a parse error from a
	// command that reported success.
	//
	// The token stays redacted in BOTH forms: the redaction happens here, on
	// the value, not in the text formatter.
	lines := [][2]string{
		{"ACTOR", actor},
		{"TENANT", tenant},
		{"ROLE", role},
		{"SERVER", resolved.Server},
		{"CONTEXT", contextDisplay},
		{"TOKEN", redactCLIToken(resolved.Token)},
	}
	payload := make(map[string]string, len(lines))
	for _, line := range lines {
		payload[strings.ToLower(line[0])] = safeCLIValue(line[1], resolved.Token)
	}
	return renderOut(cmd, func(out io.Writer) error {
		for _, line := range lines {
			if _, err := fmt.Fprintf(out, "%s\t%s\n", line[0], safeCLIValue(line[1], resolved.Token)); err != nil {
				return err
			}
		}
		return nil
	}, payload)
}

func newAuthUseContextCmd() *cobra.Command {
	return &cobra.Command{
		Annotations: map[string]string{"changes_data": "write"},
		Use:         "use-context <name>",
		Short:       "Select the current CLI client context",
		Long: "Select a named client context for subsequent commands. This command is intentionally\n" +
			"under auth: the top-level `olivares config` tree owns engine configuration and\n" +
			"cannot also represent saved sign-in state without a command collision.",
		Example: "  olivares auth use-context production",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, path, err := loadCLIConfig()
			if err != nil {
				return err
			}
			name := args[0]
			if _, ok := cfg.context(name); !ok {
				return exitcode.New(exitcode.NotFound, fmt.Errorf("client context %q does not exist", name))
			}
			cfg.CurrentContext = name
			if err := writeCLIConfig(path, cfg); err != nil {
				return err
			}
			return renderOut(cmd, func(out io.Writer) error {
				_, werr := fmt.Fprintf(out, "current context set to %q\n", safeCLIValue(name, ""))
				return werr
			}, authUseContextResult{CurrentContext: safeCLIValue(name, "")})
		},
	}
}

func (f *authClientFlags) add(cmd *cobra.Command) {
	cmd.Flags().StringVar(&f.server, "server", "", "the engine's address, https://<host>:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in)")
	cmd.Flags().StringVar(&f.token, "token", "", "API bearer token (prefer --token-file: this form is visible in the process table and in shell history; default $OLIVARES_TOKEN, then current context)")
	cmd.Flags().StringVar(&f.tokenFile, "token-file", "", "read the API bearer token from a file, or - for stdin")
	cmd.Flags().BoolVar(&f.allowCleartext, "allow-cleartext", false, "allow sending the credential to a non-loopback host over plain HTTP (DANGEROUS: it travels readable)")
	cmd.Flags().StringVar(&f.tenant, "tenant", "", "tenant id (default $OLIVARES_TENANT, then current context)")
	cmd.Flags().StringVar(&f.caCert, "ca-cert", "", "PEM file containing an additional trusted root CA (default: current context)")
	cmd.Flags().StringArrayVar(&f.pins, "pin-sha256", nil, "trusted leaf SPKI SHA-256 pin, base64 or hex, repeatable; the engine prints it as pin_sha256 on the line reporting its certificate (default: current context)")
	cmd.Flags().BoolVar(&f.insecure, "insecure", false, "skip TLS certificate verification (DANGEROUS; development only)")
	cmd.Flags().DurationVar(&f.timeout, "timeout", defaultCLIRequestTimeout, "request timeout")
	hideConnectionFlags(cmd.Flags())
}

// resolutionOptions builds the resolution inputs for one command invocation. It
// returns an error because --token-file has to be READ, and a file that does not
// exist (or an empty one) is a usage failure the caller must not paper over by
// falling back to the environment: that would answer "the file you named is
// unreadable" by silently using a different credential.
func (f *authClientFlags) resolutionOptions(cmd *cobra.Command) (cliResolutionOptions, error) {
	token, tokenExplicit, err := f.resolveToken(cmd)
	if err != nil {
		return cliResolutionOptions{}, err
	}
	return cliResolutionOptions{
		Server:            f.server,
		Token:             token,
		Tenant:            f.tenant,
		CACert:            f.caCert,
		PinSHA256:         append([]string(nil), f.pins...),
		ServerExplicit:    cmd.Flags().Changed("server"),
		TokenExplicit:     tokenExplicit,
		TenantExplicit:    cmd.Flags().Changed("tenant"),
		CACertExplicit:    cmd.Flags().Changed("ca-cert"),
		PinsExplicit:      cmd.Flags().Changed("pin-sha256"),
		SkipLocalOperator: f.signIn,
	}, nil
}

// resolveToken shares file/stdin caching and explicit-token precedence across CLI clients.
func (f *authClientFlags) resolveToken(cmd *cobra.Command) (string, bool, error) {
	token, tokenExplicit := f.token, cmd.Flags().Changed("token")
	if f.tokenFile != "" {
		if tokenExplicit && f.token != "" {
			return "", false, exitcode.New(exitcode.Usage, errors.New(
				"--token and --token-file are two spellings of one credential; pass one of them"))
		}
		value, err := f.readTokenFile(cmd)
		if err != nil {
			return "", false, err
		}
		token, tokenExplicit = value, true
	} else if tokenExplicit && f.token != "" {
		f.warnTokenInArgv(cmd)
	}
	return token, tokenExplicit, nil
}

// resolve is resolutionOptions + resolveCLIConfig, the pair every caller needs.
// It exists so that a new fallible step in the resolution (the token file, today)
// is added in ONE place instead of at nine call sites that could each forget it.
func (f *authClientFlags) resolve(cmd *cobra.Command) (cliResolvedConfig, error) {
	opts, err := f.resolutionOptions(cmd)
	if err != nil {
		return cliResolvedConfig{}, err
	}
	resolved, err := resolveCLIConfig(opts)
	if err != nil {
		return resolved, err
	}
	return f.withLocalEngine(resolved, opts), nil
}

// withLocalEngine fills an unresolved server with the engine on this host.
func (f *authClientFlags) withLocalEngine(resolved cliResolvedConfig, opts cliResolutionOptions) cliResolvedConfig {
	resolved, origin := localEngineFallback(resolved, opts.ServerExplicit)
	if origin != "" {
		f.localOrigin = origin
	}
	return resolved
}

// localEngineFallback fills an unresolved, not explicitly named server with the
// engine on this host, trusted through the certificate it generated unless a CA or
// a pin was given, and returns the origin it used ("" when none). The caller may send
// a password or a token there, so the engine comes from localEngineFor.
func localEngineFallback(resolved cliResolvedConfig, serverExplicit bool) (cliResolvedConfig, string) {
	if resolved.Server != "" || serverExplicit {
		return resolved, ""
	}
	origin, crt, serverName := localEngineFor()
	if origin == "" {
		return resolved, ""
	}
	resolved.Server, resolved.ServerName = origin, serverName
	if resolved.CACert == "" && len(resolved.PinSHA256) == 0 {
		resolved.CACert = crt
	}
	return resolved, origin
}

func (f *authClientFlags) readTokenFile(cmd *cobra.Command) (string, error) {
	if f.tokenFileRead {
		return f.tokenFileValue, nil
	}
	raw, err := readSecretValue(cmd, "", f.tokenFile)
	if err != nil {
		return "", exitcode.New(exitcode.Usage, fmt.Errorf("read --token-file %s: %w", f.tokenFile, err))
	}
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", exitcode.New(exitcode.Usage, fmt.Errorf(
			"--token-file %s supplied no token; a bearer is required", f.tokenFile))
	}
	if strings.ContainsAny(value, "\r\n") {
		// Still refused, as resolveCLIConfig refuses any token with a line break (and
		// with the same exit code), but saying why: the file people reach for here is the
		// engine's <data-dir>/operator.token, which holds its token and then its tenant.
		return "", fmt.Errorf("--token-file %s holds more than one line; it must hold the API token alone. "+
			"The engine's operator.token is not a token file: as the account that owns the data directory, run the "+
			"command without --token-file (on a package installation: sudo -u olivares olivares <command>); any other "+
			"account signs in once with: olivares login", f.tokenFile)
	}
	f.tokenFileValue, f.tokenFileRead = value, true
	return value, nil
}

// warnTokenInArgv says out loud what `--token <secret>` costs, exactly as
// --password and --setup-token already do (cmd_auth.go:157, :365, cmd_users.go:226).
//
// THE BEARER WAS THE ONE SECRET THIS CLI TOOK IN ARGV WITHOUT SAYING SO. The two
// next to it warned; the longest-lived credential of the three did not, and it is
// the one an operator pastes most often — into a shell that writes it to history,
// in a process whose command line every other process on the host can read out of
// /proc. Adding --token-file gave that operator somewhere to go; the flag stays
// (scripts and the docs use it, and removing a working spelling is not a fix), so
// the warning is what turns the file form from an option nobody notices into the
// one the CLI actually asks for.
//
// It is a warning and not a refusal because a bearer in argv is a real, sometimes
// unavoidable workflow, and because stderr is where this belongs: stdout stays
// machine-readable and the exit code is untouched.
//
// --token is deprecated (CLI audit of 09b): no help lists it, login's included, and
// this line says so. It keeps working; --token-file is the form the CLI documents.
func (f *authClientFlags) warnTokenInArgv(cmd *cobra.Command) {
	if f.warnedTokenArgv {
		return
	}
	f.warnedTokenArgv = true
	fmt.Fprintln(cmd.ErrOrStderr(), cliTokenArgvWarning)
}

// cliTokenArgvWarning is a constant because a test asserts stderr EXACTLY. The
// SARIF export contract is "stdout is the document, stderr is empty unless
// something is wrong" (cmd_findings_test.go), and this line is the one thing that
// may now legitimately appear there. Naming it keeps that test an exact-match
// assertion — strictly stronger than the "want empty" it replaced for that input —
// instead of a substring check that any rewording would quietly loosen.
const cliTokenArgvWarning = "WARNING: --token is deprecated: it puts the bearer in this host's process table " +
	"and in your shell history; use --token-file <file> (or - for stdin)"

// effectiveToken is the bearer this invocation will actually send, as far as the
// FLAGS know it. Redaction helpers take it so that a token read from a file is
// scrubbed out of an error exactly like one typed on the command line.
func (f *authClientFlags) effectiveToken() string {
	if f.tokenFileRead {
		return f.tokenFileValue
	}
	return f.token
}

func fetchAuthWhoami(ctx context.Context, resolved cliResolvedConfig, flags *authClientFlags, stderr io.Writer) (authWhoamiResponse, error) {
	client, headers, err := cliTransport(cliTransportOptions{
		Resolved: resolved, Insecure: flags.insecure, Timeout: flags.timeout, Stderr: stderr,
		AllowCleartext: flags.allowCleartext,
	})
	if err != nil {
		return authWhoamiResponse{}, redactCodedServer(err, resolved.Token)
	}
	return readAuthWhoami(ctx, client, resolved.Server, headers)
}

// readAuthWhoami is GET /v1/auth/whoami with a client and headers the caller already has.
func readAuthWhoami(ctx context.Context, client *http.Client, server string, headers http.Header) (authWhoamiResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server+"/v1/auth/whoami", nil)
	if err != nil {
		return authWhoamiResponse{}, redactCoded(err, strings.TrimPrefix(headers.Get("Authorization"), "Bearer "))
	}
	req.Header = headers.Clone()
	resp, err := cliSend(client, req)
	if err != nil {
		return authWhoamiResponse{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return authWhoamiResponse{}, exitcode.New(exitcode.Auth, fmt.Errorf("authentication rejected by server (HTTP %d)", resp.StatusCode))
	}
	if resp.StatusCode != http.StatusOK {
		err := fmt.Errorf("%s", describeAPIRefusal(resp.StatusCode, nil))
		if resp.StatusCode >= 500 {
			return authWhoamiResponse{}, exitcode.New(exitcode.Server, err)
		}
		return authWhoamiResponse{}, err
	}
	var out authWhoamiResponse
	dec := json.NewDecoder(io.LimitReader(resp.Body, 1<<20))
	if err := dec.Decode(&out); err != nil {
		return authWhoamiResponse{}, exitcode.New(exitcode.Server, fmt.Errorf("decode whoami response: %w", err))
	}
	return out, nil
}

func effectiveWhoamiGrant(whoami authWhoamiResponse, requested string) (string, string) {
	if requested != "" {
		for _, grant := range whoami.Grants {
			if grant.Tenant == requested {
				return requested, grant.Role
			}
		}
		return requested, ""
	}
	if len(whoami.Grants) == 1 {
		return whoami.Grants[0].Tenant, whoami.Grants[0].Role
	}
	return "", ""
}

func redactCLIToken(token string) string {
	if token == "" {
		return "<none>"
	}
	if len(token) <= 4 {
		return "<redacted>"
	}
	prefix := ""
	if i := strings.IndexByte(token, '_'); i >= 0 && i < 8 {
		prefix = token[:i+1]
	}
	return prefix + "…" + token[len(token)-4:]
}

// redactCLISecrets scrubs one or more secrets out of a MESSAGE and hands back a
// STRING. That return type is the point of this function, not a matter of taste.
//
// It used to be `redactCoded(err error, token string) error`, and in that
// shape 19 of its 20 callers destroyed the classification of the error they were
// redacting: errors.New rebuilds a plain error, so the exitcode.coded that
// cliTransport or httpErr attached does not survive it (exitcode.From walks the
// chain with errors.As), and the caller either fell back to the generic 1 or
// pinned whatever constant it had copied from its neighbor. Four of those
// losses were reachable on this tree — the plain-HTTP credential refusal
// (clitransport.go:201) is exit 2, "your invocation is unsafe", and it reached
// the operator's script as exit 6, "the plane is down".
//
// Nothing about the redaction changed; what changed is that a string cannot be
// returned where an error is expected, so the defective form does not compile.
// The only redactors that hand back an error are redactCoded and
// redactCodedServer (bootstrapclient.go), and both read the exit code BEFORE
// they rebuild anything.
//
// An empty secret is skipped, not treated as a match: a caller whose bearer came
// from a client context rather than a flag passes "" here, and replacing every
// empty string in the message would redact the message itself.
// minRedactableCredential is the floor below which substituting DESTROYS the text
// instead of protecting it. With a two-character token,
// "no server: set --server, OLIVARES_SERVER_URL, or an active client context" becomes
//
//	no server: se<redacted> --server, OLIVARES_SERVER_URL, or an ac<redacted>ive clien<redacted> con<redacted>ex<redacted>
//
// — unreadable, and it gives away the secret's length at every occurrence. One
// shared scrubber keeps every CLI path protecting the same way.
//
// The floor is 12 because of what the plane EMITS: core/auth/credential.go mints
// `<prefix>_<selector>_<secret>` at 4 + 26 + 52 = 84 characters, so no real
// credential comes near 12 and none falls into the retention branch.
const minRedactableCredential = 12

// Below the floor the branch does not `continue` (skipping the substitution would
// print the secret VERBATIM, and passwords reach this function): it WITHHOLDS the
// whole message. The secret is never printed, and its length does not leak through
// the number of `<redacted>` marks.
func redactCLISecrets(msg string, secrets ...string) string {
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		if !strings.Contains(msg, secret) {
			continue
		}
		// Withhold, do not shred: a secret too short to replace without wrecking the
		// message is answered by saying WHY it cannot be read, not by leaving noise.
		if len(secret) < minRedactableCredential {
			return fmt.Sprintf("message withheld: it contains the %d-character value supplied as "+
				"the credential, which is too short to remove without destroying the text; re-run "+
				"with the real credential to read it", len(secret))
		}
		msg = strings.ReplaceAll(msg, secret, "<redacted>")
	}
	return msg
}

func safeCLIValue(value, token string) string {
	if token != "" {
		value = strings.ReplaceAll(value, token, redactCLIToken(token))
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, value)
}

func firstNonEmptyCLI(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func (f *authClientFlags) addPersistent(cmd *cobra.Command) {
	cmd.PersistentFlags().StringVar(&f.server, "server", "", "the engine's address, https://<host>:8443 (default $OLIVARES_SERVER_URL, then the saved sign-in)")
	cmd.PersistentFlags().StringVar(&f.token, "token", "", "API bearer token (prefer --token-file: this form is visible in the process table and in shell history; default $OLIVARES_TOKEN, then current context)")
	cmd.PersistentFlags().StringVar(&f.tokenFile, "token-file", "", "read the API bearer token from a file, or - for stdin")
	cmd.PersistentFlags().BoolVar(&f.allowCleartext, "allow-cleartext", false, "allow sending the credential to a non-loopback host over plain HTTP (DANGEROUS: it travels readable)")
	cmd.PersistentFlags().StringVar(&f.tenant, "tenant", "", "tenant id (default $OLIVARES_TENANT, then current context)")
	cmd.PersistentFlags().StringVar(&f.caCert, "ca-cert", "", "PEM file containing an additional trusted root CA (default: current context)")
	cmd.PersistentFlags().StringArrayVar(&f.pins, "pin-sha256", nil, "trusted leaf SPKI SHA-256 pin, base64 or hex, repeatable; the engine prints it as pin_sha256 on the line reporting its certificate (default: current context)")
	cmd.PersistentFlags().BoolVar(&f.insecure, "insecure", false, "skip TLS certificate verification (DANGEROUS; development only)")
	cmd.PersistentFlags().DurationVar(&f.timeout, "timeout", defaultCLIRequestTimeout, "request timeout")
	hideConnectionFlags(cmd.PersistentFlags())
}
