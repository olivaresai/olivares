// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/cliruntime"
)

// THE START QUEUE BETWEEN PEOPLE: a person's place counts only their own starts, one person's
// many starts do not hold another's behind them all, a read of a tool home never runs while a
// start initializes it, an engine that stops ends a waiting resume as its own stop, and a
// start that waited longer than its lease keeps the lease the queue renewed. Every test here
// goes through the engine's create, resume, read and stop paths only.

// orderRunner is the stand-in tool that also remembers, in order, the home each launch
// initialized in.
type orderRunner struct {
	*homeToolRunner
	mu    sync.Mutex
	homes []string
}

func (r *orderRunner) Launch(ctx context.Context, spec LaunchSpec) (Process, error) {
	r.mu.Lock()
	r.homes = append(r.homes, canonicalPath(standInHome(spec)))
	r.mu.Unlock()
	return r.homeToolRunner.Launch(ctx, spec)
}

func (r *orderRunner) order() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.homes)
}

func canonicalPath(p string) string {
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real
	}
	return filepath.Clean(p)
}

// profileIn makes a Claude Code profile with a tool home of its own and returns its ref and
// that home (the folder the stand-in initializes).
func profileIn(t *testing.T, m *Module, tenant model.TenantID, name string) (ref, home string) {
	t.Helper()
	if m.rt.environmentRef == "" {
		m.UseExecutionEnvironmentRef(testEnvRef)
	}
	cfg := t.TempDir()
	return mustCreateProfile(t, m, tenant, CreateProfileInput{
		Driver: "claude", ConfigHome: cfg, UserHome: t.TempDir(), DisplayName: name,
	}).Ref, canonicalPath(cfg)
}

func secondTenant(t *testing.T, st store.Store) model.TenantID {
	t.Helper()
	var tenant model.TenantID
	if err := st.System(context.Background(), func(sys store.SystemScope) error {
		org, err := sys.CreateOrg(context.Background(), model.Org{Name: "beta", Slug: "beta", Status: model.StatusActive})
		tenant = org.TenantID
		return err
	}); err != nil {
		t.Fatalf("second tenant: %v", err)
	}
	return tenant
}

func startAs(m *Module, tenant model.TenantID, profile, actor string) error {
	_, err := m.createRun(context.Background(), tenant, CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative, ProviderProfileRef: profile, Actor: actor, ActorKind: "user",
	})
	return err
}

// queuedOf is the run refs of tenant's starts that wait in the queue.
func queuedOf(m *Module, tenant model.TenantID) []string {
	m.rt.starts.mu.Lock()
	defer m.rt.starts.mu.Unlock()
	var refs []string
	for key, w := range m.rt.starts.byRun {
		if ref, ok := strings.CutPrefix(key, tenant.String()+"|"); ok && !w.admitted {
			refs = append(refs, ref)
		}
	}
	slices.Sort(refs)
	return refs
}

// queueAs starts a session in the background and returns once it waits in the queue, with
// its ref.
func queueAs(t *testing.T, m *Module, tenant model.TenantID, profile, actor string) string {
	t.Helper()
	before := queuedOf(m, tenant)
	go func() { _ = startAs(m, tenant, profile, actor) }()
	var ref string
	waitFor(t, "the start of "+actor+" queued", func() bool {
		for _, r := range queuedOf(m, tenant) {
			if !slices.Contains(before, r) {
				ref = r
				return true
			}
		}
		return false
	})
	return ref
}

// holdTheOnlySlot starts a session whose tool never answers, so the host's one slot stays
// taken until its settle time.
func holdTheOnlySlot(t *testing.T, m *Module, tool *homeToolRunner, tenant model.TenantID, profile, actor string) {
	t.Helper()
	tool.mu.Lock()
	tool.hangNext = 1
	tool.mu.Unlock()
	if err := startAs(m, tenant, profile, actor); err != nil {
		t.Fatalf("the start that holds the slot: %v", err)
	}
}

