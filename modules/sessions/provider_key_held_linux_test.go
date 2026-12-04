// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// The session's processes, from inside the session and from the engine's side: none of
// them holds the organization's key, whatever the tool and the kind of key. The test binary
// stands in for the tool behind the product's real boundary (confinement, network
// namespace and the session proxy).

const (
	keyStageEnv  = "OLIVARES_TEST_KEY_STAGE"
	keyModeEnv   = "OLIVARES_TEST_KEY_MODE"
	keyFolderEnv = "OLIVARES_TEST_KEY_FOLDER"
)

// keyStage runs the stage this test binary was started as, and reports whether it was one.
func keyStage(t *testing.T) bool {
	switch os.Getenv(keyStageEnv) {
	case "tool":
		keyToolStage(t)
	case "grandchild":
		waitKeyDone(os.Getenv(keyFolderEnv), "grandchild-ready")
	case "engine":
		tokenEngineStage(t)
	default:
		return false
	}
	return true
}

// waitKeyDone marks this process ready and waits until the engine says it is done.
func waitKeyDone(folder, ready string) {
	if ready != "" {
		_ = os.WriteFile(filepath.Join(folder, ready), nil, 0o600)
	}
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(folder, "done")); err == nil {
			return
		}
	}
}

func keyToolStage(t *testing.T) {
	folder := os.Getenv(keyFolderEnv)
	switch os.Getenv(keyModeEnv) {
	case "environ":
		// A grandchild, as a tool's own subprocess: it inherits the tool's environment.
		gc := exec.Command(os.Args[0], "-test.run=^TestOrganisationKeyNeverReachesTheSessionProcesses$")
		gc.Env = append(os.Environ(), keyStageEnv+"=grandchild")
		if err := gc.Start(); err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if _, err := os.Stat(filepath.Join(folder, "grandchild-ready")); err == nil {
				break
			}
		}
		// Every process environment this session can read, its own included.
		entries, _ := os.ReadDir("/proc")
		for _, e := range entries {
			if _, err := strconv.Atoi(e.Name()); err != nil {
				continue
			}
			if data, err := os.ReadFile("/proc/" + e.Name() + "/environ"); err == nil && len(data) > 0 {
				fmt.Printf("environ %s %s\n", e.Name(), base64.StdEncoding.EncodeToString(data))
			}
		}
		// The session proxy runs in the engine: its memory and environment are not the
		// session's to read (GUARDRAILS.md check 31).
		engine := os.Getenv("OLIVARES_TEST_KEY_ENGINE_PID")
		for _, part := range []string{"mem", "environ"} {
			if f, err := os.Open("/proc/" + engine + "/" + part); err == nil {
				_ = f.Close()
				fmt.Printf("engine-%s opened\n", part)
			} else {
				fmt.Printf("engine-%s refused\n", part)
			}
		}
		fmt.Printf("self %d\nready\n", os.Getpid())
		waitKeyDone(folder, "")
		_ = gc.Wait()
	case "token":
		token := os.Getenv("OPENAI_API_KEY")
		client := &http.Client{Timeout: 10 * time.Second}
		status := func(url, credential string) int {
			req, err := http.NewRequest(http.MethodGet, url, nil)
			if err != nil {
				return 0
			}
			req.Header.Set("Authorization", "Bearer "+credential)
			resp, err := client.Do(req)
			if err != nil {
				return 0
			}
			_ = resp.Body.Close()
			return resp.StatusCode
		}
		fmt.Printf("bound %d\n", status(os.Getenv("OLIVARES_TEST_KEY_PROVIDER")+"/v1/models", token))
		fmt.Printf("other %d\n", status(os.Getenv("OLIVARES_TEST_KEY_OTHER")+"/v1/models", token))
		if foreign := os.Getenv("OLIVARES_TEST_KEY_FOREIGN"); foreign != "" {
			fmt.Printf("foreign %d\n", status(os.Getenv("OLIVARES_TEST_KEY_PROVIDER")+"/v1/models", foreign))
		}
		fmt.Printf("token %s\nready\n", token)
		waitKeyDone(folder, "")
	}
}

// keySession launches the test binary as the tool of the pair's real launch spec: the
// product's environment and network policy, the test's own folder and confinement.
func keySession(t *testing.T, spec LaunchSpec, test, mode string, extra ...EnvVar) (Process, func()) {
	t.Helper()
	folder := t.TempDir()
	spec.Program, spec.Args, spec.Dir = os.Args[0], []string{"-test.run=^" + test + "$"}, folder
	spec.Confinement, spec.ConfinementRequired = &confine.Policy{ReadWrite: []string{folder}}, true
	spec.ConfinementMounts, spec.ConfinementMountsNote, spec.ConfinementFiles, spec.ConfinementNoDelete = confine.Mounts{}, "", nil, nil
	spec.Env = append(spec.Env, append([]EnvVar{{Name: keyStageEnv, Value: "tool"}, {Name: keyModeEnv, Value: mode}, {Name: keyFolderEnv, Value: folder}}, extra...)...)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	proc, err := NewProcRunner().Launch(ctx, spec)
	if err != nil {
		t.Fatalf("launch: %v", err)
	}
	// end tells the session it is done and waits until its process is gone.
	end := sync.OnceFunc(func() {
		_ = os.WriteFile(filepath.Join(folder, "done"), nil, 0o600)
		_, _ = proc.Wait()
	})
	t.Cleanup(end)
	return proc, end
}

