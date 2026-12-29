// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/license/activation"
	"github.com/olivaresai/olivares/core/license/entitledrepo"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/webaddr"
)

// seedConsoleState writes a data directory that looks like one an engine has
// booted in: the recorded console address, and optionally a pending setup token.
func seedConsoleState(t *testing.T, pending bool) string {
	t.Helper()
	dir := t.TempDir()
	addr := resolveConsoleAddress(webaddr.Address{}, ":8443", false).withPlan(webAuthnPlan{Source: "per-request"})
	if err := writeConsoleState(dir, newConsoleState(addr, ":8443", ":8444", false)); err != nil {
		t.Fatalf("writeConsoleState: %v", err)
	}
	if pending {
		if _, created, err := secure.NewSetupToken(filepath.Join(dir, "setup.token")).Ensure(); err != nil || !created {
			t.Fatalf("mint setup token: created=%v err=%v", created, err)
		}
	}
	return dir
}

// A DATA DIRECTORY NO ENGINE HAS BOOTED IN IS A USAGE ERROR THAT NAMES ITSELF.
// The likeliest cause is the wrong --data-dir, so the message has to say which
// directory was looked at and offer both readings.
func TestFirstBootRefusesADirectoryNoEngineHasRecorded(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	var out bytes.Buffer
	err := runFirstBoot(&out, dir, false)
	if err == nil {
		t.Fatal("an unrecorded data directory reported success")
	}
	if code := exitcode.From(err); code != exitcode.Usage {
		t.Errorf("exit code = %d, want %d (the invocation is what is wrong)", code, exitcode.Usage)
	}
	if !strings.Contains(err.Error(), dir) {
		t.Errorf("the refusal does not name the directory it looked at: %v", err)
	}
}

// A path with a character the shell reads (olivaresai/olivares) is one quoted word in every command printed for it.
func TestPrintedCommandsQuoteThePath(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "a&b; c")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	quoted := "'" + dir + "'"
	seeded := seedConsoleState(t, true)
	entries, err := os.ReadDir(seeded)
	if err != nil {
		t.Fatal(err)
	}
	unrecorded := runFirstBoot(&bytes.Buffer{}, dir, false)
	for _, e := range entries {
		if err := os.Rename(filepath.Join(seeded, e.Name()), filepath.Join(dir, e.Name())); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	if err := runFirstBoot(&out, dir, false); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, activation.ActivationLockFile), 0o700); err != nil {
		t.Fatal(err)
	}
	lock := filepath.Join(dir, activation.ActivationLockFile)
	missing := filepath.Join(dir, "none")
	units := filepath.Join(dir, "units")
	var timer bytes.Buffer
	upgrade := &cobra.Command{Use: "upgrade"}
	upgrade.SetOut(&timer)
	binary := filepath.Join(dir, "olivares")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := generateUpgradeTimer(upgrade, &upgradeOptions{target: binary, dataDir: dir, channel: "stable",
		timerSchedule: "Sun *-*-* 03:00:00", timerDir: units}); err != nil {
		t.Fatal(err)
	}
	unit, err := os.ReadFile(filepath.Join(units, "olivares-upgrade.service"))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ what, said, want string }{
		{"the timer's service", string(unit), "ExecStart='" + binary + "' upgrade --channel stable --if-eligible --yes --data-dir " + quoted},
		{"the backup's missing directory", fmt.Sprint(checkBackupOutput(filepath.Join(missing, "x.drbundle"))), "sudo install -d -m 0700 '" + missing + "')"},
		{"the timer's units", timer.String(), "sudo cp '" + filepath.Join(units, "olivares-upgrade.service") + "' '" + filepath.Join(units, "olivares-upgrade.timer") + "' /etc/systemd/system/"},
		{"first-boot without an engine", fmt.Sprint(unrecorded), "`olivares serve --data-dir " + quoted + "`"},
		{"first-boot", out.String(), "olivares first-boot --data-dir " + quoted + " --new-token"},
		{"the lock diagnostic", activation.LockFailureDiagnostic(dir, lock, fs.ErrPermission), "sudo rm -rf '" + lock + "'"},
		{"the license binding", entitledrepo.BindCommand(dir), "--data-dir " + quoted + " --business-id"},
		{"the timer unit", shellQuote(dir), quoted},
	} {
		if !strings.Contains(c.said, c.want) {
			t.Errorf("%s does not print %s:\n%s", c.what, c.want, c.said)
		}
	}
}