// B1: the queue's state tells a person only about their own starts. Tenant A's waiting starts
// are not counted in tenant B's place, nor one person's in another's of the same tenant, and
// the reason names the server, not anyone's home.
func TestTheQueueTellsAPersonOnlyOfTheirOwnStarts(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name       string
			twoTenants bool
		}{{"two tenants", true}, {"two people of one tenant", false}} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				tool := newHomeToolRunner(20 * time.Millisecond)
				m, st, tenantA, _ := newRuntimeHarness(t, WithRunner(tool), WithCredentialSource(staticCred()), WithStartsAtOnce(1))
				m.rt.starts.settle = time.Minute
				tenantB, actorB := tenantA, "user:b1"
				if tc.twoTenants {
					tenantB = secondTenant(t, st)
				}
				first, _ := profileIn(t, m, tenantA, "A holds the slot")
				holdTheOnlySlot(t, m, tool, tenantA, first, "user:a1")
				var refsA []string
				for i := range 4 {
					profile, _ := profileIn(t, m, tenantA, "A "+string(rune('1'+i)))
					refsA = append(refsA, queueAs(t, m, tenantA, profile, "user:a1"))
				}
				profileB, _ := profileIn(t, m, tenantB, "B's home")
				refB := queueAs(t, m, tenantB, profileB, actorB)

				d, err := m.getRun(context.Background(), tenantB, refB)
				if err != nil {
					t.Fatal(err)
				}
				if d.StartQueue == nil || d.StartQueue.Position != 1 || d.StartQueue.WaitingFor != "server" {
					t.Fatalf("B's only start reads %+v while A's four wait: want place 1, waiting for the server (A's starts counted in B's place)", d.StartQueue)
				}
				// A's own starts count only A's: 1 to 4 in the order they came.
				for i, ref := range refsA {
					d, err := m.getRun(context.Background(), tenantA, ref)
					if err != nil {
						t.Fatal(err)
					}
					if d.StartQueue == nil || d.StartQueue.Position != i+1 || d.StartQueue.WaitingFor != "server" {
						t.Fatalf("A's start %d reads %+v, want place %d waiting for the server", i+1, d.StartQueue, i+1)
					}
				}
			})
		}
	})
}

// N1: one person approving many starts does not make another wait behind all of them. At
// width 1, the second person's one start goes next, and the first person's own starts keep
// their order.
func TestOnePersonsManyStartsDoNotHoldAnothersBehindThemAll(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		t.Parallel()
		tool := &orderRunner{homeToolRunner: newHomeToolRunner(20 * time.Millisecond)}
		m, _, tenant, _ := newRuntimeHarness(t, WithRunner(tool), WithCredentialSource(staticCred()), WithStartsAtOnce(1))
		m.rt.starts.settle = time.Minute
		first, _ := profileIn(t, m, tenant, "u1 holds the slot")
		holdTheOnlySlot(t, m, tool.homeToolRunner, tenant, first, "user:u1")
		held := m.liveRefs(tenant)
		var homesU1 []string
		for i := range 4 {
			profile, home := profileIn(t, m, tenant, "u1 "+string(rune('1'+i)))
			homesU1 = append(homesU1, home)
			queueAs(t, m, tenant, profile, "user:u1")
		}
		profileU2, homeU2 := profileIn(t, m, tenant, "u2's home")
		queueAs(t, m, tenant, profileU2, "user:u2")
		// The slot frees: whose start goes next?
		for _, ref := range held {
			if _, err := m.stopRun(context.Background(), tenant, ref, "user:u1", "user"); err != nil {
				t.Fatal(err)
			}
		}

		waitFor(t, "every start launched", func() bool { return tool.launched() == 6 })
		order := tool.order()
		if at := slices.Index(order, homeU2); at != 1 {
			t.Fatalf("u2's one start launched as number %d of 6, want 2 (right after the start that held the slot): it waited behind all of u1's", at+1)
		}
		if gotU1 := order[2:]; !slices.Equal(gotU1, homesU1) {
			t.Fatalf("u1's own starts launched out of their order:\n got %v\nwant %v", gotU1, homesU1)
		}
	})
}

// N2: a read that launches the tool in a profile home (here the model list, whose first
// launch is Claude Code's sign-in status) never runs while a session's start initializes
// that home. It says the home is busy instead; the person whose start it is reads that a
// session is starting there (N11).
func TestAReadOfAToolHomeNeverRunsWhileAStartInitializesIt(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		t.Parallel()
		tool := newHomeToolRunner(20 * time.Millisecond)
		m, _, tenant, _ := newRuntimeHarness(t, WithRunner(tool), WithCredentialSource(staticCred()), WithStartsAtOnce(2))
		m.rt.starts.settle = time.Minute
		if m.rt.environmentRef == "" {
			m.UseExecutionEnvironmentRef(testEnvRef)
		}
		cfg, user := t.TempDir(), t.TempDir()
		profile := mustCreateProfile(t, m, tenant, CreateProfileInput{Driver: "claude", ConfigHome: cfg, UserHome: user, DisplayName: "Read home"}).Ref
		// The start's tool initializes the home and does not answer.
		holdTheOnlySlot(t, m, tool, tenant, profile, "user:u1")
		before := tool.launched()

		_, err := m.readToolModelCatalog(withHomeReader(context.Background(), tenant, "user:u1"), ProviderHomeSnapshot{
			Driver: "claude", UserHome: user, ConfigHome: cfg, AuthSource: AuthSourceAccountHome,
		})
		if n := tool.launched(); n != before {
			t.Fatalf("the model list launched the tool %d time(s) in a home a start was initializing", n-before)
		}
		if corrupted, _, perHome, _ := tool.facts(); corrupted {
			t.Fatalf("the read and the start initialized the home at once: %v", perHome)
		}
		var re *runErr
		if !errors.As(err, &re) || re.status != http.StatusServiceUnavailable || !strings.Contains(re.msg, "is starting a session in this account home") {
			t.Fatalf("the read answered %v, want 503 saying a session is starting in this account home", err)
		}
	})
}