// keyLines reads the session's output until it says ready.
func keyLines(t *testing.T, proc Process) []string {
	t.Helper()
	var lines []string
	timeout := time.After(45 * time.Second)
	for {
		select {
		case frame, ok := <-proc.Output():
			if !ok {
				t.Fatalf("the session ended before it was ready: %d lines", len(lines))
			}
			for _, line := range strings.Split(strings.TrimSpace(string(frame.Data)), "\n") {
				if line == "ready" {
					return lines
				}
				lines = append(lines, line)
			}
		case <-timeout:
			t.Fatalf("the session was not ready: %d lines", len(lines))
		}
	}
}

// sessionTree is the pids of root and every descendant, read from the engine's side.
func sessionTree(root int) []int {
	out := []int{root}
	for i := 0; i < len(out); i++ {
		tasks, _ := os.ReadDir("/proc/" + strconv.Itoa(out[i]) + "/task")
		for _, task := range tasks {
			data, _ := os.ReadFile("/proc/" + strconv.Itoa(out[i]) + "/task/" + task.Name() + "/children")
			for _, field := range strings.Fields(string(data)) {
				if pid, err := strconv.Atoi(field); err == nil {
					out = append(out, pid)
				}
			}
		}
	}
	return out
}

func TestOrganisationKeyNeverReachesTheSessionProcesses(t *testing.T) {
	if keyStage(t) {
		return
	}
	confine.RequireLandlock(t, 0)
	for _, pair := range keyPairs() {
		if !pair.proven {
			continue
		}
		t.Run(pair.name, func(t *testing.T) {
			m, tenant := keyHarness(t)
			spec, pair, err := keyPairSpec(t, m, tenant, pair)
			if err != nil {
				t.Fatal(err)
			}
			if spec.NetworkPolicy == nil {
				t.Fatal("a key session has no session proxy")
			}
			if !pair.local {
				// No vendor is reached: a loopback address stands in for its name.
				spec.NetworkPolicy.Providers[0] = "https://127.0.0.1:47811"
			}
			proc, end := keySession(t, spec, "TestOrganisationKeyNeverReachesTheSessionProcesses", "environ",
				EnvVar{Name: "OLIVARES_TEST_KEY_ENGINE_PID", Value: strconv.Itoa(os.Getpid())})
			lines := keyLines(t, proc)
			for _, part := range []string{"mem", "environ"} {
				if !slices.Contains(lines, "engine-"+part+" refused") {
					t.Errorf("the session could open the engine's /proc/<pid>/%s, where the session proxy holds the key", part)
				}
			}
			self, read := "", 0
			for _, line := range lines {
				if rest, ok := strings.CutPrefix(line, "self "); ok {
					self = rest
				}
			}
			for _, line := range lines {
				fields := strings.Fields(line)
				if len(fields) != 3 || fields[0] != "environ" {
					continue
				}
				data, err := base64.StdEncoding.DecodeString(fields[2])
				if err != nil {
					t.Fatal(err)
				}
				read++
				requireNoKey(t, "/proc/"+fields[1]+"/environ, read from inside the session", string(data))
				if fields[1] == self {
					token := ""
					for _, kv := range strings.Split(string(data), "\x00") {
						if value, ok := strings.CutPrefix(kv, pair.keyEnv+"="); ok {
							token = value
						}
					}
					if token == "" || token == testProviderKey {
						t.Errorf("the tool's %s holds no session token", pair.keyEnv)
					}
				}
			}
			if self == "" || read < 2 {
				t.Fatalf("the session read %d process environments (its own: %q), want its own and its subprocess's", read, self)
			}
			// From the engine's side, every process of the session: the helpers too.
			for _, pid := range sessionTree(proc.PID()) {
				if data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/environ"); err == nil {
					requireNoKey(t, "/proc/"+strconv.Itoa(pid)+"/environ of the session, read by the engine's user", string(data))
				}
			}
			end()
		})
	}
}

// keyStandIn is a provider that answers only the organization's key.
type keyStandIn struct {
	*httptest.Server
	mu                  sync.Mutex
	withKey, otherCreds int
}