// PENDING SETUP: THE REPORT SAYS WHERE TO GO, SAYS THE TOKEN CANNOT BE SHOWN, AND
// PRINTS NO TOKEN. The last clause is the one that matters: a command that leaked
// a recoverable token would mean the engine had stopped hashing it.
func TestFirstBootPendingSetupShowsTheAddressAndNoToken(t *testing.T) {
	t.Parallel()
	dir := seedConsoleState(t, true)
	var out bytes.Buffer
	if err := runFirstBoot(&out, dir, false); err != nil {
		t.Fatalf("runFirstBoot: %v", err)
	}
	report := out.String()
	for _, want := range []string{"Setup is PENDING", "cannot be shown again", "--new-token", "Console:"} {
		if !strings.Contains(report, want) {
			t.Errorf("the report does not contain %q:\n%s", want, report)
		}
	}
	if strings.Contains(report, "olst_") {
		t.Errorf("the report printed a setup token:\n%s", report)
	}
	// The address list is printed ONCE. The banner's paragraph carries its own
	// copy of the list, and recording that copy here would render it twice.
	if n := strings.Count(report, "https://127.0.0.1:8443"); n != 1 {
		t.Errorf("loopback address printed %d times, want exactly 1:\n%s", n, report)
	}
}

// --new-token MINTS ONE AND RETIRES THE PREVIOUS ONE, in that order, so no moment
// exists in which two tokens are valid. The running engine reads the file on
// every Verify, so this takes effect without a restart.
func TestFirstBootNewTokenReplacesThePreviousOne(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	addr := resolveConsoleAddress(webaddr.Address{}, ":8443", false).withPlan(webAuthnPlan{Source: "per-request"})
	if err := writeConsoleState(dir, newConsoleState(addr, ":8443", ":8444", false)); err != nil {
		t.Fatalf("writeConsoleState: %v", err)
	}
	tok := secure.NewSetupToken(filepath.Join(dir, "setup.token"))
	first, created, err := tok.Ensure()
	if err != nil || !created {
		t.Fatalf("mint the first token: created=%v err=%v", created, err)
	}

	var out bytes.Buffer
	if err := runFirstBoot(&out, dir, true); err != nil {
		t.Fatalf("runFirstBoot --new-token: %v", err)
	}
	report := out.String()
	i := strings.Index(report, "olst_")
	if i < 0 {
		t.Fatalf("no replacement token was printed:\n%s", report)
	}
	second := strings.Fields(report[i:])[0]
	if second == first {
		t.Fatal("the 'replacement' is the previous token")
	}
	if !tok.Verify(second) {
		t.Error("the engine would not accept the replacement token")
	}
	if tok.Verify(first) {
		t.Error("the previous token still verifies; it must be retired by the reissue")
	}
}

// ONCE AN ADMINISTRATOR EXISTS THE REPORT SAYS SO, AND --new-token IS REFUSED.
// The token gates the creation of the FIRST administrator; minting one afterwards
// would be a way to make a second.
func TestFirstBootAfterSetupRefusesToMintAToken(t *testing.T) {
	t.Parallel()
	dir := seedConsoleState(t, false)
	var out bytes.Buffer
	if err := runFirstBoot(&out, dir, false); err != nil {
		t.Fatalf("runFirstBoot: %v", err)
	}
	if !strings.Contains(out.String(), "Setup is COMPLETE") {
		t.Errorf("a data directory with no setup token was not reported as set up:\n%s", out.String())
	}

	out.Reset()
	err := runFirstBoot(&out, dir, true)
	if err == nil {
		t.Fatal("--new-token was accepted after setup")
	}
	if code := exitcode.From(err); code != exitcode.Err {
		t.Errorf("exit code = %d, want %d", code, exitcode.Err)
	}
	if !strings.Contains(out.String(), "refused") {
		t.Errorf("the refusal is not stated on stdout:\n%s", out.String())
	}
	if _, statErr := os.Stat(filepath.Join(dir, "setup.token")); !os.IsNotExist(statErr) {
		t.Error("a setup token was created after setup was complete")
	}
}

