// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/engine/enginetest"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// Two servers, one PostgreSQL database and one data directory, as a cluster runs them. Each server is
// `olivares serve` in a process of its own (TestMain runs this binary as the CLI), and the tests reach it
// only through its HTTPS address, as a person's browser does.

// clusterTool stands in for Claude Code. It keeps what the real one keeps in its configuration home: the
// sign-in, and one transcript per conversation, which it needs to go on with that conversation.
const clusterTool = `
import json, os, re, sys, time, uuid

args = sys.argv[1:]
config = os.environ.get("CLAUDE_CONFIG_DIR") or os.path.join(os.environ["HOME"], ".claude")
login = os.path.join(config, ".credentials.json")

def say(frame):
    print(json.dumps(frame), flush=True)

def refuse(why):
    print(why, file=sys.stderr, flush=True)
    sys.exit(1)

if args[:1] == ["--version"]:
    print("2.1.0 (Claude Code)")
    sys.exit(0)
if args[:2] == ["auth", "status"]:
    on = os.path.exists(login)
    say({"loggedIn": on, "authMethod": "claude.ai" if on else "none", "email": "cluster@example.test" if on else ""})
    sys.exit(0)
if args[:2] == ["auth", "login"]:
    print("https://claude.com/cai/oauth/authorize?state=cluster", flush=True)
    code = sys.stdin.readline().strip()
    if not code:
        sys.exit(1)
    os.makedirs(config, exist_ok=True)
    with open(login, "w") as f:
        json.dump({"claudeAiOauth": {"accessToken": "cluster-fixture"}}, f)
    sys.exit(0)
if "--no-session-persistence" in args:  # the engine's own reads of the tool
    say({"type": "system", "subtype": "init", "session_id": "read"})
    sys.exit(0)
if not os.path.exists(login):
    refuse("Not logged in")

conversation = args[args.index("--resume") + 1] if "--resume" in args else str(uuid.uuid4())
folder = os.path.join(config, "projects", re.sub("[^A-Za-z0-9]", "-", os.getcwd()))
transcript = os.path.join(folder, conversation + ".jsonl")
said = []
if "--resume" in args:
    if not os.path.exists(transcript):
        refuse("No conversation found with session ID: " + conversation)
    with open(transcript) as f:
        for line in f:
            entry = json.loads(line)
            if entry["type"] == "user":
                said.append(entry["message"]["content"])
os.makedirs(folder, exist_ok=True)
say({"type": "system", "subtype": "init", "session_id": conversation, "cwd": os.getcwd(), "model": "cluster"})
for line in sys.stdin:
    frame = json.loads(line)
    if frame.get("type") == "control_request":
        say({"type": "control_response", "response": {"subtype": "success", "request_id": frame.get("request_id"), "response": {}}})
        continue
    if frame.get("type") != "user":
        continue
    content = frame["message"]["content"]
    text = content if isinstance(content, str) else "".join(part.get("text", "") for part in content)
    said.append(os.path.expandvars(text))
    answer = {"role": "assistant", "content": [{"type": "text", "text": "heard: " + " | ".join(said)}]}
    with open(transcript, "a") as f:
        for kind, message in (("user", {"role": "user", "content": said[-1]}), ("assistant", answer)):
            f.write(json.dumps({"type": kind, "sessionId": conversation, "uuid": str(uuid.uuid4()),
                                "timestamp": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()), "message": message}) + "\n")
    say({"type": "assistant", "session_id": conversation, "message": answer})
    say({"type": "result", "subtype": "success", "is_error": False, "session_id": conversation, "result": answer["content"][0]["text"]})
`

// cluster is what its servers share.
type cluster struct {
	t    *testing.T
	pg   enginetest.DSNs
	dir  string // the data directory
	tool string

	// The person who works here, and what they have.
	email, password, token, tenant, seed string
	step                                 int64
}