// N3: an engine that stops gracefully while a resume waits for its turn ends that resume as
// its own stop: the run is stopped with the engine's reason (so the engine resumes it when it
// starts again, as after a crash), and the answer says resume, not create.
func TestAGracefulEngineStopEndsAWaitingResumeAsItsOwnStop(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		t.Parallel()
		tool := newHomeToolRunner(50 * time.Millisecond)
		m, _, tenant, _ := newRuntimeHarness(t, WithRunner(tool), WithCredentialSource(staticCred()), WithStartsAtOnce(1))
		m.rt.starts.settle = time.Minute
		one, _ := profileIn(t, m, tenant, "Held home")
		two, _ := profileIn(t, m, tenant, "Resumed home")
		ctx := context.Background()
		dto, err := m.createRun(ctx, tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, ProviderProfileRef: two, Actor: "user:u1", ActorKind: "user"})
		if err != nil {
			t.Fatal(err)
		}
		waitFor(t, "session id captured", func() bool {
			d, _ := m.getRun(ctx, tenant, dto.RunRef)
			return d.ClaudeSessionID != ""
		})
		if _, err := m.stopRun(ctx, tenant, dto.RunRef, "user:u1", "user"); err != nil {
			t.Fatal(err)
		}
		holdTheOnlySlot(t, m, tool, tenant, one, "user:u1")
		queued := make(chan error, 1)
		go func() {
			_, err := m.resumeRun(ctx, tenant, dto.RunRef, "user:u1", "user", "")
			queued <- err
		}()
		waitFor(t, "the resume queued", func() bool { return m.rt.starts.position(liveKey(tenant, dto.RunRef)) != nil })

		stopCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		_ = m.Stop(stopCtx)
		select {
		case err = <-queued:
		case <-time.After(15 * time.Second):
			t.Fatal("the engine stopped and the waiting resume still waits")
		}
		if err == nil || strings.Contains(err.Error(), "create") || !strings.Contains(err.Error(), "resume") {
			t.Fatalf("the waiting resume answered %v, want words for a resume the server's stop ended", err)
		}
		d, err := m.getRun(ctx, tenant, dto.RunRef)
		if err != nil {
			t.Fatal(err)
		}
		if d.State != stateStopped || d.Reason != engineStoppedReason {
			t.Fatalf("the run is %s (%q), want stopped with the engine's own reason, so it is resumed after the restart", d.State, d.Reason)
		}
	})
}

// N4: a start that waited longer than its lease's life runs with the lease the queue renewed
// meanwhile: its first renewal failing once (a busy store) does not stop it.
func TestAStartThatWaitedPastItsLeaseSurvivesOneFailedRenewal(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		t.Parallel()
		tool := newHomeToolRunner(20 * time.Millisecond)
		m, _, tenant, clk := newRuntimeHarness(t, WithRunner(tool), WithCredentialSource(staticCred()), WithStartsAtOnce(1),
			WithRuntimeCredentialHeartbeatInterval(time.Second))
		m.rt.starts.settle = time.Minute
		one, _ := profileIn(t, m, tenant, "Held home")
		two, _ := profileIn(t, m, tenant, "Waiting home")
		ctx := context.Background()
		holdTheOnlySlot(t, m, tool, tenant, one, "user:u1")
		held := m.liveRefs(tenant)
		started := make(chan runDTO, 1)
		go func() {
			dto, err := m.createRun(ctx, tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, ProviderProfileRef: two, Actor: "user:u1", ActorKind: "user"})
			if err == nil {
				started <- dto
			}
			close(started)
		}()
		waitFor(t, "the start queued", func() bool { return len(queuedOf(m, tenant)) == 1 })
		// The wait outlives the lease taken before it (5 minutes); the queue renews it meanwhile.
		for range 2 {
			clk.advance(4 * time.Minute)
			time.Sleep(2500 * time.Millisecond)
		}
		for _, ref := range held {
			if _, err := m.stopRun(ctx, tenant, ref, "user:u1", "user"); err != nil {
				t.Fatal(err)
			}
		}
		dto, ok := <-started
		if !ok {
			t.Fatal("the start that waited was refused")
		}
		lr, live := m.rt.getLive(tenant, dto.RunRef)
		if !live {
			t.Fatal("the start that waited is not running")
		}
		// The run knows its lease as the queue renewed it, not as it was before the wait (its own
		// heartbeat may have renewed it since; what it was built with is what a first failed
		// renewal is judged by).
		if now := clk.get(); !lr.claim.ExpiresAt.After(now) {
			t.Fatalf("the running session was built with a lease that lapsed at %s, before now %s: the queue's renewals were lost", lr.claim.ExpiresAt, now)
		}
		if !m.renewalFailed(lr, "the runtime claim renewal failed", errors.New("database is locked")) {
			t.Fatal("one failed renewal stopped a session whose lease the queue had renewed while it waited")
		}
		lr.mu.Lock()
		stopped := lr.stopRequested
		lr.mu.Unlock()
		if stopped {
			t.Fatal("the session was stopped by its first failed renewal")
		}
	})
}