// AN UNREADABLE RECORD DOES NOT SUPPRESS THE HALF THAT MATTERS. Somebody who
// cannot get in needs the setup state; the address is the part that failed to
// load, and only that part is reported as missing.
func TestFirstBootReportsSetupStateWhenTheRecordIsUnreadable(t *testing.T) {
	t.Parallel()
	dir := seedConsoleState(t, true)
	if err := os.WriteFile(filepath.Join(dir, consoleStateFile), []byte("{not json"), 0o600); err != nil {
		t.Fatalf("corrupt the record: %v", err)
	}
	var out bytes.Buffer
	if err := runFirstBoot(&out, dir, false); err != nil {
		t.Fatalf("runFirstBoot: %v", err)
	}
	report := out.String()
	if !strings.Contains(report, "could not be read") {
		t.Errorf("the unreadable record is not reported:\n%s", report)
	}
	if !strings.Contains(report, "Setup is PENDING") {
		t.Errorf("the setup state was suppressed by an unrelated failure:\n%s", report)
	}
}

// A RECORD FROM ANOTHER SCHEMA VERSION IS NAMED, NOT GUESSED AT. This file lives
// in a volume that outlives the binary that wrote it.
func TestConsoleStateRefusesAnUnknownSchemaVersion(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	body, err := json.Marshal(map[string]any{"version": consoleStateVersion + 7, "browse": "https://x:8443"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, consoleStateFile), body, 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := readConsoleState(dir); err == nil || !strings.Contains(err.Error(), "schema version") {
		t.Errorf("readConsoleState accepted a foreign schema version: %v", err)
	}
}

// THE RECORD ROUND-TRIPS, IS 0600, AND CARRIES NO SECRET. The last clause is
// checked against the token that exists in the same directory: the record must
// not be a second place the token lives.
func TestConsoleStateRoundTripAndPermissions(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	token, _, err := secure.NewSetupToken(filepath.Join(dir, "setup.token")).Ensure()
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	addr := resolveConsoleAddress(webaddr.Address{}, ":8443", false).withPlan(webAuthnPlan{Source: "per-request"})
	want := newConsoleState(addr, ":8443", ":8444", false)
	if err := writeConsoleState(dir, want); err != nil {
		t.Fatalf("writeConsoleState: %v", err)
	}
	got, err := readConsoleState(dir)
	if err != nil {
		t.Fatalf("readConsoleState: %v", err)
	}
	if got.Browse != want.Browse || got.Listen != want.Listen || got.GRPCListen != want.GRPCListen ||
		len(got.Addresses) != len(want.Addresses) || got.Container != want.Container {
		t.Errorf("round trip lost fields:\n got %+v\nwant %+v", got, want)
	}
	info, err := os.Stat(filepath.Join(dir, consoleStateFile))
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Errorf("console state mode = %04o, want 0600", mode)
	}
	body, err := os.ReadFile(filepath.Join(dir, consoleStateFile))
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if bytes.Contains(body, []byte(token)) {
		t.Error("the recorded console state contains the setup token")
	}
	// The recorded advice must not repeat the address list: first-boot prints the
	// addresses itself from the Addresses field.
	if strings.Contains(got.Advice, "answers\nat each of these") {
		t.Errorf("the recorded advice carries its own copy of the address list:\n%s", got.Advice)
	}
	// And no temporary file is left behind by the atomic publish.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), consoleStateFile+".") {
			t.Errorf("the atomic write left %s behind", e.Name())
		}
	}
}

