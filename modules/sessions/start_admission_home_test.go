// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

// EIGHT APPROVALS AT ONCE IN ONE TOOL HOME ALL START.
//
// After an update every stopped session asks to resume and one click approves them all. The
// tool's stand-in here behaves as OpenCode 2.5.1 measured on a two-processor server: slow to
// initialize, and a second process initializing in the same home at the same time corrupts it
// (two migrations of one database), so every process on that home fails. Before the start
// gate the eight starts spawned together and all failed; with it they initialize one after
// the other and all run. The test uses nothing but the engine's create path.
//
// The stand-in is a tool with a handshake (standInDriver), as every tool that keeps a database
// in its home is. Claude Code has none, writes nothing until its first message and guards its
// own files: its starts are in start_admission_together_test.go.

const (
	standInDriverKey = "homestandin"
	standInHomeEnv   = "HOMESTANDIN_HOME"
)

// standInDriver is the driver of the stand-in tool: its handshake is answered by the tool's
// first output, and refused when the tool writes an error or exits before it.
type standInDriver struct{}

func (standInDriver) Key() string                      { return standInDriverKey }
func (standInDriver) ConfigHomeEnv() string            { return standInHomeEnv }
func (standInDriver) DefaultProgram() string           { return "homestandin" }
func (standInDriver) LaunchArgs(DriverLaunch) []string { return nil }

func (standInDriver) OpenSession(cfg DriverSessionConfig) DriverSession {
	s := &standInSession{fakeTurnSession: newFakeTurnSession(), first: make(chan OutputFrame, 1), closed: make(chan struct{})}
	if cfg.ResumeConversationID != "" {
		s.conversation, s.resumed = cfg.ResumeConversationID, true
	}
	return s
}

type standInSession struct {
	*fakeTurnSession
	resumed   bool
	first     chan OutputFrame
	closed    chan struct{}
	closeOnce sync.Once
}

func (s *standInSession) Deliver(frame OutputFrame) {
	select {
	case s.first <- frame:
	default:
	}
}

func (s *standInSession) Handshake(ctx context.Context) (DriverHandshake, error) {
	select {
	case frame := <-s.first:
		if string(frame.Data) == standInRefusal {
			return DriverHandshake{}, errors.New("the stand-in could not initialize its home")
		}
		var init struct {
			ID string `json:"session_id"`
		}
		if json.Unmarshal(frame.Data, &init) == nil && init.ID != "" && !s.resumed {
			s.conversation = init.ID // each new process opens a conversation of its own
		}
		return DriverHandshake{ConversationID: s.conversation, AuthState: AuthStateReady}, nil
	case <-s.closed:
		return DriverHandshake{}, errors.New("the stand-in exited before it initialized its home")
	case <-ctx.Done():
		return DriverHandshake{}, ctx.Err()
	}
}

func (s *standInSession) Close(error) { s.closeOnce.Do(func() { close(s.closed) }) }

// standInRefusal is what the stand-in writes when it refuses the handshake.
const standInRefusal = `{"error":"migration failed"}`

// standInProfile makes a profile of the stand-in tool with a home of its own and returns its
// ref and that home (the folder the tool initializes).
func standInProfile(t *testing.T, m *Module, tenant model.TenantID, name string) (ref, home string) {
	t.Helper()
	if m.rt.environmentRef == "" {
		m.UseExecutionEnvironmentRef(testEnvRef)
	}
	cfg := t.TempDir()
	return mustCreateProfile(t, m, tenant, CreateProfileInput{
		Driver: standInDriverKey, ConfigHome: cfg, UserHome: t.TempDir(), DisplayName: name, AuthSource: AuthSourceAccountHome,
	}).Ref, canonicalPath(cfg)
}