// liveRefs is the refs of tenant's running sessions.
func (m *Module) liveRefs(tenant model.TenantID) []string {
	m.rt.mu.Lock()
	defer m.rt.mu.Unlock()
	var refs []string
	for _, lr := range m.rt.live {
		if lr.tenant == tenant {
			refs = append(refs, lr.runRef)
		}
	}
	return refs
}

// B2: a tool refuses session/new, session/resume and thread/start with a JSON-RPC error, which
// the connection returns as *rpcError. The refused start's log line carries its code and its
// own message, masked of the launch's secrets, on one line, and a long refusal sentence does
// not push it out.
func TestARefusedStartLogsTheToolsJSONRPCError(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		t.Parallel()
		m, _, _, _ := newRuntimeHarness(t)
		const secret = "sk-live-0123456789abcdef"
		redact := newSecretRedactor([]SecretEnvRef{{Env: "PROVIDER_KEY", Secret: "provider-key"}}, []EnvVar{{Name: "PROVIDER_KEY", Value: secret}})
		tool := &rpcError{Code: -32603, Message: "database migration failed: duplicate column name\nat migrate (key " + secret + ")"}
		resumeRefusal := &runErr{http.StatusConflict, "the provider could not resume the stored conversation for this session; refusing to start a different one"}
		long := &runErr{http.StatusConflict, strings.Repeat("a refusal sentence long enough to fill the line by itself ", 6)}
		for name, herr := range map[string]error{
			"ACP and Grok resume":      refusalWithCause(resumeRefusal, tool),
			"ACP session/new":          acpHandshakeErr("session/new", tool),
			"Codex thread/start":       codexHandshakeErr("thread/start", tool),
			"a long refusal":           refusalWithCause(long, tool),
			"the tool's error, alone":  tool,
			"the tool's error wrapped": errors.Join(errors.New("acp: session/new"), tool),
		} {
			var buf lockedBuffer
			m.log = slog.New(slog.NewTextHandler(&buf, nil))
			lr := &liveRun{runRef: "r-rpc", finalizedCh: make(chan struct{}), redact: redact}
			_ = m.endHandshake(lr, herr, "driver_resume_refused")
			line := buf.String()
			if !strings.Contains(line, "duplicate column name") || !strings.Contains(line, "-32603") {
				t.Errorf("%s: the log line lacks the tool's own error: %s", name, line)
			}
			if strings.Contains(line, secret) {
				t.Errorf("%s: the log line carries the launch's secret: %s", name, line)
			}
			if n := bytes.Count([]byte(strings.TrimSuffix(line, "\n")), []byte("\n")); n != 0 {
				t.Errorf("%s: the refusal took %d lines: %s", name, n+1, line)
			}
		}
	})
}

// readAs reads the model list of the Claude Code home (user, cfg) as actor of tenant, and
// returns the answer and how writeRunErr answers it.
func readAs(m *Module, tenant model.TenantID, actor, user, cfg string) (*httptest.ResponseRecorder, error) {
	_, err := m.readToolModelCatalog(withHomeReader(context.Background(), tenant, actor), ProviderHomeSnapshot{
		Driver: "claude", UserHome: user, ConfigHome: cfg, AuthSource: AuthSourceAccountHome,
	})
	rec := httptest.NewRecorder()
	if err != nil {
		writeRunErr(rec, httptest.NewRequest(http.MethodGet, "/", nil), err)
	}
	return rec, err
}