// THE ENGINE ACTUALLY WRITES THE RECORD, and first-boot reads what that boot
// produced. The unit rows above drive writeConsoleState directly, which proves
// the file format and nothing about whether serve ever calls it — this row runs
// the real runEngine and then asks the real command.
func TestServeRecordsTheConsoleAddressForFirstBoot(t *testing.T) {
	dir := t.TempDir()
	opts := bindAnnounceInsecureOpts(dir, "127.0.0.1:0", "127.0.0.1:0")
	holdLoopbackListeners(t, &opts)
	var engineOut bytes.Buffer
	res := runBindAnnounce(t, opts, &engineOut, serveAnnounce(true), nil)
	if res.err != nil {
		t.Fatalf("runEngine: %v", res.err)
	}
	if res.announced != 1 {
		t.Fatalf("announcements = %d, want 1", res.announced)
	}
	state, err := readConsoleState(dir)
	if err != nil {
		t.Fatalf("the engine recorded no readable console state: %v", err)
	}
	if state.Listen != opts.listen || state.GRPCListen != opts.grpcListen {
		t.Errorf("recorded binds %q/%q, want %q/%q", state.Listen, state.GRPCListen, opts.listen, opts.grpcListen)
	}
	if !state.Insecure {
		t.Error("the record does not say the engine served plain HTTP")
	}
	if state.BootedAt.IsZero() {
		t.Error("the record carries no boot time")
	}
	var out bytes.Buffer
	if err := runFirstBoot(&out, dir, false); err != nil {
		t.Fatalf("runFirstBoot over a directory a real engine booted in: %v", err)
	}
	if !strings.Contains(out.String(), state.Browse) {
		t.Errorf("first-boot did not report the address the engine recorded (%q):\n%s", state.Browse, out.String())
	}
}

// holdLoopbackListeners gives the engine its API and gRPC listeners without a port race.
// Each is bound on loopback port 0 here and held until the test ends; opts.listen and
// opts.grpcListen name the bound addresses (the fixture needs concrete addresses to probe,
// and --insecure is refused off-host), and opts.bindListener hands the engine the held
// socket instead of binding the address again. Reserving a port, closing it and letting
// the engine bind it later left a window in which another process on a shared runner took
// it: «bind: address already in use». A test that starts the engine more than once
// gets the same socket at every start, so the address never becomes free in between.
func holdLoopbackListeners(t *testing.T, opts *serveOptions) {
	t.Helper()
	held := map[string]*heldLoopbackPort{}
	for _, addr := range []*string{&opts.listen, &opts.grpcListen} {
		lis, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("hold a loopback listener: %v", err)
		}
		port := &heldLoopbackPort{lis: lis, conns: make(chan net.Conn), stop: make(chan struct{})}
		go port.acceptLoop()
		t.Cleanup(port.close)
		*addr = lis.Addr().String()
		held[*addr] = port
	}
	next := opts.bindListener
	if next == nil {
		next = bindServeListener
	}
	opts.bindListener = func(ctx context.Context, addr string, reusePort bool) (net.Listener, error) {
		if port, ok := held[addr]; ok && !reusePort {
			return port.handOut(), nil
		}
		return next(ctx, addr, reusePort)
	}
}

// heldLoopbackPort is one socket the test owns for its whole life. One goroutine accepts
// on it and passes each connection to whichever engine start currently holds a handed-out
// listener; closing that listener ends that start's Accept and leaves the socket bound.
type heldLoopbackPort struct {
	lis       net.Listener
	conns     chan net.Conn
	stop      chan struct{}
	closeOnce sync.Once
}

func (p *heldLoopbackPort) acceptLoop() {
	for {
		c, err := p.lis.Accept()
		if err != nil {
			return
		}
		select {
		case p.conns <- c:
		case <-p.stop:
			_ = c.Close()
			return
		}
	}
}

func (p *heldLoopbackPort) close() {
	p.closeOnce.Do(func() {
		close(p.stop)
		_ = p.lis.Close()
	})
}

func (p *heldLoopbackPort) handOut() net.Listener {
	return &handedLoopbackListener{port: p, done: make(chan struct{})}
}

// handedLoopbackListener is what one engine start serves on. Its Close ends only this start.
type handedLoopbackListener struct {
	port *heldLoopbackPort
	done chan struct{}
	once sync.Once
}

func (l *handedLoopbackListener) Accept() (net.Conn, error) {
	select {
	case <-l.done:
		return nil, net.ErrClosed
	case <-l.port.stop:
		return nil, net.ErrClosed
	case c := <-l.port.conns:
		select {
		case <-l.done:
			// Closed while the connection arrived: a stopped start serves nothing.
			_ = c.Close()
			return nil, net.ErrClosed
		default:
			return c, nil
		}
	}
}

func (l *handedLoopbackListener) Close() error {
	l.once.Do(func() { close(l.done) })
	return nil
}

func (l *handedLoopbackListener) Addr() net.Addr { return l.port.lis.Addr() }

