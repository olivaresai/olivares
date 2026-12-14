// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/envconfig"
)

// tlsCertFile is the certificate the engine generated in its data directory.
const tlsCertFile = "tls.crt"

// servedCertFile is the chain the engine serves, which it publishes in its data
// directory whenever it loads one (secure.NewCertificateLoaderWithPublicCertificate):
// the pair the operator gave with --tls-cert/--tls-key as much as its own. tls.crt is
// not that chain under an operator's pair (a postgres-prod setup requires one).
var servedCertFile = filepath.Join("public", tlsCertFile)

// localEngine is the engine this host's data directory recorded: the origin
// `quickstart`/`serve` wrote to console.json (the one `first-boot` and `doctor`
// read) and, for TLS, the certificate it generated. It returns "" when this host
// has no recorded engine. It reads the account's data directory (accountDataDir:
// never one a cloned repository planted under the working directory, which could
// point the CLI at another host) and takes the files as they are, so it serves only
// callers that send no credential (readyz, the anonymous status, the local context
// check); a caller that sends one uses localEngineFor.
//
// Measured 2026-10-01 (HU J8): signing in on the engine's own host needed
// --server and --ca-cert, and the first try failed with a raw x509 error.
func localEngine() (origin, caCert, serverName string) {
	dir, err := engineDataDir()
	if err != nil {
		return "", "", ""
	}
	if origin, caCert, serverName = localEngineAt(dir, nil); origin != "" {
		return origin, caCert, serverName
	}
	return packagedRuntimeEngine()
}

// localEngineFor is the engine a caller about to send a credential (a typed password,
// a token from the environment) may reach without --server: the one recorded in the
// account's data directory (accountDataDir: never one under the working directory,
// which a cloned repository can plant), and only while that directory and its console
// state and certificate are safe from other accounts (readDataDirFile). The owner may
// be another account, as when an administrator signs in on the host of an engine that
// runs as its own user.
func localEngineFor() (origin, caCert, serverName string) {
	engine := localServedEngineFor()
	return engine.origin, engine.caCert, engine.serverName
}

// localServedEngineFor is localEngineFor's engine, whole: what a caller that checks an address
// against it (localEngineTrust) needs as well.
func localServedEngineFor() servedEngine {
	dir, err := engineDataDir()
	if err != nil {
		return servedEngine{}
	}
	if engine := servedEngineAt(dir, func(name string) ([]byte, error) {
		return readDataDirFile(dir, name, accountFileNotWritable, anyDirOwner)
	}); engine.origin != "" {
		return engine
	}
	return packagedRuntimeServedEngine()
}

// localEngineAt is the engine the data directory dir recorded (servedEngineAt).
func localEngineAt(dir string, read func(name string) ([]byte, error)) (origin, caCert, serverName string) {
	engine := servedEngineAt(dir, read)
	return engine.origin, engine.caCert, engine.serverName
}

// servedEngine is the engine a data directory recorded, as a CLI that reaches it needs it.
type servedEngine struct {
	// origin is the listener the engine recorded, on this host.
	origin string
	// caCert is the file its certificate is trusted through: the chain it serves
	// (servedCertFile), or tls.crt from an engine that publishes none.
	caCert string
	// serverName is the name that certificate is checked against when it is not the
	// listener's address (servedEngineAt).
	serverName string
	// declared is the host of the address the engine declared (Settings › Server address,
	// --public-url), or "": with the listener, the only names that are this engine
	// (namesLocalEngine). A name the certificate merely lists is not: a certificate for
	// several hosts (HA, a shared company certificate) lists other servers too.
	declared string
	// names are the names and addresses the served certificate lists by name, not by
	// wildcard: the name it is checked as is one of them when nothing was declared.
	names []string
	// leaf is the served certificate, or nil: what localEngineTrust checks an address against.
	leaf *x509.Certificate
}