// sharedHomeHeldBy makes one Claude Code account home and has person's start hold it (its
// tool initializes and does not answer); it returns the home's folders.
func sharedHomeHeldBy(t *testing.T, m *Module, tool *homeToolRunner, tenant model.TenantID, person string) (user, cfg string) {
	t.Helper()
	if m.rt.environmentRef == "" {
		m.UseExecutionEnvironmentRef(testEnvRef)
	}
	cfg, user = t.TempDir(), t.TempDir()
	profile := mustCreateProfile(t, m, tenant, CreateProfileInput{Driver: "claude", ConfigHome: cfg, UserHome: user, DisplayName: "Shared home"}).Ref
	holdTheOnlySlot(t, m, tool, tenant, profile, person)
	return user, cfg
}

// N10: a read refused because a start keeps its tool home busy has already waited; its 503
// says when to try again: Retry-After 10, the wait it made.
func TestAReadRefusedForABusyHomeSaysWhenToRetry(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		t.Parallel()
		tool := newHomeToolRunner(20 * time.Millisecond)
		m, _, tenant, _ := newRuntimeHarness(t, WithRunner(tool), WithCredentialSource(staticCred()), WithStartsAtOnce(2))
		m.rt.starts.settle = time.Minute
		m.rt.starts.readWait = 300 * time.Millisecond
		user, cfg := sharedHomeHeldBy(t, m, tool, tenant, "user:u1")
		rec, err := readAs(m, tenant, "user:u1", user, cfg)
		if !errors.Is(err, errToolHomeBusy) {
			t.Fatalf("the read answered %v, want the busy home's refusal", err)
		}
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "10" {
			t.Fatalf("the busy home's refusal is %d with Retry-After %q, want 503 with Retry-After 10", rec.Code, rec.Header().Get("Retry-After"))
		}
	})
}

// N11: two people's sessions share one account home. While the first person's start holds it,
// only that person reads that a session is starting in this account home; the second person
// reads that the server is busy, with the same status, header and code, so nothing in the
// answer tells them of another person's start.
func TestABusyHomeNamesAStartOnlyToThePersonItIsFor(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		t.Parallel()
		tool := newHomeToolRunner(20 * time.Millisecond)
		m, _, tenant, _ := newRuntimeHarness(t, WithRunner(tool), WithCredentialSource(staticCred()), WithStartsAtOnce(2))
		m.rt.starts.settle = time.Minute
		m.rt.starts.readWait = 300 * time.Millisecond
		user, cfg := sharedHomeHeldBy(t, m, tool, tenant, "user:u1")

		own, ownErr := readAs(m, tenant, "user:u1", user, cfg)
		other, otherErr := readAs(m, tenant, "user:u2", user, cfg)
		if !errors.Is(ownErr, errToolHomeBusy) || !errors.Is(otherErr, errToolHomeBusy) {
			t.Fatalf("the reads answered %v and %v, want the busy home's refusal for both", ownErr, otherErr)
		}
		if !strings.Contains(own.Body.String(), "Claude Code is starting a session in this account home") {
			t.Fatalf("the person whose start holds the home reads %s, want that a session is starting in this account home", own.Body)
		}
		if strings.Contains(other.Body.String(), "starting a session") || strings.Contains(other.Body.String(), "Claude Code") ||
			!strings.Contains(other.Body.String(), "the server is busy starting sessions; try again in a moment") {
			t.Fatalf("another person reads %s: it names the other person's start, not the busy server", other.Body)
		}
		var ownBody, otherBody struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal(own.Body.Bytes(), &ownBody); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(other.Body.Bytes(), &otherBody); err != nil {
			t.Fatal(err)
		}
		if own.Code != other.Code || own.Header().Get("Retry-After") != other.Header().Get("Retry-After") || ownBody.Error.Code != otherBody.Error.Code {
			t.Fatalf("the two answers differ beyond their sentence: %d %q %q and %d %q %q", own.Code, own.Header().Get("Retry-After"), ownBody.Error.Code,
				other.Code, other.Header().Get("Retry-After"), otherBody.Error.Code)
		}
	})
}