func newCluster(t *testing.T) *cluster {
	t.Helper()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal("the stand-in for the tool needs python3")
	}
	c := &cluster{t: t, pg: enginetest.IsolatedPostgresSplitOwner(t), dir: filepath.Join(t.TempDir(), "data"),
		tool: filepath.Join(t.TempDir(), "claude"), email: "cluster@example.test", password: "cluster-fixture-2026!"}
	if err := os.MkdirAll(filepath.Join(c.dir, "home"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(c.tool, []byte("#!"+python+clusterTool), 0o700); err != nil { // #nosec G306 -- a program
		t.Fatal(err)
	}
	return c
}

// clusterServer is one server: its process, its address and what it printed.
type clusterServer struct {
	c     *cluster
	name  string
	url   string
	cmd   *exec.Cmd
	out   *syncBuf
	ended chan struct{}
	web   *http.Client
}

// clusterKey is the value of CLUSTER_KEY in a server's environment, which an administrator can give a session.
const clusterKey = "given-to-the-session-7c1f0a9be2d4"

// env is the environment of a server, and of olivares on its machine.
func (c *cluster) env() []string {
	env := append(os.Environ(), "OLIVARES_CLI_TRAMPOLINE=1", "OLIVARES_DSN="+c.pg.App, "OLIVARES_OWNER_DSN="+c.pg.Owner,
		"OLIVARES_ADMIN_DSN="+c.pg.Admin, "HOME="+filepath.Join(c.dir, "home"), envSessionClaudeBin+"="+c.tool, "CLUSTER_KEY="+clusterKey)
	for _, name := range []string{"OLIVARES_SOURCES_CONFIG", "OLIVARES_AGENT_GATEWAY_CONFIG", "OLIVARES_HOOK_PEP_CONFIG",
		"OLIVARES_COMMUNICATION_ACTIVATION", envSessionTokenFile, envSessionRuntimeWIF} {
		env = append(env, name+"=")
	}
	return env
}

// start starts a server on the cluster's database and data directory.
func (c *cluster) start(name string) *clusterServer {
	c.t.Helper()
	listen := fmt.Sprintf("127.0.0.1:%d", freeLoopbackPort(c.t))
	s := &clusterServer{c: c, name: name, url: "https://" + listen, out: &syncBuf{}, ended: make(chan struct{}),
		web: &http.Client{Timeout: 45 * time.Second, Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, // #nosec G402 -- the loopback address of this test's own process
		}}}
	s.cmd = exec.Command(os.Args[0], "serve", "--listen", listen, "--grpc-listen", fmt.Sprintf("127.0.0.1:%d", freeLoopbackPort(c.t)),
		"--data-dir", c.dir, "--engine", "postgres", "--dsn", "env:OLIVARES_DSN", "--owner-dsn", "env:OLIVARES_OWNER_DSN",
		"--admin-dsn", "env:OLIVARES_ADMIN_DSN")
	s.cmd.Env = c.env()
	s.cmd.Stdout, s.cmd.Stderr = s.out, s.out
	if err := s.cmd.Start(); err != nil {
		c.t.Fatal(err)
	}
	go func() { _ = s.cmd.Wait(); close(s.ended) }()
	c.t.Cleanup(func() {
		s.powerOff()
		if c.t.Failed() {
			c.t.Logf("server %s printed:\n%s", name, lastLines(s.out.String(), 120))
		}
	})
	return s
}

// lastLines is the end of a log, without the values this test gave the servers.
func lastLines(text string, n int) string {
	lines := strings.Split(text, "\n")
	return strings.Join(lines[max(0, len(lines)-n):], "\n")
}

// processTree is pid and every process it started that still runs.
func processTree(pid int) []int {
	children := map[int][]int{}
	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		child, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		raw, err := os.ReadFile(filepath.Join("/proc", e.Name(), "stat"))
		if err != nil {
			continue
		}
		// The name is in parentheses and may hold any byte; the state and the parent follow it.
		fields := strings.Fields(string(raw[bytes.LastIndexByte(raw, ')')+1:]))
		if len(fields) > 1 {
			if parent, err := strconv.Atoi(fields[1]); err == nil {
				children[parent] = append(children[parent], child)
			}
		}
	}
	tree := []int{pid}
	for i := 0; i < len(tree); i++ {
		tree = append(tree, children[tree[i]]...)
	}
	return tree
}

// processRuns reports whether pid is a process that has not ended; one that nobody has waited for has.
func processRuns(pid int) bool {
	raw, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return false
	}
	state := strings.TrimSpace(string(raw[bytes.LastIndexByte(raw, ')')+1:]))
	return !strings.HasPrefix(state, "Z") && !strings.HasPrefix(state, "X")
}