// servedEngineAt is the engine the data directory dir recorded. A nil read takes the
// files as they are; otherwise read is the check the caller trusts, and a certificate
// present but refused by it drops the engine.
//
// The CLI dials the listener, which keeps it off the host's resolver, and checks the
// certificate as serverName when that certificate does not cover the listener's
// address: the server's declared address (Settings › Server address, --public-url),
// which the company's certificate or the server's own authority names after J1 step 4;
// or, when the server declared none, as a name the served certificate lists, as when
// the operator's --tls-cert names the server and not 127.0.0.1. Either way the trust
// is the chain the data directory holds, never a certificate for anything else.
func servedEngineAt(dir string, read func(name string) ([]byte, error)) servedEngine {
	checked := read != nil
	if !checked {
		read = func(name string) ([]byte, error) { return os.ReadFile(filepath.Join(dir, name)) }
	}
	body, err := read(consoleStateFile)
	if err != nil {
		return servedEngine{}
	}
	state, err := parseConsoleState(dir, body)
	if err != nil {
		return servedEngine{}
	}
	engine := servedEngine{origin: doctorOriginFromConsoleState(state)}
	if !strings.HasPrefix(engine.origin, "https://") {
		return engine
	}
	var leaf *x509.Certificate
	for _, name := range []string{servedCertFile, tlsCertFile} {
		raw, err := read(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			if checked {
				// A certificate the caller cannot vouch for would trust whatever answers.
				return servedEngine{}
			}
			continue
		}
		engine.caCert = filepath.Join(dir, name)
		if block, _ := pem.Decode(raw); block != nil && block.Type == "CERTIFICATE" {
			leaf, _ = x509.ParseCertificate(block.Bytes)
		}
		break
	}
	engine.serverName = declaredServerName(state)
	engine.declared = engine.serverName
	if leaf == nil {
		return engine
	}
	engine.leaf = leaf
	for _, name := range leaf.DNSNames {
		if !strings.Contains(name, "*") {
			engine.names = append(engine.names, name)
		}
	}
	for _, ip := range leaf.IPAddresses {
		engine.names = append(engine.names, ip.String())
	}
	if u, err := url.Parse(engine.origin); err == nil {
		listenerCovered := leaf.VerifyHostname(u.Hostname()) == nil
		if engine.serverName != "" && leaf.VerifyHostname(engine.serverName) != nil && listenerCovered {
			// The served certificate already covers the dialed loopback listener
			// (for example, a name-constrained local CA that cannot sign a
			// later-declared OLIVARES_PUBLIC_URL). Verify against the dialed
			// listener rather than forcing an uncovered declared name.
			engine.serverName = ""
		} else if engine.serverName == "" && !listenerCovered && len(engine.names) > 0 {
			engine.serverName = engine.names[0]
		}
	}
	return engine
}

// declaredServerName is the host of the address the engine declared and served HTTPS
// under, or "" when it declared none, or a loopback one its listener already is.
func declaredServerName(state consoleState) string {
	if !state.Declared || state.Insecure {
		return ""
	}
	u, err := url.Parse(strings.TrimSpace(state.Browse))
	if err != nil || u.Scheme != "https" {
		return ""
	}
	host := u.Hostname()
	if host == "" || isLoopbackCLIHost(host) {
		return ""
	}
	return host
}

// packagedDataDir is the data directory of the packages' service
// (packaging/systemd/olivares.service: serve --data-dir=/var/lib/olivares). A variable
// so a test can stand one up.
var packagedDataDir = "/var/lib/olivares"

// packagedRuntimeDir is the world-readable runtime discovery directory of the
// packages' systemd service (RuntimeDirectory=olivares, RuntimeDirectoryMode=0755).
// It holds only non-secret discovery files (console.json and tls.crt) owned by the
// service account, so non-root administrators on the same host can run `olivares login`
// without widening /var/lib/olivares. A variable so tests can stand one up.
var packagedRuntimeDir = "/run/olivares"