// The address the engine is told to bind stays taken from the moment it is chosen: nobody
// else can bind it, and the engine's bind returns the held socket instead of failing.
// With the old reserve-and-release helper the second net.Listen below succeeded.
func TestHeldLoopbackListenerKeepsThePortUntilTheEngineTakesIt(t *testing.T) {
	var opts serveOptions
	holdLoopbackListeners(t, &opts)
	for _, addr := range []string{opts.listen, opts.grpcListen} {
		if other, err := net.Listen("tcp", addr); err == nil {
			_ = other.Close()
			t.Fatalf("another process could bind %s between choice and bind", addr)
		}
		for start := 1; start <= 2; start++ {
			lis, err := opts.bindListener(context.Background(), addr, false)
			if err != nil {
				t.Fatalf("start %d: engine bind of %s: %v", start, addr, err)
			}
			if got := lis.Addr().String(); got != addr {
				t.Fatalf("start %d: engine got %s, want %s", start, got, addr)
			}
			accepted := make(chan error, 1)
			go func() {
				c, err := lis.Accept()
				if err == nil {
					_ = c.Close()
				}
				accepted <- err
			}()
			conn, err := net.Dial("tcp", addr)
			if err != nil {
				t.Fatalf("start %d: dial %s: %v", start, addr, err)
			}
			_ = conn.Close()
			if err := <-accepted; err != nil {
				t.Fatalf("start %d: accept on %s: %v", start, addr, err)
			}
			if err := lis.Close(); err != nil {
				t.Fatalf("start %d: close: %v", start, err)
			}
			if _, err := lis.Accept(); !errors.Is(err, net.ErrClosed) {
				t.Fatalf("start %d: accept after close = %v, want net.ErrClosed", start, err)
			}
		}
	}
}

// A REJECTED WRITE IS A FAILED COMMAND, and the row exists for one line: the
// replacement token. --new-token retires the previous token before minting the
// new one, so a write that silently failed would leave the operator with a token
// they never saw and an exit code that said it worked.
func TestFirstBootReportsARejectedWrite(t *testing.T) {
	t.Parallel()
	dir := seedConsoleState(t, true)
	err := runFirstBoot(rejectingWriter{}, dir, true)
	if err == nil {
		t.Fatal("a rejected write reported success")
	}
	if !strings.Contains(err.Error(), "not written in full") {
		t.Errorf("the failure does not say the report is incomplete: %v", err)
	}
	if !strings.Contains(err.Error(), "already retired") {
		t.Errorf("the failure does not say what --new-token already did: %v", err)
	}
	// And the mint itself still happened, which is exactly why the operator must
	// be told: the previous token no longer works.
	if !secure.NewSetupToken(filepath.Join(dir, "setup.token")).Exists() {
		t.Error("no setup token survives the failed report; the operator would have no way back in")
	}
}

type rejectingWriter struct{}

func (rejectingWriter) Write([]byte) (int, error) { return 0, errors.New("stdout is closed") }