// powerOff ends the server and everything it started at once, as when its machine loses its power.
func (s *clusterServer) powerOff() {
	select {
	case <-s.ended:
		return
	default:
	}
	tree := processTree(s.cmd.Process.Pid)
	for _, pid := range tree {
		_ = syscall.Kill(pid, syscall.SIGSTOP) // so that nobody sees another one end
	}
	for _, pid := range tree {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
	<-s.ended
}

// call makes one request as the cluster's person and returns the status, the answer and its text; the
// status is 0 when the server did not answer.
func (s *clusterServer) call(method, path string, body any) (int, map[string]any, string) {
	var payload io.Reader
	if raw, ok := body.([]byte); ok {
		payload = bytes.NewReader(raw)
	} else if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			panic(err)
		}
		payload = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(s.c.t.Context(), method, s.url+path, payload)
	if err != nil {
		panic(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if s.c.token != "" {
		req.Header.Set("Authorization", "Bearer "+s.c.token)
	}
	if s.c.tenant != "" {
		req.Header.Set("X-Olivares-Tenant", s.c.tenant)
	}
	resp, err := s.web.Do(req)
	if err != nil {
		return 0, nil, err.Error()
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, nil, err.Error()
	}
	var answer map[string]any
	_ = json.Unmarshal(raw, &answer)
	return resp.StatusCode, answer, string(raw)
}

// do is call with an answer that must have one of the given status codes.
func (s *clusterServer) do(t *testing.T, method, path string, body any, want ...int) map[string]any {
	t.Helper()
	code, answer, raw := s.call(method, path, body)
	if !slices.Contains(want, code) {
		t.Fatalf("server %s: %s %s = %d, want %v: %s", s.name, method, path, code, want, raw)
	}
	return answer
}

// askUntil asks again until ask reports that it has its answer, and fails with the last thing it said.
func askUntil(t *testing.T, within time.Duration, what string, ask func() (bool, string)) {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		ok, said := ask()
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("not within %s: %s; the last answer was: %s", within, what, said)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// awaitReady waits until the server answers /readyz with status: 200 when it leads, 503 when it stands by.
func (s *clusterServer) awaitReady(t *testing.T, status int) {
	t.Helper()
	askUntil(t, 2*time.Minute, fmt.Sprintf("server %s answers /readyz with %d", s.name, status), func() (bool, string) {
		select {
		case <-s.ended:
			t.Fatalf("server %s ended", s.name)
		default:
		}
		code, answer, raw := s.call("GET", "/readyz", nil)
		return code == status && (status != http.StatusServiceUnavailable || answer["status"] == "standby"), fmt.Sprintf("%d %s", code, raw)
	})
}

// authority is the certificate a browser was asked to trust for this server.
func (s *clusterServer) authority(t *testing.T) string {
	t.Helper()
	conn, err := tls.Dial("tcp", strings.TrimPrefix(s.url, "https://"), &tls.Config{InsecureSkipVerify: true}) // #nosec G402 -- as above
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	chain := conn.ConnectionState().PeerCertificates
	sum := sha256.Sum256(chain[len(chain)-1].Raw)
	return hex.EncodeToString(sum[:])
}

// setUp makes the first person of the installation and signs them in.
func (s *clusterServer) setUp(t *testing.T) {
	t.Helper()
	c := s.c
	var setup string
	askUntil(t, time.Minute, "the server prints its setup token", func() (bool, string) {
		setup = setupTokenShape.FindString(s.out.String())
		return setup != "", "nothing"
	})
	made := s.do(t, "POST", "/v1/setup", map[string]any{"token": setup, "email": c.email, "password": c.password}, http.StatusCreated)
	organization, _ := made["organization"].(map[string]any)
	tenant, _ := organization["tenant_id"].(string)
	c.token, _ = s.do(t, "POST", "/v1/auth/login", map[string]any{"email": c.email, "password": c.password}, http.StatusOK)["token"].(string)
	c.tenant = tenant
	if c.token == "" || c.tenant == "" {
		t.Fatal("the setup did not give a session and an organization")
	}
}

// addSecondFactor gives the person an authenticator app.
func (s *clusterServer) addSecondFactor(t *testing.T) {
	t.Helper()
	c := s.c
	c.seed, _ = s.do(t, "POST", "/v1/auth/totp/enrol", map[string]any{}, http.StatusOK)["secret"].(string) //nolint:misspell // API route, a user contract
	s.do(t, "POST", "/v1/auth/totp/activate", map[string]any{"code": nextTOTP(t, c.seed, &c.step)}, http.StatusOK)
}

// signIn signs the person in with their password and the app's code.
func (s *clusterServer) signIn(t *testing.T) {
	t.Helper()
	c := s.c
	login := s.do(t, "POST", "/v1/auth/login", map[string]any{"email": c.email, "password": c.password}, http.StatusOK)
	if login["mfa_required"] != true {
		t.Fatalf("server %s does not ask for the second factor: %v", s.name, login)
	}
	done := s.do(t, "POST", "/v1/auth/totp/challenge", map[string]any{"mfa_token": login["mfa_token"], "code": nextTOTP(t, c.seed, &c.step)}, http.StatusOK)
	token, _ := done["token"].(string)
	if token == "" {
		t.Fatalf("server %s took the code and gave no session: %v", s.name, done)
	}
	c.token = token
}

// signInTool signs the organization's Claude Code in, as Settings does, and returns the profile that
// sessions on that sign-in use.
func (s *clusterServer) signInTool(t *testing.T) string {
	t.Helper()
	flow := s.do(t, "POST", "/v1/m/agenttools/sign-in", map[string]any{"driver": "claude", "tenant_id": s.c.tenant}, http.StatusAccepted)
	id, _ := flow["id"].(string)
	askUntil(t, time.Minute, "the tool asks for the code", func() (bool, string) {
		_, flow, raw := s.call("GET", "/v1/m/agenttools/sign-in/"+id, nil)
		return flow["state"] == "needs_code", raw
	})
	s.do(t, "POST", "/v1/m/agenttools/sign-in/"+id+"/code", map[string]any{"code": "cluster-code"}, http.StatusOK, http.StatusAccepted)
	askUntil(t, time.Minute, "the tool is signed in", func() (bool, string) {
		_, status, raw := s.call("GET", "/v1/m/agenttools/sign-in?driver=claude&tenant_id="+url.QueryEscape(s.c.tenant), nil)
		return status["signed_in"] == true, raw
	})
	return s.profile(t)
}

// profile is the profile on the organization's own sign-in.
func (s *clusterServer) profile(t *testing.T) string {
	t.Helper()
	resolved := s.do(t, "POST", "/v1/m/sessions/provider-profiles/resolve", map[string]any{"driver": "claude"}, http.StatusOK)
	profile, _ := resolved["profile"].(map[string]any)
	ref, _ := profile["profile_ref"].(string)
	if resolved["reason"] != "own_login" || ref == "" {
		t.Fatalf("server %s does not offer the stored sign-in: %v", s.name, resolved)
	}
	return ref
}

// myFiles is the person's own folder.
func (s *clusterServer) myFiles(t *testing.T) string {
	t.Helper()
	items, _ := s.do(t, "GET", "/v1/m/sessions/workspaces", nil, http.StatusOK)["items"].([]any)
	for _, item := range items {
		if folder, _ := item.(map[string]any); folder["name"] == "My files" {
			ref, _ := folder["workspace_ref"].(string)
			return ref
		}
	}
	t.Fatalf("server %s does not list My files: %v", s.name, items)
	return ""
}

// clusterSession is one session as the server told of it.
type clusterSession struct {
	ref string
	pid float64
}

// startSession starts a session in folder on the sign-in of profile, with what else it is given.
func (s *clusterServer) startSession(t *testing.T, name, folder, profile string, given map[string]any) clusterSession {
	t.Helper()
	terms := map[string]any{"name": name, "transport": "stream-json", "permission_mode": "default",
		"isolation": "native", "workspace_ref": folder, "provider_profile_ref": profile}
	maps.Copy(terms, given)
	run := s.do(t, "POST", "/v1/m/sessions/runs", terms, http.StatusCreated)
	pid, _ := run["pid"].(float64)
	ref, _ := run["run_ref"].(string)
	if run["state"] != "running" || ref == "" || pid == 0 {
		t.Fatalf("server %s: session %q did not start: %v", s.name, name, run)
	}
	return clusterSession{ref: ref, pid: pid}
}

// ask sends text to the session and waits until its conversation holds answer.
func (s *clusterServer) ask(t *testing.T, session clusterSession, text, answer string) {
	t.Helper()
	s.do(t, "POST", "/v1/m/sessions/runs/"+session.ref+"/input", map[string]any{"text": text}, http.StatusAccepted)
	s.awaitMessage(t, session, answer)
}

func (s *clusterServer) awaitMessage(t *testing.T, session clusterSession, text string) {
	t.Helper()
	askUntil(t, time.Minute, fmt.Sprintf("the conversation on server %s holds %q", s.name, text), func() (bool, string) {
		code, _, raw := s.call("GET", "/v1/m/sessions/runs/"+session.ref+"/messages?role=all&text=1", nil)
		return code == http.StatusOK && strings.Contains(raw, text), fmt.Sprintf("%d %s", code, raw)
	})
}

// losesTheLead pauses the server, ends the database session it leads with, waits until next leads and
// lets it run again: a machine that stalled or was cut off from the database, and came back.
func (s *clusterServer) losesTheLead(t *testing.T, next *clusterServer) {
	t.Helper()
	if err := s.cmd.Process.Signal(syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("pgx", s.c.pg.Superuser)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var ended bool
	if err := db.QueryRowContext(t.Context(), `SELECT pg_terminate_backend(pid) FROM pg_locks
 WHERE locktype = 'advisory' AND granted AND objsubid = 1
 AND database = (SELECT oid FROM pg_database WHERE datname = current_database())
 AND ((classid::bigint << 32) | objid::bigint) = hashtextextended('olivares.leader.v1', 0)`).Scan(&ended); err != nil || !ended {
		t.Fatalf("end the database session of the server that leads: %t, %v", ended, err)
	}
	next.awaitReady(t, http.StatusOK)
	if err := s.cmd.Process.Signal(syscall.SIGCONT); err != nil {
		t.Fatal(err)
	}
}

// What a person has when one server leads is there when the next one does, however the first one ended:
// the files they saved, their conversations, the tool's sign-in and their second factor. A session that
// ran goes on, and no process of it is left on the server that led before.
func TestTheNextServerGoesOnWhereTheOneThatLedStopped(t *testing.T) {
	confine.RequireLandlock(t, 0)
	confine.RequireConfined(t, confine.MountsUnavailable()) // no session starts without
	for _, end := range []struct {
		name string
		lead func(t *testing.T, one, two *clusterServer)
	}{
		{"it is stopped", func(t *testing.T, one, _ *clusterServer) {
			if err := one.cmd.Process.Signal(syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
			select {
			case <-one.ended:
			case <-time.After(95 * time.Second):
				t.Fatal("the server did not stop within 95 seconds")
			}
		}},
		{"its machine dies", func(_ *testing.T, one, _ *clusterServer) { one.powerOff() }},
		{"it is cut off and comes back", func(t *testing.T, one, two *clusterServer) { one.losesTheLead(t, two) }},
	} {
		t.Run(end.name, func(t *testing.T) {
			c := newCluster(t)
			one := c.start("one")
			one.awaitReady(t, http.StatusOK)
			two := c.start("two")
			two.awaitReady(t, http.StatusServiceUnavailable)

			one.setUp(t)
			profile, folder := one.signInTool(t), one.myFiles(t)
			raw := "/v1/m/sessions/workspaces/" + folder + "/files/raw?path=note.txt"
			one.do(t, "PUT", raw, []byte("saved on the first server"), http.StatusOK, http.StatusCreated, http.StatusNoContent)
			before := one.startSession(t, "before", folder, profile, nil)
			one.ask(t, before, "blue heron", "heard: blue heron")
			one.addSecondFactor(t)
			trusted := one.authority(t)

			end.lead(t, one, two)
			two.awaitReady(t, http.StatusOK)

			t.Run("the certificate people trusted", func(t *testing.T) {
				if got := two.authority(t); got != trusted {
					t.Errorf("the next server has another certificate authority: %s, not %s", got, trusted)
				}
			})
			t.Run("the second factor", two.signIn)
			t.Run("the saved file", func(t *testing.T) {
				if code, file, text := two.call("GET", raw, nil); code != http.StatusOK || file["content"] != "saved on the first server" {
					t.Errorf("the file = %d %q", code, text)
				}
			})
			t.Run("the conversation", func(t *testing.T) { two.awaitMessage(t, before, "heard: blue heron") })
			t.Run("the session that ran", func(t *testing.T) {
				run := "/v1/m/sessions/runs/" + before.ref
				goesOn := func(state map[string]any) bool { // «idle» is a session whose tool runs and waits for its person
					pid, _ := state["pid"].(float64)
					return (state["state"] == "running" || state["state"] == "idle") && pid != 0 && pid != before.pid
				}
				// The next server takes it up by itself. One that only says it ended leaves that to its person.
				for deadline := time.Now().Add(time.Minute); ; time.Sleep(500 * time.Millisecond) {
					code, state, raw := two.call("GET", run, nil)
					if code == http.StatusOK && goesOn(state) {
						break
					}
					if time.Now().Before(deadline) {
						continue
					}
					if state["state"] != "stopped" && state["state"] != "failed" {
						t.Fatalf("a minute after the failover the session is not taken up and not ended: %d %s", code, raw)
					}
					two.do(t, "POST", run+"/resume", map[string]any{}, http.StatusOK, http.StatusCreated, http.StatusAccepted)
					askUntil(t, time.Minute, "the resumed session runs", func() (bool, string) {
						_, state, raw := two.call("GET", run, nil)
						return goesOn(state), raw
					})
					break
				}
				two.ask(t, before, "and red fox", "heard: blue heron | and red fox")
			})
			t.Run("a new session on the stored sign-in", func(t *testing.T) {
				after := two.startSession(t, "after", two.myFiles(t), two.profile(t), nil)
				two.ask(t, after, "new here", "heard: new here")
			})
			t.Run("the server that led before", func(t *testing.T) {
				askUntil(t, time.Minute, "the session's process of the first server ends", func() (bool, string) {
					return !processRuns(int(before.pid)), fmt.Sprintf("process %.0f runs", before.pid)
				})
				select {
				case <-one.ended:
				default:
					one.awaitReady(t, http.StatusServiceUnavailable)
				}
			})
		})
	}
}

// A backup runs where its schedule is, whichever server leads: one on a server that stands by carries the
// database and the data directory that they share, and records its entry.
func TestAServerThatStandsByTakesTheBackupOfAll(t *testing.T) {
	c := newCluster(t)
	one := c.start("one")
	one.awaitReady(t, http.StatusOK)
	one.setUp(t)
	two := c.start("two") // the last one to start is the one that olivares asks on this machine
	two.awaitReady(t, http.StatusServiceUnavailable)

	db, err := sql.Open("pgx", c.pg.Superuser)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var major int
	if err := db.QueryRowContext(t.Context(), "SELECT current_setting('server_version_num')::int / 10000").Scan(&major); err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(c.dir, "scheduled.drbundle")
	for range 2 { // the second one finds the bundle of the first in the data directory
		backup := exec.Command(os.Args[0], "dr", "backup", "--engine", "postgres", "--data-dir", c.dir, "--dsn", "env:OLIVARES_DSN",
			"--owner-dsn", "env:OLIVARES_OWNER_DSN", "--admin-dsn", "env:OLIVARES_ADMIN_DSN", "--passphrase-file", passphraseFile(t),
			"--pg-dump", filepath.Join(pgClientBinDir(t, major), "pg_dump"), "--out", bundle)
		backup.Env = c.env()
		if out, err := backup.CombinedOutput(); err != nil {
			t.Fatalf("the backup on the server that stands by: %v\n%s", err, out)
		}
	}
	if info, err := os.Stat(bundle); err != nil || info.Size() == 0 {
		t.Fatalf("the bundle: %v, %v", info, err)
	}
	var entries int
	if err := db.QueryRowContext(t.Context(), "SELECT count(*) FROM audit_events WHERE action = 'dr.backup.created'").Scan(&entries); err != nil || entries != 2 {
		t.Fatalf("the ledger holds %d entries of the two backups, %v", entries, err)
	}
	one.awaitReady(t, http.StatusOK) // and nobody lost the lead for it
}

// A restore of such a backup gives a new server what these servers had: the files and the second factor. The
// backup carries nothing that a session was given while it ran.
func TestARestoreBringsBackWhatServersWithOneDataDirectoryHad(t *testing.T) {
	confine.RequireLandlock(t, 0)
	confine.RequireConfined(t, confine.MountsUnavailable()) // no session starts without
	stampVersion(t)                                         // a restore takes only the bundles of a release
	c := newCluster(t)
	one := c.start("one")
	one.awaitReady(t, http.StatusOK)
	two := c.start("two")
	two.awaitReady(t, http.StatusServiceUnavailable)

	one.setUp(t)
	profile, folder := one.signInTool(t), one.myFiles(t)
	raw := "/v1/m/sessions/workspaces/" + folder + "/files/raw?path=note.txt"
	one.do(t, "PUT", raw, []byte("saved before the backup"), http.StatusOK, http.StatusCreated, http.StatusNoContent)
	session := one.startSession(t, "with a key", folder, profile, map[string]any{"env_allow": []string{"CLUSTER_KEY"}})
	one.ask(t, session, "the key is $CLUSTER_KEY", "heard: the key is ")
	if len(filesWith(t, c.dir, clusterKey)) == 0 {
		t.Fatal("the tool wrote the key nowhere, so the backup has nothing to leave out")
	}
	one.addSecondFactor(t)

	db, err := sql.Open("pgx", c.pg.Superuser)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var major int
	if err := db.QueryRowContext(t.Context(), "SELECT current_setting('server_version_num')::int / 10000").Scan(&major); err != nil {
		t.Fatal(err)
	}
	client, passphrase, bundle := pgClientBinDir(t, major), passphraseFile(t), filepath.Join(t.TempDir(), "all.drbundle")
	if out, err := runDR(t, "backup", "--engine", "postgres", "--data-dir", c.dir, "--dsn", c.pg.App, "--owner-dsn", c.pg.Owner,
		"--admin-dsn", c.pg.Admin, "--passphrase-file", passphrase, "--pg-dump", filepath.Join(client, "pg_dump"), "--out", bundle); err != nil {
		t.Fatalf("the backup beside the server that stands by: %v\n%s", err, out)
	}

	restored := newCluster(t)
	restored.email, restored.password, restored.tenant, restored.seed, restored.step = c.email, c.password, c.tenant, c.seed, c.step
	// As the guide says: every server is stopped, and a restore puts the folders back where they were.
	one.powerOff()
	two.powerOff()
	if err := os.Rename(c.dir, c.dir+"-before"); err != nil {
		t.Fatal(err)
	}
	restored.dir = c.dir
	if out, err := runDR(t, "restore", "--engine", "postgres", "--data-dir", restored.dir, "--dsn", restored.pg.App, "--owner-dsn", restored.pg.Owner,
		"--admin-dsn", restored.pg.Admin, "--passphrase-file", passphrase, "--pg-restore", filepath.Join(client, "pg_restore"), "--in", bundle); err != nil {
		t.Fatalf("the restore: %v\n%s", err, out)
	}
	if holding := filesWith(t, restored.dir, clusterKey); len(holding) > 0 {
		t.Errorf("the backup carried the key that the session was given, in %v", holding)
	}
	if err := os.MkdirAll(filepath.Join(restored.dir, "home"), 0o700); err != nil {
		t.Fatal(err)
	}
	three := restored.start("three")
	three.awaitReady(t, http.StatusOK)
	three.signIn(t)
	if code, file, text := three.call("GET", raw, nil); code != http.StatusOK || file["content"] != "saved before the backup" {
		t.Errorf("the file after the restore = %d %q", code, text)
	}
}

// filesWith is every file under dir that holds text.
func filesWith(t *testing.T, dir, text string) (holding []string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) { // the servers go on
			return nil
		}
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		raw, err := os.ReadFile(path)
		if err == nil && bytes.Contains(raw, []byte(text)) {
			holding = append(holding, strings.TrimPrefix(path, dir))
		}
		if errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return holding
}
