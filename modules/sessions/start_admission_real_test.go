// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// THE START GATE, PROVEN ON THE REAL TOOLS.
//
// OpenCode migrates its database without a lock, so its starts in one home go one at a time.
// Claude Code's go together, because it guards its own home: that is a fact about somebody
// else's program, so it is measured here on each release this server supports, and a release
// that stops doing it turns the night red.

// toolProcesses is every live process of the program bin that runs in dir, found from outside
// the session: its processes are this user's.
func toolProcesses(bin, dir string) []int {
	entries, _ := os.ReadDir("/proc")
	var pids []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		exe, _ := os.Readlink(filepath.Join("/proc", e.Name(), "exe"))
		cwd, _ := os.Readlink(filepath.Join("/proc", e.Name(), "cwd"))
		if exe == bin && cwd == dir {
			pids = append(pids, pid)
		}
	}
	return pids
}

// ---------------------------------------------------------------------------- OpenCode

// oneHomeRunner starts the real OpenCode and reports every start that began while another
// one's tool still ran in the same home and had not opened its conversation.
type oneHomeRunner struct {
	Runner
	// first is called with the first launch's folder, in the background.
	first func(program, dir string)

	mu       sync.Mutex
	started  []*startedTool
	overlaps []string
}

// startedTool is one started tool: ready once it answered with its conversation's id, the end
// of its initialization in its own words.
type startedTool struct {
	*procProcess
	program, dir string
	out          chan OutputFrame
	ready        bool
}

func (p *startedTool) Output() <-chan OutputFrame { return p.out }

func (r *oneHomeRunner) Launch(ctx context.Context, spec LaunchSpec) (Process, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, s := range r.started {
		if pids := toolProcesses(s.program, s.dir); !s.ready && len(pids) > 0 {
			r.overlaps = append(r.overlaps, fmt.Sprintf("start %d began while the tool of start %d still initialized the home (processes %v)", len(r.started)+1, i+1, pids))
		}
	}
	proc, err := r.Runner.Launch(ctx, spec)
	if err != nil {
		return proc, err
	}
	s := &startedTool{procProcess: proc.(*procProcess), program: spec.Program, dir: spec.Dir, out: make(chan OutputFrame, 64)}
	r.started = append(r.started, s)
	go func() {
		defer close(s.out)
		for frame := range s.procProcess.Output() {
			if bytes.Contains(frame.Data, []byte(`"sessionId"`)) {
				r.mu.Lock()
				s.ready = true
				r.mu.Unlock()
			}
			s.out <- frame
		}
	}()
	if len(r.started) == 1 && r.first != nil {
		go r.first(spec.Program, spec.Dir)
	}
	return s, nil
}

// signalWhenItWrites signals the tool that runs in dir as soon as it has made its database
// under home: in the middle of its first initialization.
func signalWhenItWrites(home string, sig syscall.Signal) func(string, string) {
	return func(program, dir string) {
		for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			wrote := false
			_ = filepath.WalkDir(home, func(path string, _ os.DirEntry, _ error) error {
				wrote = wrote || strings.Contains(filepath.Base(path), ".db")
				return nil
			})
			if !wrote {
				continue
			}
			for _, pid := range toolProcesses(program, dir) {
				_ = syscall.Kill(pid, sig)
			}
			return
		}
	}
}