// homeToolRunner launches a stand-in tool that initializes its home (the launch's
// HOMESTANDIN_HOME or CLAUDE_CONFIG_DIR, else its HOME) for initDelay before its first output.
// Two initializations of one home that overlap corrupt it: the tool then exits 1.
type homeToolRunner struct {
	initDelay time.Duration
	// hang names homes whose tool never answers: no output, no exit until stopped;
	// hangNext makes that many next launches hang wherever they are.
	hang     map[string]bool
	hangNext int
	// refuseNext makes that many next launches refuse their handshake and go on writing in
	// their home until they are stopped, which takes them refuseLinger.
	refuseNext   int
	refuseLinger time.Duration

	mu           sync.Mutex
	initializing map[string]int
	corrupted    map[string]bool
	now, most    int            // initializations in flight on the host, and the most seen
	mostPerHome  map[string]int // the most seen per home
	homesAtOnce  int            // the most distinct homes initializing at the same time
	procs        []*fakeProc
}

// standInInitDelay is how long the stand-in takes to initialize in the tests that count
// overlaps: long enough that starts without the gate overlap even while one SQLite
// connection orders their writes on a busy two-processor host (150 ms did not, for resumes).
const standInInitDelay = 600 * time.Millisecond

func newHomeToolRunner(delay time.Duration) *homeToolRunner {
	return &homeToolRunner{
		initDelay: delay, hang: map[string]bool{},
		initializing: map[string]int{}, corrupted: map[string]bool{}, mostPerHome: map[string]int{},
	}
}

func standInHome(spec LaunchSpec) string {
	home := ""
	for _, e := range spec.Env {
		switch e.Name {
		case "CLAUDE_CONFIG_DIR", standInHomeEnv:
			return e.Value
		case envUserHome:
			home = e.Value
		}
	}
	return home
}

func (r *homeToolRunner) Launch(_ context.Context, spec LaunchSpec) (Process, error) {
	home := standInHome(spec)
	p := &fakeProc{out: make(chan OutputFrame, 16), stopped: make(chan struct{})}
	r.mu.Lock()
	r.procs = append(r.procs, p)
	sid := "standin-" + strconv.Itoa(len(r.procs))
	hang := r.hang[home] || r.hangNext > 0
	if r.hangNext > 0 {
		r.hangNext--
	}
	refuse := !hang && r.refuseNext > 0
	if refuse {
		r.refuseNext--
	}
	if hang || refuse {
		// It writes in its home until it is stopped, and for linger more while it stops.
		linger := time.Duration(0)
		if refuse {
			linger = r.refuseLinger
		}
		p.onStop = sync.OnceFunc(func() {
			time.Sleep(linger)
			r.mu.Lock()
			r.initializing[home]--
			r.now--
			r.mu.Unlock()
		})
	}
	r.initializing[home]++
	if r.initializing[home] > 1 {
		r.corrupted[home] = true
	}
	r.mostPerHome[home] = max(r.mostPerHome[home], r.initializing[home])
	r.now++
	r.most = max(r.most, r.now)
	homes := 0
	for _, n := range r.initializing {
		if n > 0 {
			homes++
		}
	}
	r.homesAtOnce = max(r.homesAtOnce, homes)
	r.mu.Unlock()
	if refuse {
		p.out <- OutputFrame{Stream: streamStdout, Data: []byte(standInRefusal)}
	}
	if hang || refuse {
		return p, nil
	}
	go func() {
		time.Sleep(r.initDelay)
		r.mu.Lock()
		r.initializing[home]--
		r.now--
		corrupt := r.corrupted[home]
		r.mu.Unlock()
		if corrupt {
			p.finish(1) // its home is broken: the tool cannot start
			return
		}
		// A tool stopped while it initialized (the test ending, a stop) writes nothing.
		p.mu.Lock()
		if !p.done {
			p.out <- OutputFrame{Stream: streamStdout, Data: []byte(`{"type":"system","subtype":"init","session_id":"` + sid + `"}`)}
		}
		p.mu.Unlock()
	}()
	return p, nil
}

func (r *homeToolRunner) facts() (corrupted bool, most int, perHome map[string]int, homesAtOnce int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range r.corrupted {
		corrupted = corrupted || c
	}
	perHome = map[string]int{}
	for k, v := range r.mostPerHome {
		perHome[k] = v
	}
	return corrupted, r.most, perHome, r.homesAtOnce
}