// packagedRuntimeEngine reads the packaged engine's runtime discovery directory when
// OLIVARES_DATA_DIR is unset and the caller could not read console.json from the
// account or packaged data directory. It trusts packagedRuntimeDir only when
// packagedDataDir exists as a safe directory and packagedRuntimeDir is a real
// directory (never a symlink) owned by that exact same account and unwritable by
// anyone else. Never used for localOperatorEngine.
func packagedRuntimeEngine() (origin, caCert, serverName string) {
	engine := packagedRuntimeServedEngine()
	return engine.origin, engine.caCert, engine.serverName
}

// packagedRuntimeServedEngine is packagedRuntimeEngine's engine, whole.
func packagedRuntimeServedEngine() servedEngine {
	if envconfig.Get("OLIVARES_DATA_DIR") != "" {
		return servedEngine{}
	}
	pkgInfo, err := os.Lstat(packagedDataDir)
	if err != nil || !pkgInfo.IsDir() || pkgInfo.Mode().Perm()&accountFileNotWritable != 0 {
		return servedEngine{}
	}
	pkgOwner, known := infoOwner(pkgInfo)
	if !known {
		return servedEngine{}
	}
	rtInfo, err := os.Lstat(packagedRuntimeDir)
	if err != nil || !rtInfo.IsDir() {
		return servedEngine{}
	}
	return servedEngineAt(packagedRuntimeDir, func(name string) ([]byte, error) {
		return readDataDirFile(packagedRuntimeDir, name, accountFileNotWritable, pkgOwner)
	})
}

// packagedDataDirUnreadable reports whether the packaged data directory exists on
// this host but this account cannot read its console state (for example, on an older
// unit before /run/olivares discovery is active).
func packagedDataDirUnreadable() bool {
	if envconfig.Get("OLIVARES_DATA_DIR") != "" {
		return false
	}
	info, err := os.Lstat(packagedDataDir)
	if err != nil || !info.IsDir() {
		return false
	}
	_, err = os.Stat(filepath.Join(packagedDataDir, consoleStateFile))
	return errors.Is(err, fs.ErrPermission)
}

// runtimeDiscoveryDir returns the runtime directory where serve publishes non-secret
// local discovery metadata (console.json and tls.crt), or "" when none is configured.
func runtimeDiscoveryDir(dataDir string) string {
	if env := strings.TrimSpace(os.Getenv("RUNTIME_DIRECTORY")); env != "" {
		if first, _, _ := strings.Cut(env, ":"); first != "" && isOwnedRuntimeDir(first) {
			return first
		}
		return ""
	}
	if filepath.Clean(dataDir) == filepath.Clean(packagedDataDir) && isOwnedRuntimeDir(packagedRuntimeDir) {
		return packagedRuntimeDir
	}
	return ""
}

func isOwnedRuntimeDir(dir string) bool {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&accountFileNotWritable != 0 {
		return false
	}
	owner, known := infoOwner(info)
	return known && owner == os.Geteuid()
}

// engineDataDir is the data directory of the engine on this host, for a CLI that
// reaches it: OLIVARES_DATA_DIR when set, else the account's own data directory when an
// engine recorded itself there, else the packaged service's when one did there and this
// account can read it (root, and the service's own account, after a package install).
// What a caller may trust in it is still decided by its own read (localEngineAt).
func engineDataDir() (string, error) {
	dir, err := accountDataDir()
	if err != nil || envconfig.Get("OLIVARES_DATA_DIR") != "" {
		return dir, err
	}
	if _, serr := os.Stat(filepath.Join(dir, consoleStateFile)); serr == nil {
		return dir, nil
	}
	if _, serr := os.Stat(filepath.Join(packagedDataDir, consoleStateFile)); serr == nil {
		return packagedDataDir, nil
	}
	return dir, nil
}