// TestRealOpenCodeFirstStartsNeverShareAHome starts several sessions of one person at once in
// one OpenCode home: new, new with a first start that is killed or hangs while it initializes,
// and left by another release. Every session but the killed or hung one runs, and no two tools
// initialize the home together. OLIVARES_TEST_OPENCODE_OLD_BIN names the other release.
func TestRealOpenCodeFirstStartsNeverShareAHome(t *testing.T) {
	bin := os.Getenv("OLIVARES_TEST_OPENCODE_BIN")
	if bin == "" {
		t.Skip("OLIVARES_TEST_OPENCODE_BIN is not set: this regression runs the installed OpenCode")
	}
	bin = realPath(t, bin)
	for _, tc := range []struct {
		name   string
		n      int
		signal syscall.Signal
		lost   int
		older  bool
	}{
		{name: "two in a new home", n: 2},
		{name: "six in a new home", n: 6},
		{name: "the first is killed", n: 4, signal: syscall.SIGKILL, lost: 1},
		{name: "the first hangs", n: 4, signal: syscall.SIGSTOP, lost: 1},
		{name: "a home another release left", n: 6, older: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first := bin
			if tc.older {
				old := os.Getenv("OLIVARES_TEST_OPENCODE_OLD_BIN")
				if old == "" {
					t.Skip("OLIVARES_TEST_OPENCODE_OLD_BIN is not set: this one needs an older OpenCode")
				}
				first = realPath(t, old)
			}
			runner := &oneHomeRunner{Runner: NewProcRunner()}
			f := newRealOpenCode(t, first, runner, 20*time.Second)
			actor := "user:" + model.NewID().String()
			ctx := context.Background()
			folder := func() string { return registerTestWorkspace(t, f.m, f.tenant, realPath(t, t.TempDir())) }
			start := func(workspace string) (runDTO, error) {
				return f.m.createRun(ctx, f.tenant, CreateRunParams{
					Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: actor, ActorKind: model.ActorUser,
					ProviderProfileRef: f.profile.Ref, Model: "qwen3:8b", WorkspaceRef: workspace,
				})
			}
			stop := func(ref string) {
				if _, err := f.m.stopRun(ctx, f.tenant, ref, actor, model.ActorUser); err != nil {
					t.Errorf("stop %s: %v", ref, err)
				}
			}
			if tc.older {
				dto, err := start(folder())
				if err != nil {
					t.Fatalf("the older OpenCode did not start: %v", err)
				}
				stop(dto.RunRef)
				f.m.rt.driverPrograms[providerDriverOpenCode] = bin
			}
			if tc.signal != 0 {
				runner.first = signalWhenItWrites(filepath.Join(f.data, "accounts"), tc.signal)
			}

			refs, errs := make([]string, tc.n), make([]error, tc.n)
			workspaces := make([]string, tc.n)
			for i := range workspaces {
				workspaces[i] = folder()
			}
			began := time.Now()
			var wg sync.WaitGroup
			for i := range tc.n {
				wg.Go(func() {
					dto, err := start(workspaces[i])
					refs[i], errs[i] = dto.RunRef, err
				})
			}
			wg.Wait()
			t.Logf("%d starts settled after %s", tc.n, time.Since(began).Round(time.Millisecond))

			lost := 0
			for i, err := range errs {
				if err != nil {
					lost++
					t.Logf("start %d: %v", i+1, err)
					continue
				}
				if d, _ := f.m.getRun(ctx, f.tenant, refs[i]); d.State != stateRunning && d.State != stateIdle {
					t.Errorf("session %s is %q (%s), want running", refs[i], d.State, d.Reason)
				}
				stop(refs[i])
			}
			if lost != tc.lost {
				t.Errorf("%d starts failed, want %d", lost, tc.lost)
			}
			runner.mu.Lock()
			defer runner.mu.Unlock()
			for _, o := range runner.overlaps {
				t.Error(o)
			}
		})
	}
}

// ---------------------------------------------------------------------------- Claude Code

// claudeVendor is the vendor's sign-in and API on this host's loopback, reached as a company
// proxy is (HTTPS_PROXY and NODE_EXTRA_CA_CERTS): nothing leaves the host. A refresh token is
// good once, as the vendor's are: a second process that refreshes with it is refused, and a
// session signed in with an older access token is too.
type claudeVendor struct {
	proxy string // its address, http://…
	ca    string // the file of the authority its certificate comes from

	mu       sync.Mutex
	issued   int
	grants   []string // each token request: its kind, and whether it was refused
	unknown  []string // the hosts that are not the vendor's
	accepted int      // model requests with the current token
}

// claudeTokenDelay is how long the vendor takes to answer a token request: long enough that
// every other start meets the refresh in flight.
const claudeTokenDelay = 3 * time.Second