// N12: a fast-mode start of Claude Code reads the model list first. With no list cached and
// the account home held by another start for 15 seconds, longer than any read waits (10
// seconds), the start waits its turn and starts when the hold ends: it is never refused
// because the server is busy.
func TestAFastModeStartWithAColdCatalogWaitsForABusyHomeAndStarts(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		fr := &fakeRunner{initSID: "fast-busy"}
		catalog := &catalogToolPeer{t: t, signed: true, claudeModels: []map[string]any{{"value": "default", "supportsFastMode": true}}}
		m := New(WithSessionWorkspaceRoot(t.TempDir()), confinedAsBoot(t), WithRunner(launchSpeedRunner{fakeRunner: fr, catalog: catalog}), WithCredentialSource(staticCred()))
		h := newHarness(t, m)
		admin := h.adminLogin()
		tenant := h.createOrg(admin, "fast-busy")
		m.UseExecutionEnvironmentRef(testEnvRef)
		cfg, user := t.TempDir(), t.TempDir()
		prof := mustCreateProfile(t, m, tenant, CreateProfileInput{Driver: "claude", ConfigHome: cfg, UserHome: user, AuthSource: AuthSourceAccountHome})

		// Another person's start holds the account home for 15 seconds.
		const held = 15 * time.Second
		key := startGateKey(providerDriverClaude, LaunchSpec{Env: toSessionEnv(cliruntime.HomeEnv(providerDriverClaude, user, cfg))})
		hold, err := m.rt.starts.waitAs(context.Background(), "", queuePersonOf(tenant, "user:someone-else"), key, 0, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		heldAt := time.Now()
		time.AfterFunc(held, hold.release)

		r := h.doJSON("POST", "/v1/m/sessions/runs", admin, map[string]any{"provider_profile_ref": prof.Ref, "fast_mode": true}, tenantHdr(tenant))
		waited := time.Since(heldAt)
		if r.code != http.StatusCreated || r.body["fast_mode"] != true {
			t.Fatalf("the fast-mode start answered %d %s after %s, want 201: a start is never refused because its home is busy", r.code, r.raw, waited.Round(time.Millisecond))
		}
		if waited < held {
			t.Fatalf("the start answered after %s, before the hold of %s ended: its model list ran in a held home", waited.Round(time.Millisecond), held)
		}
		if launchCount(fr) != 1 {
			t.Fatalf("the session's tool launched %d times, want once", launchCount(fr))
		}
	})
}

// N12, the start's own read ends as its start would: a stop of the run whose resume reserved
// its start ends the read as that stop (errStartCanceled), and so does the engine's stop
// (errEngineStopping); neither is a busy home's refusal, and neither ends at a read's wait.
func TestAStartsOwnReadEndsAsItsStartWould(t *testing.T) {
	t.Parallel()
	a := newStartAdmission(1)
	const key = "claude\x00/home/shared"
	held, err := a.holdHome(context.Background(), key, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer held.release()
	readFor := func(ctx context.Context, run string) <-chan error {
		ended := make(chan error, 1)
		ctx = context.WithValue(ctx, startReadKey{}, startRead{person: "t\x00u1", run: run, resuming: run != ""})
		go func() {
			_, err := a.holdHome(ctx, key, 50*time.Millisecond)
			ended <- err
		}()
		return ended
	}

	const run = "t|r1"
	defer a.reserve(run)()
	resumeRead := readFor(context.Background(), run)
	select {
	case err := <-resumeRead:
		t.Fatalf("the start's own read ended with %v at a read's wait; it waits as its start may", err)
	case <-time.After(500 * time.Millisecond):
	}
	if _, waiting := a.cancel(run); !waiting {
		t.Fatal("the stop found no reserved start to cancel")
	}
	if err := <-resumeRead; !errors.Is(err, errStartCanceled) {
		t.Fatalf("the stopped resume's own read ended with %v, want errStartCanceled", err)
	}

	createRead := readFor(context.Background(), "")
	waitFor(t, "the create's own read waits", func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return slices.ContainsFunc(a.queue, func(w *startWaiter) bool { return w.startRead && !w.admitted })
	})
	a.shutdown()
	if err := <-createRead; !errors.Is(err, errEngineStopping) {
		t.Fatalf("the create's own read ended with %v when the engine stopped, want errEngineStopping", err)
	}
}