func newKeyStandIn(t *testing.T, acceptKey bool) *keyStandIn {
	t.Helper()
	s := &keyStandIn{}
	s.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		s.mu.Lock()
		if auth == "Bearer "+testProviderKey {
			s.withKey++
		} else if auth != "" {
			s.otherCreds++
		}
		s.mu.Unlock()
		if !acceptKey || auth != "Bearer "+testProviderKey {
			http.Error(w, "invalid key", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"object":"list","data":[]}`))
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *keyStandIn) counts() (withKey, other int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.withKey, s.otherCreds
}

// The session token, copied out by hand, gets no answer from the provider: sent from
// outside the session, from another person's session, to another host through the same
// proxy, or after the run ended.
func TestSessionTokenIsUselessOutsideItsSession(t *testing.T) {
	if keyStage(t) {
		return
	}
	confine.RequireLandlock(t, 0)
	provider, other := newKeyStandIn(t, true), newKeyStandIn(t, false)
	roots := filepath.Join(t.TempDir(), "provider.pem")
	// httptest's TLS servers share one certificate: trusting it trusts both.
	if err := os.WriteFile(roots, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: provider.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	// The engine runs in a child that trusts the stand-ins, as the engine trusts a vendor.
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSessionTokenIsUselessOutsideItsSession$", "-test.v")
	cmd.Env = append(os.Environ(), keyStageEnv+"=engine", "OLIVARES_TEST_KEY_PROVIDER="+provider.URL, "OLIVARES_TEST_KEY_OTHER="+other.URL,
		"SSL_CERT_FILE="+roots, "SSL_CERT_DIR="+filepath.Dir(roots))
	output, err := cmd.CombinedOutput()
	if err != nil {
		requireNoKey(t, "the engine stage's output", string(output))
		t.Fatalf("engine stage: %v\n%s", err, strings.ReplaceAll(string(output), testProviderKey, "[key]"))
	}
	if withKey, _ := provider.counts(); withKey != 2 {
		t.Errorf("the provider answered the key %d times, want 2 (one turn of each session)", withKey)
	}
	if withKey, otherCreds := other.counts(); withKey+otherCreds != 0 {
		t.Errorf("another host of the session received %d request(s) carrying a credential", withKey+otherCreds)
	}
}

func tokenEngineStage(t *testing.T) {
	m, tenant := keyHarness(t)
	providerURL, otherURL := os.Getenv("OLIVARES_TEST_KEY_PROVIDER"), os.Getenv("OLIVARES_TEST_KEY_OTHER")
	session := func(name, foreign string) (map[string]string, func()) {
		pair := keyPair{name: name, driver: providerDriverCodex, keyEnv: "OPENAI_API_KEY", proven: true,
			in: CreateProviderRecordInput{Kind: ProviderKindOpenAI, DisplayName: name, BaseURL: providerURL + "/v1", APIKey: testProviderKey}}
		spec, _, err := keyPairSpec(t, m, tenant, pair)
		if err != nil {
			t.Fatal(err)
		}
		if spec.NetworkPolicy == nil {
			t.Fatal("a key session has no session proxy")
		}
		// A second destination of the session, as a package registry is.
		spec.NetworkPolicy.Providers = append(spec.NetworkPolicy.Providers, otherURL)
		proc, end := keySession(t, spec, "TestSessionTokenIsUselessOutsideItsSession", "token",
			EnvVar{Name: "OLIVARES_TEST_KEY_PROVIDER", Value: providerURL}, EnvVar{Name: "OLIVARES_TEST_KEY_OTHER", Value: otherURL},
			EnvVar{Name: "OLIVARES_TEST_KEY_FOREIGN", Value: foreign})
		got := map[string]string{}
		for _, line := range keyLines(t, proc) {
			if k, v, ok := strings.Cut(line, " "); ok {
				got[k] = v
			}
		}
		return got, end
	}
	direct := func(token string) int {
		req, err := http.NewRequest(http.MethodGet, providerURL+"/v1/models", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := (&http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{}}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}

	a, endA := session("Session A", "")
	tokenA := a["token"]
	if tokenA == "" {
		t.Fatal("session A printed no token")
	}
	if a["bound"] != "200" {
		t.Fatalf("session A's own turn = %s, want 200 through its proxy", a["bound"])
	}
	if a["other"] != "403" {
		t.Errorf("session A's token to another host of the session = %s, want 403", a["other"])
	}
	if code := direct(tokenA); code != http.StatusUnauthorized {
		t.Errorf("session A's token sent from outside the session = %d, want 401", code)
	}
	b, endB := session("Session B", tokenA)
	if b["bound"] != "200" {
		t.Fatalf("session B's own turn = %s, want 200", b["bound"])
	}
	if b["foreign"] != "403" {
		t.Errorf("session A's token sent from session B = %s, want 403", b["foreign"])
	}
	// Both runs end: their processes and their proxies are gone.
	endA()
	endB()
	if code := direct(tokenA); code != http.StatusUnauthorized {
		t.Errorf("session A's token after its run = %d, want 401", code)
	}
}