func newClaudeVendor(t *testing.T) *claudeVendor {
	t.Helper()
	hosts := []string{"platform.claude.com", "api.anthropic.com", "claude.ai", "claude.com"}
	dir := realPath(t, t.TempDir())
	writeDoorLabPKI(t, dir, "127.0.0.1", hosts...)
	v := &claudeVendor{ca: filepath.Join(dir, "ca.pem")}
	target, err := url.Parse(newToolAnthropic(t).url)
	if err != nil {
		t.Fatal(err)
	}
	messages := httputil.NewSingleHostReverseProxy(target)
	service := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/oauth/token":
			v.token(w, r)
		case strings.HasPrefix(r.URL.Path, "/v1/messages"):
			v.mu.Lock()
			current := v.issued > 0 && r.Header.Get("Authorization") == fmt.Sprintf("Bearer access-%d", v.issued)
			if current {
				v.accepted++
			}
			v.mu.Unlock()
			if !current {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = io.WriteString(w, `{"type":"error","error":{"type":"authentication_error","message":"OAuth token has expired"}}`)
				return
			}
			w.Header().Del("Content-Type")
			messages.ServeHTTP(w, r)
		case strings.HasSuffix(r.URL.Path, "/oauth/profile"):
			_, _ = io.WriteString(w, `{"account":{"uuid":"00000000-0000-4000-8000-000000000001","email":"person@example.invalid","has_claude_max":true},"organization":{"uuid":"00000000-0000-4000-8000-000000000002","organization_type":"claude_max","rate_limit_tier":"default_claude_max_5x"}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{}`)
		}
	})}
	inner, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	outer, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	front := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.Host)
		if r.Method != http.MethodConnect || !slices.Contains(hosts, host) {
			v.mu.Lock()
			v.unknown = append(v.unknown, r.Method+" "+r.Host)
			v.mu.Unlock()
			http.Error(w, "not the vendor's", http.StatusForbidden)
			return
		}
		server, err := net.Dial("tcp", inner.Addr().String())
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		client, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			_ = server.Close()
			return
		}
		_, _ = io.WriteString(client, "HTTP/1.1 200 OK\r\n\r\n")
		go func() { _, _ = io.Copy(server, client); _ = server.Close() }()
		go func() { _, _ = io.Copy(client, server); _ = client.Close() }()
	})}
	go func() {
		_ = service.ServeTLS(inner, filepath.Join(dir, "service.pem"), filepath.Join(dir, "service.key"))
	}()
	go func() { _ = front.Serve(outer) }()
	t.Cleanup(func() { _ = front.Close(); _ = service.Close() })
	v.proxy = "http://" + outer.Addr().String()
	return v
}

func (v *claudeVendor) token(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Kind    string `json:"grant_type"`
		Refresh string `json:"refresh_token"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	time.Sleep(claudeTokenDelay)
	v.mu.Lock()
	defer v.mu.Unlock()
	if in.Kind == "refresh_token" && in.Refresh != fmt.Sprintf("refresh-%d", v.issued) {
		v.grants = append(v.grants, in.Kind+" refused: "+in.Refresh+" was used before")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":"invalid_grant","error_description":"Refresh token not found or invalid"}`)
		return
	}
	v.issued++
	v.grants = append(v.grants, in.Kind)
	_, _ = fmt.Fprintf(w, `{"token_type":"Bearer","access_token":"access-%d","refresh_token":"refresh-%d","expires_in":28800,"scope":"user:inference user:profile user:sessions:claude_code","account":{"uuid":"00000000-0000-4000-8000-000000000001","email_address":"person@example.invalid"},"organization":{"uuid":"00000000-0000-4000-8000-000000000002"}}`, v.issued, v.issued)
}

// environment is what a process of the tool takes to reach the vendor here.
func (v *claudeVendor) environment() []EnvVar {
	return []EnvVar{{Name: "HTTPS_PROXY", Value: v.proxy}, {Name: "HTTP_PROXY", Value: v.proxy}, {Name: "NODE_EXTRA_CA_CERTS", Value: v.ca}}
}