// localOperatorEngine is the engine this account's own data directory recorded, plus
// the credential the engine left there for the account that owns it
// (localoperator_token.go). It returns empty values unless the data directory, the
// credential, the console state and the certificate (with the public directory it is
// published in) are all this account's own (readAccountFile), as the engine writes
// them: another account, a host without the data directory, a directory planted under
// the working directory (a cloned repository) and a directory other accounts can write
// are not the local operator and sign in as before.
func localOperatorEngine() (engine servedEngine, token, tenant string) {
	dir, err := engineDataDir()
	if err != nil {
		return servedEngine{}, "", ""
	}
	raw, err := readAccountFile(dir, localOperatorTokenFile, accountFilePrivate)
	if err != nil {
		return servedEngine{}, "", ""
	}
	token, tenant = splitLocalOperatorFile(string(raw))
	if token == "" {
		return servedEngine{}, "", ""
	}
	engine = servedEngineAt(dir, func(name string) ([]byte, error) {
		return readAccountFile(dir, name, accountFileNotWritable)
	})
	if engine.origin == "" {
		return servedEngine{}, "", ""
	}
	return engine, token, tenant
}

// localContextTenant is the tenant of the saved client context when that context
// points at the engine this host recorded. Commands that read this host's store
// take their tenant from it after the flag and the environment (N1 RU-01: `eventing
// … ls` said "tenant required" right after `auth login`). A context for another
// engine says nothing about this host's store, so it is not used.
func localContextTenant() string {
	cfg, _, err := loadCLIConfig()
	if err != nil {
		return ""
	}
	active, ok := cfg.context(cfg.CurrentContext)
	if !ok || active.Tenant == "" {
		return ""
	}
	origin, _, _ := localEngine()
	if origin == "" || !sameLocalOrigin(active.Server, origin) {
		return ""
	}
	return active.Tenant
}

// sameLocalOrigin compares two origins on this host, reading localhost, 127.0.0.1
// and ::1 as one host: the engine records 127.0.0.1 and people sign in to either.
func sameLocalOrigin(a, b string) bool {
	ua, errA := url.Parse(strings.TrimRight(a, "/"))
	ub, errB := url.Parse(strings.TrimRight(b, "/"))
	if errA != nil || errB != nil || ua.Scheme != ub.Scheme || ua.Port() != ub.Port() {
		return false
	}
	loopback := func(h string) bool { return h == "localhost" || h == "127.0.0.1" || h == "::1" }
	return ua.Hostname() == ub.Hostname() || (loopback(ua.Hostname()) && loopback(ub.Hostname()))
}

// promptCredentials asks a person at a terminal for an email and a password; the
// password is not echoed. ok is false when stdin is not a terminal.
func promptCredentials(cmd *cobra.Command) (email, password string, ok bool, err error) {
	in := cmd.InOrStdin()
	if !interactiveStdin(in) {
		return "", "", false, nil
	}
	r := bufio.NewReader(in)
	fmt.Fprint(cmd.ErrOrStderr(), "Email: ")
	line, err := r.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", "", true, err
	}
	email = strings.TrimSpace(line)
	if email == "" {
		return "", "", true, sentence(exitcode.Usage, "Email is required.")
	}
	password, err = askPassword(cmd, in, r)
	if err != nil {
		return "", "", true, err
	}
	return email, password, true, nil
}

// promptPassword asks a person at a terminal for the password of an email given with
// --email; it is not echoed. ok is false when stdin is not a terminal.
func promptPassword(cmd *cobra.Command) (password string, ok bool, err error) {
	in := cmd.InOrStdin()
	if !interactiveStdin(in) {
		return "", false, nil
	}
	password, err = askPassword(cmd, in, bufio.NewReader(in))
	return password, true, err
}

// askPassword prints the prompt and reads one line with echo off.
func askPassword(cmd *cobra.Command, in io.Reader, r *bufio.Reader) (string, error) {
	fmt.Fprint(cmd.ErrOrStderr(), "Password: ")
	password, err := readHiddenInput(in, r)
	fmt.Fprintln(cmd.ErrOrStderr())
	if err != nil {
		return "", sentence(exitcode.Usage,
			"Could not read the password from this terminal (%v). Use --password-file <file>.", err)
	}
	return password, nil
}