// THE PANEL CARRIES THE AUTHORITY'S FINGERPRINTS. The install guide has IT compare the
// authority a second machine downloads from /trust with «the SHA-256 line of the panel», and
// a package install reads its panel from `sudo olivares first-boot --new-token`: the panel
// shows the same SHA-256 and SHA-1 that /trust serves (the loader's LocalCA), and none when
// the server serves a certificate its own authority did not sign.
func TestFirstBootPanelShowsTheLocalAuthorityFingerprints(t *testing.T) {
	t.Parallel()
	dir := seedConsoleState(t, true)
	cert, key := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	if _, _, err := secure.EnsureTLSCertForHost(cert, key, "", false); err != nil {
		t.Fatal(err)
	}
	loader, err := secure.NewCertificateLoader(cert, key)
	if err != nil {
		t.Fatal(err)
	}
	caPEM, sha256, ok := loader.LocalCA()
	if !ok {
		t.Fatal("the engine's own pair has no local CA")
	}
	sha1 := secure.SHA1Fingerprint(caPEM)
	for _, newToken := range []bool{false, true} {
		var out bytes.Buffer
		if err := runFirstBoot(&out, dir, newToken); err != nil {
			t.Fatalf("runFirstBoot(newToken=%v): %v", newToken, err)
		}
		report := out.String()
		for _, want := range []string{"\nSHA-256:        " + sha256 + "\n", "\nSHA-1:          " + sha1 + "\n", "/trust\n"} {
			if !strings.Contains(report, want) {
				t.Errorf("newToken=%v: the panel has no %q:\n%s", newToken, strings.TrimSpace(want), report)
			}
		}
	}

	// The company's certificate in place of the own pair: no authority of the server to trust.
	other := t.TempDir()
	if _, _, err := secure.EnsureTLSCertForHost(filepath.Join(other, "tls.crt"), filepath.Join(other, "tls.key"), "", false); err != nil {
		t.Fatal(err)
	}
	foreign, err := os.ReadFile(filepath.Join(other, "tls.crt"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cert, foreign, 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runFirstBoot(&out, dir, false); err != nil {
		t.Fatalf("runFirstBoot: %v", err)
	}
	if strings.Contains(out.String(), "SHA-256:") {
		t.Errorf("the panel names an authority that did not sign the served certificate:\n%s", out.String())
	}
}

// THE LAST LINES SAY WHERE THE TOKEN GOES: the setup page at an address another computer
// can open, never localhost or loopback while there is another, and that the browser warns.
func TestFirstBootNewTokenEndsWithTheNextStep(t *testing.T) {
	t.Parallel()
	const warns = "The browser warns the first time"
	for name, tc := range map[string]struct {
		state   consoleState
		want    []string
		wantNot []string
	}{
		"a package install on every interface": {
			consoleState{Browse: "https://localhost:8443", Addresses: []string{"https://127.0.0.1:8443", "https://192.0.2.10:8443", "https://[2001:db8::1]:8443"}},
			[]string{"the browser of your own computer", "\n  https://192.0.2.10:8443/setup#token=TOKEN\n", "another of the Console addresses", warns},
			nil,
		},
		"a declared name": {
			consoleState{Browse: "https://ai.example.lan:8443", Declared: true, Addresses: []string{"https://192.0.2.10:8443"}},
			[]string{"\n  https://ai.example.lan:8443/setup#token=TOKEN\n", warns},
			[]string{"another of the Console addresses"},
		},
		"loopback only": {
			consoleState{Browse: "https://localhost:8443", Addresses: []string{"https://127.0.0.1:8443"}},
			[]string{"a browser on this machine", "\n  https://localhost:8443/setup#token=TOKEN\n", warns},
			[]string{"your own computer"},
		},
		"a container that cannot know its published port": {
			consoleState{Browse: "https://localhost:8443", Container: true, Addresses: []string{"https://172.17.0.2:8443"}},
			[]string{"the port you\npublished for this container", warns},
			[]string{"172.17.0.2:8443/setup", "#token="},
		},
		"plain HTTP": {
			consoleState{Browse: "http://192.0.2.10:8080", Insecure: true},
			[]string{"\n  http://192.0.2.10:8080/setup#token=TOKEN\n"},
			[]string{warns},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := seedConsoleState(t, true)
			tc.state.Version, tc.state.BootedAt = consoleStateVersion, time.Now()
			if err := writeConsoleState(dir, tc.state); err != nil {
				t.Fatal(err)
			}
			if _, _, err := secure.EnsureTLSCertForHost(filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key"), "", false); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			if err := runFirstBoot(&out, dir, true); err != nil {
				t.Fatalf("runFirstBoot --new-token: %v", err)
			}
			_, next, found := strings.Cut(out.String(), "olst_")
			if !found {
				t.Fatalf("no token was printed:\n%s", out.String())
			}
			token := "olst_" + strings.Fields(next)[0]
			for _, want := range tc.want {
				want = strings.ReplaceAll(want, "TOKEN", token)
				if !strings.Contains(next, want) {
					t.Errorf("after the token there is no %q:\n%s", want, next)
				}
			}
			for _, not := range tc.wantNot {
				if strings.Contains(next, not) {
					t.Errorf("after the token there is %q:\n%s", not, next)
				}
			}
		})
	}
}

// --new-token WHILE SETUP IS PENDING SAYS NOTHING ABOUT SETUP BEING DONE.
// It retired the previous token with Consume, which
// publishes public/setup.complete: on Olivares AI Server that marker's path unit cleared
// the setup address from the login screen and the desktop while no administrator
// existed, and a root run left the marker root-owned in the engine's data directory.
// The report before and after the reissue is the same: setup is PENDING.
func TestFirstBootNewTokenWhilePendingWritesNoSetupCompleteMarker(t *testing.T) {
	t.Parallel()
	dir := seedConsoleState(t, true)
	public := filepath.Join(dir, "public")
	if err := os.Mkdir(public, 0o755); err != nil {
		t.Fatal(err)
	}
	var before bytes.Buffer
	if err := runFirstBoot(&before, dir, false); err != nil {
		t.Fatalf("runFirstBoot: %v", err)
	}
	var out bytes.Buffer
	if err := runFirstBoot(&out, dir, true); err != nil {
		t.Fatalf("runFirstBoot --new-token: %v", err)
	}
	if !strings.Contains(out.String(), "olst_") {
		t.Fatalf("no replacement token was minted:\n%s", out.String())
	}
	marker := filepath.Join(public, "setup.complete")
	if _, err := os.Lstat(marker); !os.IsNotExist(err) {
		t.Errorf("--new-token while setup is pending published %s (lstat: %v): setup did not complete", marker, err)
	}
	var after bytes.Buffer
	if err := runFirstBoot(&after, dir, false); err != nil {
		t.Fatalf("runFirstBoot after the reissue: %v", err)
	}
	for name, report := range map[string]string{"before": before.String(), "after": after.String()} {
		t.Logf("first-boot report %s the reissue:\n%s", name, report)
		if !strings.Contains(report, "Setup is PENDING") {
			t.Errorf("the report %s the reissue does not say setup is pending:\n%s", name, report)
		}
	}
}

// systemd reads %h in a unit as a home directory, so the timer's service writes each % of a path twice and nothing else.
func TestTheTimersServiceKeepsAPercentInAPath(t *testing.T) {
	root := t.TempDir()
	binary, units := filepath.Join(root, "olivares"), filepath.Join(root, "units")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	upgrade := &cobra.Command{Use: "upgrade"}
	upgrade.SetOut(&bytes.Buffer{})
	if err := generateUpgradeTimer(upgrade, &upgradeOptions{target: binary, dataDir: `/srv/100%h $a`, channel: "stable",
		timerSchedule: "Sun *-*-* 03:00:00", timerDir: units}); err != nil {
		t.Fatal(err)
	}
	unit, err := os.ReadFile(filepath.Join(units, "olivares-upgrade.service"))
	if err != nil {
		t.Fatal(err)
	}
	if want := `--data-dir '/srv/100%%h $a'` + "\n"; !strings.Contains(string(unit), want) {
		t.Errorf("the timer's service does not hold %s:\n%s", want, unit)
	}
}

// A unit is read line by line: a line break in a value would add directives to it, so no unit is written.
func TestTheTimerRefusesALineBreakInAValue(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "olivares")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	const more = "\nExecStartPre=/bin/true"
	for name, set := range map[string]func(*upgradeOptions){
		"--data-dir":       func(o *upgradeOptions) { o.dataDir += more },
		"--endpoint":       func(o *upgradeOptions) { o.endpoint = "https://mirror.example" + more },
		"--license":        func(o *upgradeOptions) { o.license = "/etc/olivares/license" + more },
		"--pubkey":         func(o *upgradeOptions) { o.pubkey = "/etc/olivares/key.pub" + more },
		"--timer-schedule": func(o *upgradeOptions) { o.timerSchedule += more },
	} {
		units := filepath.Join(t.TempDir(), "units")
		o := upgradeOptions{target: binary, dataDir: "/srv/olivares", channel: "stable", timerSchedule: "Sun *-*-* 03:00:00", timerDir: units}
		set(&o)
		upgrade := &cobra.Command{Use: "upgrade"}
		upgrade.SetOut(&bytes.Buffer{})
		err := generateUpgradeTimer(upgrade, &o)
		if exitcode.From(err) != exitcode.Usage {
			t.Errorf("%s with a line break: %v", name, err)
		}
		if _, err := os.Stat(units); !os.IsNotExist(err) {
			t.Errorf("%s with a line break left units behind: %v", name, err)
		}
	}
}