// claudeSignIn is the tool's own sign-in of an account in the given homes, as the console runs
// it: started, and finished with the code a person pastes. finish returns once the tool ended.
func claudeSignIn(t *testing.T, bin, configHome, userHome string, v *claudeVendor) (finish func() error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, bin, "auth", "login", "--claudeai")
	cmd.Dir = userHome
	// The full link carries the state the pasted code must name.
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + userHome, "CLAUDE_CONFIG_DIR=" + configHome, "TERM=dumb", "NO_COLOR=1", "BROWSER=true", "CLAUDE_CODE_FULL_SIGN_IN_LINK=1"}
	for _, e := range v.environment() {
		cmd.Env = append(cmd.Env, e.Name+"="+e.Value)
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	state := make(chan string, 1)
	rest := make(chan string, 1)
	go func() {
		var said strings.Builder
		link := regexp.MustCompile(`authorize\?\S*[?&]state=([\w-]+)`)
		for lines := bufio.NewScanner(out); lines.Scan(); {
			said.WriteString(lines.Text() + "\n")
			if m := link.FindStringSubmatch(lines.Text()); m != nil {
				state <- m[1]
			}
		}
		rest <- said.String()
	}()
	var s string
	select {
	case s = <-state:
	case said := <-rest:
		t.Fatalf("Claude Code's sign-in ended before it named its link:\n%s", said)
	case <-ctx.Done():
		t.Fatal("Claude Code's sign-in named no link")
	}
	return func() error {
		if _, err := io.WriteString(in, "code-1#"+s+"\n"); err != nil {
			return err
		}
		said := <-rest
		if err := cmd.Wait(); err != nil {
			return fmt.Errorf("%w:\n%s", err, said)
		}
		return nil
	}
}

// TestRealClaudeCodeFirstStartsShareAHome starts twenty sessions of one person at once in a
// new Claude Code home, through the product's own launch (each confined, in a process view of
// its own: a lock that trusted a process id would take a live holder for a dead one), and
// sends each a turn. Once on an account whose sign-in has expired, so all twenty need the one
// refresh; once while the person signs in. Every session runs and answers, the refresh token is
// spent once, the sign-in left is the last one, and the tool's configuration is whole.
func TestRealClaudeCodeFirstStartsShareAHome(t *testing.T) {
	for _, bin := range realClaudeBins(t) {
		bin = realPath(t, bin)
		for _, signingIn := range []bool{false, true} {
			name := "the sign-in expired"
			if signingIn {
				name = "while the person signs in"
			}
			t.Run(filepath.Base(filepath.Dir(bin))+"/"+name, func(t *testing.T) { realClaudeFirstStarts(t, bin, signingIn) })
		}
	}
}