// readHiddenInput reads the password with echo off. It is a variable so a test can
// drive the prompt without a terminal.
var readHiddenInput = func(in io.Reader, r *bufio.Reader) (string, error) {
	f, ok := in.(*os.File)
	if !ok {
		return "", errors.New("standard input is not a terminal")
	}
	return readHiddenLine(f, r)
}

// hideTerminalEcho turns echo off on the terminal in until the returned restore
// runs. It is a variable so a test can stand in for a terminal.
var hideTerminalEcho = func(in io.Reader) (func(), error) {
	f, ok := in.(*os.File)
	if !ok {
		return nil, errors.New("standard input is not a terminal")
	}
	return hideEcho(f)
}

// transportHint turns the two transport failures a new user meets into a sentence
// with the next step: a certificate this computer does not trust, and an engine
// that is not running. The original error stays on the next line (callers redact
// it like any other). Anything else is returned unchanged.
func transportHint(req *url.URL, err error) error {
	cause, hostErr := classifyTransport(err)
	switch cause {
	case transportHostname:
		// The certificate is trusted but does not name this address (the engine's
		// self-signed one covers loopback only): no trust or pin can fix that.
		return exitcode.New(exitcode.Server, fmt.Errorf( //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
			"The engine's certificate covers %s, not %s. Use an address it covers, or start the engine with a "+
				"certificate for %s: olivares serve --tls-cert <file> --tls-key <file>\n  %w",
			certificateNames(hostErr.Certificate), hostErr.Host, hostErr.Host, err))
	case transportUntrusted:
		fix := "On the engine's host, sign in with: olivares login. " +
			"From another computer, pass the engine's certificate (<data-dir>/tls.crt): --ca-cert <file>"
		if loopbackWithoutLocalEngine(originOf(req)) {
			fix = "If the engine runs in Docker, use the CLI inside it: " + dockerEngineNext + ". " + fix
		}
		return exitcode.New(exitcode.Server, fmt.Errorf( //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
			"This computer does not trust the certificate of %s. %s\n  %w", originOf(req), fix, err))
	case transportRefused:
		return exitcode.New(exitcode.Server, fmt.Errorf( //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
			"No engine answers at %s. Start it on that host: olivares quickstart\n  %w", originOf(req), err))
	}
	return err
}

// transportCause is which of the failures a new user meets first a transport error is.
type transportCause int

const (
	transportOther transportCause = iota
	transportHostname
	transportUntrusted
	transportRefused
)

// classifyTransport is the one reading of a transport error that transportHint (the
// sentence of a command) and rootStatus (the reason of the menu footer) share. The
// HostnameError is the certificate's, set for transportHostname.
func classifyTransport(err error) (transportCause, x509.HostnameError) {
	var unknown x509.UnknownAuthorityError
	var verify *tls.CertificateVerificationError
	var hostErr x509.HostnameError
	switch {
	case errors.As(err, &hostErr) || (errors.As(err, &verify) && errors.As(verify.Err, &hostErr)):
		return transportHostname, hostErr
	case errors.As(err, &unknown) || (errors.As(err, &verify) && errors.As(verify.Err, &unknown)):
		return transportUntrusted, hostErr
	case errors.Is(err, syscall.ECONNREFUSED):
		return transportRefused, hostErr
	}
	return transportOther, hostErr
}

// certificateNames lists the names and addresses a certificate covers.
func certificateNames(c *x509.Certificate) string {
	if c == nil {
		return "other names"
	}
	names := append([]string{}, c.DNSNames...)
	for _, ip := range c.IPAddresses {
		names = append(names, ip.String())
	}
	if len(names) == 0 {
		return "no address"
	}
	return strings.Join(names, ", ")
}

func originOf(u *url.URL) string {
	if u == nil {
		return "the engine"
	}
	return u.Scheme + "://" + u.Host
}