// N13: the refused start's line holds no credential, whoever wrote it, and none of what the
// person wrote. A bearer token and a vendor key the launch never handed the tool, and a
// sentence of the message the launch sent, are absent from the line on all three wrappers;
// the tool's own words around them stay, and a short common word of the message is not
// masked.
func TestARefusedStartsLineHoldsNoCredentialAndNoneOfThePersonsWords(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		t.Parallel()
		m, _, _, _ := newRuntimeHarness(t)
		const (
			bearer   = "abcdefghijklmnop0123456789"
			vendor   = "ghp_0123456789abcdefghijklmnopqrstuvwxyzAB"
			sentence = "rename the billing module to invoices and update every import"
			sent     = "Please " + sentence + ", then run the tests."
		)
		tool := &rpcError{Code: -32603, Message: "database migration failed: request with Authorization: Bearer " + bearer +
			" was rejected; token " + vendor + " is not valid for the prompt '" + sentence + "' from the session"}
		resumeRefusal := &runErr{http.StatusConflict, "the provider could not resume the stored conversation for this session; refusing to start a different one"}
		for name, herr := range map[string]error{
			"ACP and Grok resume": refusalWithCause(resumeRefusal, tool),
			"ACP session/new":     acpHandshakeErr("session/new", tool),
			"Codex thread/start":  codexHandshakeErr("thread/start", tool),
		} {
			var buf lockedBuffer
			m.log = slog.New(slog.NewTextHandler(&buf, nil))
			lr := &liveRun{runRef: "r-n13", finalizedCh: make(chan struct{}), sentMessage: sent}
			_ = m.endHandshake(lr, herr, "driver_handshake_failed")
			line := buf.String()
			for what, absent := range map[string]string{"the bearer token": bearer, "the vendor key": vendor, "the person's sentence": "billing module to invoices"} {
				if strings.Contains(line, absent) {
					t.Errorf("%s: the line carries %s: %s", name, what, line)
				}
			}
			for _, kept := range []string{"database migration failed", "was rejected", "is not valid for", "from the session", "-32603", sentMessageMark} {
				if !strings.Contains(line, kept) {
					t.Errorf("%s: the line lost the tool's own words %q: %s", name, kept, line)
				}
			}
		}
		// A run of the tool's words shorter than sentMessageRun that the message also holds stays.
		if got := maskPersonsWords("the tests failed to start", sent); got != "the tests failed to start" {
			t.Fatalf("a short common phrase of the message was masked: %q", got)
		}
	})
}

// R1 (round 4): the Codex sandbox check waits its start's turn. Two other people's starts
// hold the Codex home one after the other, longer together than an admission may hold a
// home; the third start's check (a stand-in probe behind the one wait, waitHomeAsItsStart)
// is not refused for a busy home: it runs once the home is free, and the third start is then
// admitted. Before, the check waited as a read (an admission's hold ceiling) and answered 503.
func TestACodexSandboxCheckWaitsItsStartsTurnAndTheStartStarts(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		t.Parallel()
		m, _, tenant, _ := newRuntimeHarness(t)
		m.rt.starts.holdCeiling = 300 * time.Millisecond // each admission below holds the home this long
		home := t.TempDir()
		spec := LaunchSpec{Env: []EnvVar{{Name: envUserHome, Value: home}, {Name: envCodexHome, Value: filepath.Join(home, ".codex")}}}
		key := startGateKey(providerDriverCodex, spec)
		ctx := context.Background()
		first, err := m.rt.starts.waitAs(ctx, "other|1", queuePersonOf(tenant, "user:u1"), key, 0, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer first.release()
		second := make(chan *startTicket, 1)
		go func() {
			tk, _ := m.rt.starts.waitAs(ctx, "other|2", queuePersonOf(tenant, "user:u2"), key, 0, nil, nil)
			second <- tk
		}()
		waitFor(t, "the second start waits", func() bool { return m.rt.starts.peekBusy(key) && m.rt.starts.position("other|2") != nil })

		const runRef = "r-codex-3"
		p := &CreateRunParams{Actor: "user:u3", ActorKind: "user"}
		began := time.Now()
		ran := false
		err = m.waitHomeAsItsStart(m.startsOwnCheck(ctx, tenant, runRef, p), providerDriverCodex, spec, func() error {
			ran = true
			return nil
		})
		if err != nil {
			t.Fatalf("the third start's Codex sandbox check answered %v after %s; a start is never refused because its home is busy", err, time.Since(began).Round(time.Millisecond))
		}
		if !ran {
			t.Fatal("the check's probe did not run")
		}
		if tk := <-second; tk != nil {
			tk.release()
		}
		third, err := m.rt.starts.waitAs(ctx, liveKey(tenant, runRef), startPerson(tenant, *p), key, 0, nil, nil)
		if err != nil {
			t.Fatalf("the third start, its check done, was not admitted: %v", err)
		}
		third.release()
	})
}