func realClaudeFirstStarts(t *testing.T, bin string, signingIn bool) {
	confine.RequireLandlock(t, 0)
	const n = 20
	v := newClaudeVendor(t)
	data, configHome, userHome := realPath(t, t.TempDir()), realPath(t, t.TempDir()), realPath(t, t.TempDir())
	runner := realToolRunner{Runner: NewProcRunner(), edit: func(spec *LaunchSpec) {
		// Only the program and the way to the vendor are the test's.
		spec.Program, spec.NetworkPolicy = bin, nil
		spec.Env = append(spec.Env, v.environment()...)
		spec.Confinement.ReadOnly = append(spec.Confinement.ReadOnly, append([]string{filepath.Dir(bin), filepath.Dir(v.ca)}, testToolReadDirs()...)...)
	}}
	m, _, tenant, _ := newRuntimeHarness(t, WithRunner(runner), WithCredentialSource(staticCred()), WithStopWaitDelay(2*time.Second), WithConfinement([]string{data}, true))
	m.UseExecutionEnvironmentRef(testEnvRef)
	profile := mustCreateProfile(t, m, tenant, CreateProfileInput{Driver: providerDriverClaude, ConfigHome: configHome, UserHome: userHome,
		DisplayName: "One account", AuthSource: AuthSourceAccountHome}).Ref
	ctx := context.Background()
	credentials := filepath.Join(configHome, ".credentials.json")
	finish := func() error { return nil }
	if signingIn {
		finish = claudeSignIn(t, bin, configHome, userHome, v)
	} else if err := os.WriteFile(credentials, []byte(`{"claudeAiOauth":{"accessToken":"access-0","refreshToken":"refresh-0","expiresAt":1000,"scopes":["user:inference","user:profile","user:sessions:claude_code"],"subscriptionType":"max"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	folders, refs, errs := make([]string, n), make([]string, n), make([]error, n)
	workspaces := make([]string, n)
	for i := range n {
		folders[i] = realPath(t, t.TempDir())
		workspaces[i] = registerTestWorkspace(t, m, tenant, folders[i])
	}
	began := time.Now()
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			dto, err := m.createRun(ctx, tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, PermissionMode: "default",
				Actor: "user:u1", ActorKind: model.ActorUser, ProviderProfileRef: profile, WorkspaceRef: workspaces[i]})
			refs[i], errs[i] = dto.RunRef, err
		})
	}
	var signIn error
	wg.Go(func() { signIn = finish() })
	wg.Wait()
	t.Logf("%d sessions running after %s", n, time.Since(began).Round(time.Millisecond))
	if signIn != nil {
		t.Fatalf("the sign-in beside %d starts: %v", n, signIn)
	}
	t.Cleanup(func() {
		for _, ref := range refs {
			if ref != "" {
				_, _ = m.stopRun(context.Background(), tenant, ref, "user:u1", model.ActorUser)
			}
		}
	})
	for i, err := range errs {
		if err != nil {
			t.Fatalf("start %d of %d: %v", i+1, n, err)
		}
	}
	line := []byte(`{"type":"user","message":{"role":"user","content":"Say hi."}}`)
	for i, ref := range refs {
		wg.Go(func() {
			if err := m.sendInput(ctx, tenant, ref, line); err != nil {
				t.Errorf("the first turn of session %d: %v", i+1, err)
			}
		})
	}
	wg.Wait()

	views := map[string]bool{}
	for i, ref := range refs {
		var result struct {
			Type    string `json:"type"`
			IsError bool   `json:"is_error"`
			Result  string `json:"result"`
		}
		for end := time.Now().Add(90 * time.Second); result.Type != "result" && time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			lr, ok := m.rt.getLive(tenant, ref)
			if !ok {
				break
			}
			for _, frame := range lr.ring.readFrom(0).frames {
				if bytes.Contains(frame.Data, []byte(`"type":"result"`)) {
					_ = json.Unmarshal(frame.Data, &result)
				}
			}
		}
		if d, _ := m.getRun(ctx, tenant, ref); result.Type != "result" || result.IsError || (d.State != stateRunning && d.State != stateIdle) {
			t.Errorf("session %d answered %+v and is %q (%s)", i+1, result, d.State, d.Reason)
		}
		for _, pid := range toolProcesses(bin, folders[i]) {
			view, _ := os.Readlink(fmt.Sprintf("/proc/%d/ns/pid", pid))
			views[view] = true
		}
	}
	t.Logf("every turn settled after %s", time.Since(began).Round(time.Millisecond))
	if len(views) != n {
		t.Errorf("the sessions ran in %d process views, want %d: the locks were not measured as the product runs them", len(views), n)
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	want := "refresh_token"
	if signingIn {
		want = "authorization_code"
	}
	if !slices.Equal(v.grants, []string{want}) {
		t.Errorf("the vendor answered the token requests %q, want one %s", v.grants, want)
	}
	if v.accepted < n {
		t.Errorf("the vendor accepted %d model requests, want one of each of %d sessions", v.accepted, n)
	}
	t.Logf("hosts asked for that are not the vendor's: %q", v.unknown)
	raw, err := os.ReadFile(credentials)
	if err != nil {
		t.Fatal(err)
	}
	var left struct {
		SignIn struct {
			Access  string `json:"accessToken"`
			Refresh string `json:"refreshToken"`
		} `json:"claudeAiOauth"`
	}
	if err := json.Unmarshal(raw, &left); err != nil || left.SignIn.Access != "access-1" || left.SignIn.Refresh != "refresh-1" {
		t.Errorf("the sign-in left in the home is %+v (%v), want the one the vendor issued", left.SignIn, err)
	}
	settings, err := os.ReadFile(filepath.Join(configHome, ".claude.json"))
	if err != nil || !json.Valid(settings) {
		t.Errorf("the tool's configuration is not whole (%d bytes, %v)", len(settings), err)
	}
	if bad, _ := filepath.Glob(filepath.Join(configHome, "*corrupted*")); len(bad) > 0 {
		t.Errorf("the tool set damaged files of its home aside: %q", bad)
	}
}