// startMany starts n sessions on profile at the same instant and returns their refs.
func startMany(t *testing.T, m *Module, tenant model.TenantID, profile string, n int) []string {
	t.Helper()
	ctx := context.Background()
	refs := make([]string, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	gate := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-gate
			dto, err := m.createRun(ctx, tenant, CreateRunParams{
				Transport: TransportStreamJSON, Isolation: IsolationNative, ProviderProfileRef: profile,
				Actor: "user:u1", ActorKind: "user",
			})
			refs[i], errs[i] = dto.RunRef, err
		}()
	}
	close(gate)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("start %d of %d was refused: %v", i+1, n, err)
		}
	}
	return refs
}

func TestEightStartsAtOnceInOneToolHomeAllStart(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		t.Parallel()
		tool := newHomeToolRunner(standInInitDelay)
		m, _, tenant, _ := newRuntimeHarness(t, WithRunner(tool), WithCredentialSource(staticCred()), WithProviderDriver(standInDriver{}))
		profile, _ := standInProfile(t, m, tenant, "One home")

		refs := startMany(t, m, tenant, profile, 8)

		ctx := context.Background()
		for _, ref := range refs {
			if ref == "" {
				continue
			}
			waitFor(t, "every session settled", func() bool {
				d, _ := m.getRun(ctx, tenant, ref)
				return d.State == stateFailed || d.ClaudeSessionID != ""
			})
			if d, _ := m.getRun(ctx, tenant, ref); d.State != stateRunning && d.State != stateIdle {
				t.Errorf("session %s is %s (%s), want running", ref, d.State, d.Reason)
			}
		}
		if corrupted, _, perHome, _ := tool.facts(); corrupted {
			t.Fatalf("two processes of the tool initialized in one home at once (most per home %v): the home was corrupted", perHome)
		}
	})
}

func (r *homeToolRunner) launched() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.procs)
}

// The same after an update: eight stopped sessions of one home, their resumes approved at once.
func TestEightResumesAtOnceInOneToolHomeAllStart(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		t.Parallel()
		tool := newHomeToolRunner(standInInitDelay)
		m, _, tenant, _ := newRuntimeHarness(t, WithRunner(tool), WithCredentialSource(staticCred()), WithProviderDriver(standInDriver{}))
		profile, _ := standInProfile(t, m, tenant, "One home")
		ctx := context.Background()

		var refs []string
		for range 8 {
			dto, err := m.createRun(ctx, tenant, CreateRunParams{
				Transport: TransportStreamJSON, Isolation: IsolationNative, ProviderProfileRef: profile,
				Actor: "user:u1", ActorKind: "user",
			})
			if err != nil {
				t.Fatalf("create: %v", err)
			}
			waitFor(t, "session id captured", func() bool {
				d, _ := m.getRun(ctx, tenant, dto.RunRef)
				return d.ClaudeSessionID != ""
			})
			if _, err := m.stopRun(ctx, tenant, dto.RunRef, "user:u1", "user"); err != nil {
				t.Fatalf("stop: %v", err)
			}
			refs = append(refs, dto.RunRef)
		}
		tool.mu.Lock()
		clear(tool.corrupted)
		tool.mu.Unlock()

		errs := make([]error, len(refs))
		var wg sync.WaitGroup
		gate := make(chan struct{})
		for i, ref := range refs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-gate
				_, errs[i] = m.resumeRun(ctx, tenant, ref, "user:u1", "user", "")
			}()
		}
		close(gate)
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Errorf("resume %d of 8 was refused: %v", i+1, err)
			}
		}
		for _, ref := range refs {
			waitFor(t, "every resume settled", func() bool {
				d, _ := m.getRun(ctx, tenant, ref)
				return d.State != statePending
			})
			time.Sleep(2 * tool.initDelay)
			if d, _ := m.getRun(ctx, tenant, ref); d.State != stateRunning && d.State != stateIdle {
				t.Errorf("resumed session %s is %s (%s), want running", ref, d.State, d.Reason)
			}
		}
		if corrupted, _, perHome, _ := tool.facts(); corrupted {
			t.Fatalf("two resumed processes initialized in one home at once (most per home %v)", perHome)
		}
	})
}