// R1: the check ends as its start would. While it waits it stands for its start: the run
// shows its place, a stop of the run cancels it (409, the run ends stopped), the engine's
// stop ends it as that stop (503, resumed after the restart), and a launch whose claim is
// gone ends it as a lost claim. It never ends at a read's wait.
func TestACodexSandboxCheckEndsAsItsStartWould(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		t.Parallel()
		m, _, tenant, _ := newRuntimeHarness(t, WithRuntimeCredentialHeartbeatInterval(50*time.Millisecond))
		m.rt.starts.readWait = 50 * time.Millisecond
		home := t.TempDir()
		spec := LaunchSpec{Env: []EnvVar{{Name: envUserHome, Value: home}, {Name: envCodexHome, Value: filepath.Join(home, ".codex")}}}
		key := startGateKey(providerDriverCodex, spec)
		held, err := m.rt.starts.holdHome(context.Background(), key, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer held.release()
		check := func(runRef string, p *CreateRunParams) <-chan error {
			ended := make(chan error, 1)
			go func() {
				ended <- m.waitHomeAsItsStart(m.startsOwnCheck(context.Background(), tenant, runRef, p), providerDriverCodex, spec, func() error {
					return errors.New("the probe ran while the home was held")
				})
			}()
			return ended
		}

		stopped := check("r-stop", &CreateRunParams{Actor: "user:u1", ActorKind: "user"})
		waitFor(t, "the check shows its start's place", func() bool { return m.rt.starts.position(liveKey(tenant, "r-stop")) != nil })
		select {
		case err := <-stopped:
			t.Fatalf("the check ended with %v at a read's wait; it waits as its start may", err)
		case <-time.After(300 * time.Millisecond):
		}
		done, waiting := m.rt.starts.cancel(liveKey(tenant, "r-stop"))
		if !waiting {
			t.Fatal("a stop of the run found no waiting start to cancel")
		}
		err = <-stopped
		var canceled *startCanceledErr
		var refused *runErr
		if !errors.As(err, &canceled) || !errors.As(err, &refused) || refused.status != http.StatusConflict {
			t.Fatalf("the stopped start's check ended with %v, want the stopped start's 409", err)
		}
		m.rt.starts.ended(liveKey(tenant, "r-stop"))
		<-done

		lost := check("r-lost", &CreateRunParams{Actor: "user:u2", ActorKind: "user", launchLease: Lease{SID: "no-such-claim", Holder: "h", Fence: 1}})
		err = <-lost
		if !errors.As(err, &refused) || refused.status != http.StatusConflict || !strings.Contains(refused.msg, "lost its claim") {
			t.Fatalf("a check whose claim is gone ended with %v, want the start's lost claim (409)", err)
		}

		engine := check("r-engine", &CreateRunParams{Actor: "user:u3", ActorKind: "user"})
		waitFor(t, "the check waits", func() bool { return m.rt.starts.position(liveKey(tenant, "r-engine")) != nil })
		m.rt.starts.shutdown()
		var stopping *engineStopErr
		if err := <-engine; !errors.As(err, &stopping) {
			t.Fatalf("the check ended with %v when the engine stopped, want the engine's stop", err)
		}
	})
}

// The refusals of the wall between people's homes are not the busy refusal: none of them is
// waited out or retried, and none is answered with Retry-After or the busy answer's 503.
func TestTheWallsRefusalsAreNotTheBusyRefusal(t *testing.T) {
	t.Parallel()
	o := &homeOverlap{field: "HOME", home: "/srv/h", clause: "holds the homes of other people"}
	for name, refusal := range map[string]error{
		"a grant above a root":               errGrantAboveRoots([]grantAboveRoot{{grant: "/srv", root: "/srv/accounts"}}),
		"more of the homes folder than one":  errPersonsGrant("/srv/accounts/.persons", homeEntryDepth),
		"a late-named homes directory":       errPersonsRootNamedLate("/srv/named", 1),
		"a root this host cannot cover":      errUncoverableRoot("/srv/named", "mount refused"),
		"every root uncovered (strict)":      errUncoveredPersons([]uncoveredRoot{{root: "/srv/named", cause: "mount refused"}}),
		"a profile's home over people's":     errHomeOverPeoplesHomes(o),
		"a stored home over people's":        errStoredHomeOverPeoplesHomes(o),
		"a folder over people's homes":       errFolderUseOverPeoplesHomes("/srv/eng", peopleTouch{clause: "holds people's homes", home: true}),
		"a tool child the wall cannot cover": ErrToolChildNotWalled,
	} {
		if IsToolHomeBusy(refusal) {
			t.Errorf("%s: %v passes as the busy refusal", name, refusal)
		}
		if _, busy := RetryAfter(refusal); busy {
			t.Errorf("%s: %v is given a Retry-After", name, refusal)
		}
		if _, busy := RetryAfter(startQueueRefusal(providerDriverOpenCode, false, refusal)); busy {
			t.Errorf("%s, as a start's queue answers it: given a Retry-After", name)
		}
		rec := httptest.NewRecorder()
		writeRunErr(rec, httptest.NewRequest(http.MethodPost, "/runs", nil), refusal)
		if got := rec.Header().Get("Retry-After"); got != "" || rec.Code == http.StatusServiceUnavailable {
			t.Errorf("%s: answered %d with Retry-After %q, want the wall's own status and no Retry-After", name, rec.Code, got)
		}
	}
}
