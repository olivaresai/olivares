// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// turns is one server's election, whose outcome the test decides. It tells its watchers as the
// PostgreSQL elector does (store.LeadershipWatcher).
type turns struct {
	mu       sync.Mutex
	leads    bool
	epoch    uint64
	watchers []*func(store.Leadership)
}

var _ store.LeadershipWatcher = (*turns)(nil)

func (e *turns) Active() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.leads
}

func (e *turns) Epoch() uint64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.epoch
}

func (e *turns) IsLeader() bool                        { return e.Active() }
func (e *turns) Run(context.Context) error             { return nil }
func (e *turns) Resign(context.Context) error          { return nil }
func (e *turns) OnPromote(func(context.Context) error) {}

func (e *turns) WatchLeadership(fn func(store.Leadership)) (stop func()) {
	mine := &fn
	e.mu.Lock()
	defer e.mu.Unlock()
	e.watchers = append(e.watchers, mine)
	return func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.watchers = slices.DeleteFunc(slices.Clone(e.watchers), func(w *func(store.Leadership)) bool { return w == mine })
	}
}

// lead makes this server lead in epoch, which only grows from one leader of the cluster to the next.
func (e *turns) lead(epoch uint64) {
	e.mu.Lock()
	e.epoch = epoch
	e.mu.Unlock()
	e.tell(store.LeadershipHere)
}

func (e *turns) tell(now store.Leadership) {
	e.mu.Lock()
	e.leads = now == store.LeadershipHere
	watchers := slices.Clone(e.watchers)
	e.mu.Unlock()
	for _, fn := range watchers {
		(*fn)(now)
	}
}

// pairedRunner gives each fake process a real one that lives and ends with it, so that another
// server can tell whether a session's process is gone, as it does of a tool's.
type pairedRunner struct {
	*fakeRunner
	t        *testing.T
	onLaunch func() // called as a launch begins

	mu    sync.Mutex
	pairs []*pairedProcess
}

type pairedProcess struct {
	Process
	child *exec.Cmd
	ended chan struct{}
}

func (p *pairedProcess) PID() int { return p.child.Process.Pid }

func (p *pairedProcess) Stop(ctx context.Context) error {
	_ = p.child.Process.Kill()
	<-p.ended
	return p.Process.Stop(ctx)
}

func (r *pairedRunner) Launch(ctx context.Context, spec LaunchSpec) (Process, error) {
	if r.onLaunch != nil {
		r.onLaunch()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	// As the tool does: it goes on with the conversation it is given, and makes one of its own otherwise.
	r.initSID = "conversation-" + model.NewID().String()
	if i := slices.Index(spec.Args, "--resume"); i >= 0 && i+1 < len(spec.Args) {
		r.initSID = spec.Args[i+1]
	}
	fake, err := r.fakeRunner.Launch(ctx, spec)
	if err != nil {
		return nil, err
	}
	p := &pairedProcess{Process: fake, child: exec.Command("sleep", "300"), ended: make(chan struct{})}
	if err := p.child.Start(); err != nil {
		return nil, err
	}
	go func() { _ = p.child.Wait(); close(p.ended) }()
	r.t.Cleanup(func() { _ = p.child.Process.Kill(); <-p.ended })
	r.pairs = append(r.pairs, p)
	return p, nil
}

// alive is how many of its processes still run.
func (r *pairedRunner) alive() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, p := range r.pairs {
		select {
		case <-p.ended:
		default:
			n++
		}
	}
	return n
}

// haServer is one of several servers over one store and one data directory.
type haServer struct {
	t        *testing.T
	m        *Module
	election *turns
	runner   *pairedRunner
	st       store.Store
	tenant   model.TenantID
	launcher model.ID // whose sessions they are
	root     string   // the root whose lock is the data directory's
	opts     []Option
}

// openGate lets every launch through.
type openGate struct{}

func (openGate) Authorize(context.Context, model.TenantID, LaunchIntent) (LaunchDecision, error) {
	return LaunchDecision{Allowed: true}, nil
}

// firstHAServer is a server that leads the deployment as it starts, over a new store and data directory.
func firstHAServer(t *testing.T, opts ...Option) *haServer {
	t.Helper()
	return firstHAServerOn(t, storeConfigFor(t), opts...)
}

// firstHAServerOn is firstHAServer over the store cfg names.
func firstHAServerOn(t *testing.T, cfg store.Config, opts ...Option) *haServer {
	t.Helper()
	data := t.TempDir()
	root := filepath.Join(data, "tool-tmp")
	t.Cleanup(confine.UseChildTempRoot(root))
	s := &haServer{t: t, election: &turns{}, launcher: model.NewID(), root: root, opts: append([]Option{
		WithSessionWorkspaceRoot(t.TempDir()), WithCredentialSource(staticCred()), WithClaudeHookPEP(data, "/bin/true"), WithLaunchGate(openGate{}),
	}, opts...)}
	s.runner = &pairedRunner{fakeRunner: &fakeRunner{}, t: t}
	s.m, s.st, s.tenant, _ = newRuntimeHarnessOn(t, cfg, append(slices.Clone(s.opts), WithRunner(s.runner))...)
	s.m.ApprovalRecoveryTenants = func(context.Context) ([]model.TenantID, error) { return []model.TenantID{s.tenant}, nil }
	s.join("server-a")
	s.election.lead(1)
	s.start()
	return s
}

// nextHAServer is another server of s's deployment. It has not started.
func (s *haServer) nextHAServer(name string) *haServer {
	s.t.Helper()
	n := &haServer{t: s.t, election: &turns{}, launcher: s.launcher, root: s.root, st: s.st, tenant: s.tenant, opts: s.opts}
	n.runner = &pairedRunner{fakeRunner: &fakeRunner{}, t: s.t}
	n.m = restartModule(s.t, s.m, s.st, s.tenant, append(slices.Clone(s.opts), WithRunner(n.runner))...)
	n.join(name)
	return n
}

func (s *haServer) join(name string) {
	s.m.ScheduleLeader = s.election
	s.m.ScheduleNodeID = name
	s.m.QueuedCredentialCapture = sealCredential
	s.m.QueuedLaunchAuthorization = func(_ context.Context, _ model.TenantID, c auth.QueuedCredential, _ string, _ model.ID) (auth.Principal, error) {
		return auth.Principal{Kind: auth.KindUser, UserID: c.UserID}, nil
	}
}

func (s *haServer) start() {
	s.t.Helper()
	if err := s.m.Start(context.Background()); err != nil {
		s.t.Fatal(err)
	}
	if !s.m.TakesTurns() {
		s.t.Fatal("a server whose store elects a leader does not lead in turn")
	}
}

func (s *haServer) create(ctx context.Context) (runDTO, error) {
	return createRestartableTestRun(s.t, s.m, ctx, s.tenant, CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: actorU, ActorKind: actorKindU,
		queuedCredential: launchCredential(s.launcher),
	})
}

func (s *haServer) conversation(ref string) string {
	d, _ := s.m.getRun(context.Background(), s.tenant, ref)
	return d.ClaudeSessionID
}

// session starts one and returns its run once its conversation is known.
func (s *haServer) session() string {
	s.t.Helper()
	run, err := s.create(context.Background())
	if err != nil {
		s.t.Fatal(err)
	}
	waitFor(s.t, "the conversation of a new session", func() bool { return s.conversation(run.RunRef) != "" })
	return run.RunRef
}

func (s *haServer) runsHere(ref string) bool {
	d, err := s.m.getRun(context.Background(), s.tenant, ref)
	_, live := s.m.rt.getLive(s.tenant, ref)
	return err == nil && live && d.ProcessState == stateRunning
}

func (s *haServer) row(ref string) model.Record {
	s.t.Helper()
	rec, err := s.m.loadRun(context.Background(), s.tenant, ref)
	if err != nil {
		s.t.Fatal(err)
	}
	return rec
}

// directoryHeld reports whether any server holds the data directory.
func (s *haServer) directoryHeld() bool {
	s.t.Helper()
	hold, err := confine.TryHoldRoot(s.root)
	if errors.Is(err, confine.ErrChildTempHeld) {
		return true
	}
	if err != nil {
		s.t.Fatal(err)
	}
	hold.Release()
	return false
}

// deadEnginesFiles leaves what an engine that died leaves: a run's launch files and a child's
// temporary directory. It returns them.
func (s *haServer) deadEnginesFiles() []string {
	s.t.Helper()
	left := []string{
		filepath.Join(filepath.Dir(s.root), "run", string(model.NewID()), "pep-settings.json"),
		filepath.Join(s.root, "s-1234", "file"),
	}
	for _, path := range left {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			s.t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
			s.t.Fatal(err)
		}
	}
	return left
}

func present(paths []string) (n int) {
	for _, path := range paths {
		if _, err := os.Lstat(path); err == nil {
			n++
		}
	}
	return n
}

// A server that stands by leaves the sessions, their rows and their files to the one that leads. When
// its turn comes it waits until that one has ended its sessions and given the data directory back,
// says so to whoever starts a session meanwhile, and then goes on with them.
func TestServersThatShareADataDirectoryRunTheSessionsInTurn(t *testing.T) {
	ctx := context.Background()
	a := firstHAServer(t)
	run := a.session()
	files := a.deadEnginesFiles()
	before := a.row(run)

	b := a.nextHAServer("server-b")
	stillAlive := -1
	b.runner.onLaunch = func() {
		if stillAlive < 0 {
			stillAlive = a.runner.alive()
		}
	}
	b.start()
	if got := b.row(run); got.String(colState) != stateRunning || got[model.ColVersion] != before[model.ColVersion] {
		t.Fatalf("a server that stands by changed the row of a session the other one runs: %q, version %v, was %v", got.String(colState), got[model.ColVersion], before[model.ColVersion])
	}
	if n := present(files); n != len(files) {
		t.Fatalf("a server that stands by removed files under the leader's sessions: %d of %d left", n, len(files))
	}
	if _, err := b.create(ctx); !errors.Is(err, store.ErrNotLeader) || launchCount(b.runner.fakeRunner) != 0 {
		t.Fatalf("a session on the server that stands by: %v after %d launches, want %v and none", err, launchCount(b.runner.fakeRunner), store.ErrNotLeader)
	}
	if _, err := b.m.launch(ctx, b.runner, LaunchSpec{}); !errors.Is(err, store.ErrNotLeader) {
		t.Fatalf("a tool on the server that stands by: %v, want %v", err, store.ErrNotLeader)
	}

	// The database elects the second server; the first one does not know it yet.
	b.election.lead(2)
	waitFor(t, "the new leader to say that it waits", func() bool { _, why := b.m.WaitsForDataDirectory(); return why != nil })
	if holder, why := b.m.WaitsForDataDirectory(); holder != "server-a" || !errors.Is(why, confine.ErrChildTempHeld) {
		t.Fatalf("the new leader waits for %q (%v), want server-a, which uses the data directory", holder, why)
	}
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	_, err := b.create(short)
	var refused *runErr
	if seconds, passes := RetryAfter(err); !passes || seconds == 0 || !errors.As(err, &refused) || refused.status != http.StatusServiceUnavailable || !strings.Contains(refused.msg, `"server-a"`) {
		t.Fatalf("a session while the new leader waits: %v, want 503 naming server-a and when to ask again", err)
	}
	// The record of the session still says that it runs, and it will, here: a message is not refused for good.
	for how, send := range map[string]func() error{
		"text": func() error { return b.m.sendTextInput(ctx, b.tenant, run, "go on") },
		"line": func() error {
			return b.m.sendInput(ctx, b.tenant, run, []byte(`{"type":"user","message":{"role":"user","content":"go on"}}`))
		},
	} {
		err := send()
		if seconds, passes := RetryAfter(err); !passes || seconds == 0 || !errors.As(err, &refused) || refused.status != http.StatusServiceUnavailable {
			t.Fatalf("a message (%s) while the new leader waits: %v, want 503 and when to ask again", how, err)
		}
	}
	// It learns it from the note of the new leader (it is cut off from the database).
	a.election.tell(store.LeadershipLost)

	waitFor(t, "the session to go on under the new leader", func() bool { return b.runsHere(run) })
	b.m.rt.approvalWG.Wait()
	if stillAlive != 0 || a.runner.alive() != 0 {
		t.Fatalf("%d processes of the first server ran when the second one started, %d still do", stillAlive, a.runner.alive())
	}
	if args := b.runner.lastSpec().Args; !slices.Contains(args, a.conversation(run)) {
		t.Fatalf("the session did not go on with its conversation: %q", args)
	}
	if n := present(files); n != 0 {
		t.Fatalf("%d files of a dead engine are left after the takeover", n)
	}
	if _, why := b.m.WaitsForDataDirectory(); why != nil {
		t.Fatalf("the leader still says that it waits for the data directory: %v", why)
	}
	if _, live := a.m.rt.getLive(a.tenant, run); live {
		t.Fatal("the first server still holds the session")
	}
	if _, err := a.create(ctx); !errors.Is(err, store.ErrNotLeader) {
		t.Fatalf("a session on the server whose turn ended: %v, want %v", err, store.ErrNotLeader)
	}
	created := b.session()

	// And back: the first server takes its next turn in the same process.
	b.election.tell(store.LeadershipLost)
	a.election.tell(store.LeadershipElsewhere)
	b.election.tell(store.LeadershipElsewhere)
	a.election.lead(3)
	waitFor(t, "the sessions to go on under the first server again", func() bool { return a.runsHere(run) && a.runsHere(created) })
	a.m.rt.approvalWG.Wait()
	if n := b.runner.alive(); n != 0 {
		t.Fatalf("%d processes of the second server still run", n)
	}
}

// A server that cannot lock the data directory cannot tell whether another one still uses it. It starts
// nothing, says why, and takes over as soon as it can.
func TestAServerThatCannotLockTheDataDirectoryStartsNothing(t *testing.T) {
	a := firstHAServer(t)
	run := a.session()
	b := a.nextHAServer("server-b")
	b.start()
	a.election.tell(store.LeadershipLost)
	a.election.tell(store.LeadershipElsewhere)
	waitFor(t, "the data directory to be given back", func() bool { return !a.directoryHeld() })
	// A storage that does not answer, as far as the server can see: what has the lock's name is no
	// file that it can open.
	lock := a.root + ".lock"
	if err := errors.Join(os.Remove(lock), os.Mkdir(lock, 0o700)); err != nil {
		t.Fatal(err)
	}
	b.election.lead(2)
	waitFor(t, "the new leader to say why it waits", func() bool { _, why := b.m.WaitsForDataDirectory(); return why != nil })
	if holder, why := b.m.WaitsForDataDirectory(); holder != "" || errors.Is(why, confine.ErrChildTempHeld) {
		t.Fatalf("the new leader waits for %q (%v), want for a lock that it cannot take", holder, why)
	}
	short, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := b.create(short)
	var refused *runErr
	if seconds, passes := RetryAfter(err); !passes || seconds == 0 || !errors.As(err, &refused) || refused.status != http.StatusServiceUnavailable || !strings.Contains(refused.msg, "cannot lock the data directory") {
		t.Fatalf("a session on a leader that cannot lock the data directory: %v, want 503 that says so and when to ask again", err)
	}
	time.Sleep(followLook + followLook/2) // it has tried once more
	if n := launchCount(b.runner.fakeRunner); n != 0 {
		t.Fatalf("%d tools started on a server that cannot tell whether another one uses their homes", n)
	}

	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the session to go on under the new leader", func() bool { return b.runsHere(run) })
	b.m.rt.approvalWG.Wait()
	if _, why := b.m.WaitsForDataDirectory(); why != nil || !b.directoryHeld() {
		t.Fatalf("after the takeover: it waits (%v), data directory held %v", why, b.directoryHeld())
	}
}

// After a failover of the database to a copy that lacks the first server's turn, the next server's turn
// has the same number. A server that is cut off from the database still learns from the note in the lock's
// file that it has to leave.
func TestATurnWithTheSameNumberEndsTheOneBefore(t *testing.T) {
	a := firstHAServer(t)
	run := a.session()
	b := a.nextHAServer("server-b")
	b.start()
	a.election.tell(store.LeadershipLost)
	time.Sleep(followLook + followLook/2) // it has read its own note, which ends nothing
	if !a.runsHere(run) || !a.directoryHeld() {
		t.Fatal("a server that lost the lead left because of its own note")
	}

	b.election.lead(a.election.Epoch())
	waitFor(t, "the new leader to say that it waits", func() bool { _, why := b.m.WaitsForDataDirectory(); return why != nil })
	if holder, _ := b.m.WaitsForDataDirectory(); holder != "server-a" {
		t.Fatalf("the new leader waits for %q, want server-a", holder)
	}
	waitFor(t, "the session to go on under the new leader", func() bool { return b.runsHere(run) })
	b.m.rt.approvalWG.Wait()
	if n := a.runner.alive(); n != 0 {
		t.Fatalf("%d processes of the first server still run", n)
	}
}

// Losing the lead ends no session by itself: what runs goes on
// while no other server leads, and new sessions start again as soon as this one leads again.
func TestALostLeadershipEndsNoSessionWhileNobodyElseLeads(t *testing.T) {
	ctx := context.Background()
	a := firstHAServer(t)
	run := a.session()

	a.election.tell(store.LeadershipLost)
	if _, err := a.create(ctx); !errors.Is(err, store.ErrNotLeader) {
		t.Fatalf("a session while nobody leads: %v, want %v", err, store.ErrNotLeader)
	}
	time.Sleep(followLook + followLook/2) // it has looked once more whether another server leads
	if !a.runsHere(run) || a.runner.alive() != 1 || !a.directoryHeld() {
		t.Fatalf("while nobody leads: session runs %v, %d processes, data directory held %v; want it as it was", a.runsHere(run), a.runner.alive(), a.directoryHeld())
	}

	a.election.lead(2)
	waitFor(t, "sessions to start again", func() bool { return a.m.rt.leads.refusal() == nil })
	if created := a.session(); !a.runsHere(created) || !a.runsHere(run) || a.runner.alive() != 2 || launchCount(a.runner.fakeRunner) != 2 {
		t.Fatalf("after the same server leads again: %d processes, %d launches; want both sessions, each started once", a.runner.alive(), launchCount(a.runner.fakeRunner))
	}
}

// What else runs only on the server that leads (Dependencies.TurnBegins) starts beside each takeover,
// goes on while nobody else leads, and ends once another server does.
func TestWhatRunsOnlyOnTheServerThatLeadsFollowsItsTurn(t *testing.T) {
	a := firstHAServer(t)
	b := a.nextHAServer("server-b")
	calls := make(chan string, 4)
	b.m.TurnBegins = func() { calls <- "begins" }
	b.m.TurnEnds = func() { calls <- "ends" }
	next := func(want string) {
		t.Helper()
		select {
		case got := <-calls:
			if got != want {
				t.Fatalf("the turn %s, want %s", got, want)
			}
		case <-time.After(testHangBound):
			t.Fatalf("nothing said that the turn %s", want)
		}
	}
	b.start()
	a.election.tell(store.LeadershipLost)
	a.election.tell(store.LeadershipElsewhere)
	waitFor(t, "the data directory to be given back", func() bool { return !a.directoryHeld() })
	if len(calls) != 0 {
		t.Fatalf("on a server that stands by, the turn %s", <-calls)
	}
	b.election.lead(2)
	next("begins")

	waitFor(t, "sessions to start", func() bool { return b.m.rt.leads.refusal() == nil })
	b.election.tell(store.LeadershipLost)
	b.election.lead(3)
	waitFor(t, "sessions to start again", func() bool { return b.m.rt.leads.refusal() == nil })
	if len(calls) != 0 {
		t.Fatalf("while nobody else led, the turn %s", <-calls)
	}

	b.election.tell(store.LeadershipLost)
	b.election.tell(store.LeadershipElsewhere)
	next("ends")
	b.election.lead(5)
	next("begins")
}

// What another part of the server runs in the data directory (InTurn) begins with each turn and goes on
// while nobody else leads. When another server takes over, that one waits for it.
func TestTheDataDirectoryIsGivenBackOnlyWhenTheWorkInTheTurnHasEnded(t *testing.T) {
	a := firstHAServer(t)
	b := a.nextHAServer("server-b")
	b.start()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	began, told, mayEnd := make(chan string, 4), make(chan struct{}), make(chan struct{})
	var over sync.WaitGroup
	over.Go(func() {
		a.m.InTurn(ctx, func(turn context.Context) {
			began <- "a"
			<-turn.Done()
			close(told)
			<-mayEnd
		})
	})
	over.Go(func() { b.m.InTurn(ctx, func(context.Context) { began <- "b" }) })
	next := func(want string) {
		t.Helper()
		select {
		case got := <-began:
			if got != want {
				t.Fatalf("the work began on %s, want %s", got, want)
			}
		case <-time.After(testHangBound):
			t.Fatalf("the work never began on %s", want)
		}
	}
	next("a")

	a.election.tell(store.LeadershipLost)
	a.election.lead(2)
	waitFor(t, "sessions to start again", func() bool { return a.m.rt.leads.refusal() == nil })
	select {
	case <-told:
		t.Fatal("the work was told to end while nobody else led")
	default:
	}

	a.election.tell(store.LeadershipLost)
	a.election.tell(store.LeadershipElsewhere)
	<-told
	b.election.lead(3)
	waitFor(t, "the new leader to say that it waits", func() bool { _, why := b.m.WaitsForDataDirectory(); return why != nil })
	if !a.directoryHeld() || len(began) != 0 {
		t.Fatalf("before the work of the last turn ended: data directory held %v, begun %d times more", a.directoryHeld(), len(began))
	}
	close(mayEnd)
	next("b")

	// The module's own stop ends it too.
	if err := b.m.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	cancel()
	over.Wait()
}

// What a server ends because another one leads it ends without a word to the store: that one reads
// the rows, and this one may not reach the database at all.
func TestAServerWhoseTurnEndedLeavesItsRowsToTheNext(t *testing.T) {
	a := firstHAServer(t)
	run := a.session()
	awaitRunFollowUps(a.m)
	before := a.row(run)
	kept := filepath.Join(filepath.Dir(a.root), "run", run)
	if err := os.MkdirAll(kept, 0o700); err != nil {
		t.Fatal(err)
	}

	a.election.tell(store.LeadershipLost)
	a.election.tell(store.LeadershipElsewhere)
	waitFor(t, "the data directory to be given back", func() bool { return !a.directoryHeld() })
	if n := a.runner.alive(); n != 0 || len(a.m.rt.snapshotLive()) != 0 {
		t.Fatalf("%d processes and %d live sessions are left after the turn ended", n, len(a.m.rt.snapshotLive()))
	}
	after := a.row(run)
	if after.String(colState) != stateRunning || after[model.ColVersion] != before[model.ColVersion] {
		t.Fatalf("the row says %q in version %v, was %q in %v: the server whose turn ended wrote it", after.String(colState), after[model.ColVersion], before.String(colState), before[model.ColVersion])
	}
	if _, err := os.Lstat(kept); err != nil {
		t.Fatalf("the run's files, which the next leader hides the tool's values with, are gone: %v", err)
	}
}

// A session whose process is being made while its server's turn ends leaves none behind, and the data
// directory is not given back before it has ended.
func TestAStartUnderWayEndsWithItsServersTurn(t *testing.T) {
	a := firstHAServer(t)
	inLaunch, goOn := make(chan struct{}), make(chan struct{})
	a.runner.onLaunch = func() { close(inLaunch); <-goOn }
	answered := make(chan error, 1)
	go func() {
		_, err := a.create(context.Background())
		answered <- err
	}()
	<-inLaunch
	a.election.tell(store.LeadershipLost)
	a.election.tell(store.LeadershipElsewhere)
	time.Sleep(200 * time.Millisecond)
	if !a.directoryHeld() {
		t.Fatal("the data directory was given back while a session's process was being made")
	}
	close(goOn)
	waitFor(t, "the data directory to be given back", func() bool { return !a.directoryHeld() })
	if n := a.runner.alive(); n != 0 || len(a.m.rt.snapshotLive()) != 0 {
		t.Fatalf("%d processes and %d live sessions are left after the turn ended", n, len(a.m.rt.snapshotLive()))
	}
	select {
	case <-answered:
	case <-time.After(testHangBound):
		t.Fatal("the start never answered")
	}
}

// A tool that only reads a home, for a stored conversation or a list of models, is no session: it ends
// with its server's turn all the same, before the data directory is given back.
func TestAToolThatReadsAHomeEndsWithItsServersTurn(t *testing.T) {
	for name, read := range map[string]func(*haServer, ProviderHomeSnapshot) error{
		"a stored conversation": func(s *haServer, home ProviderHomeSnapshot) error {
			return s.m.withStoredReader(context.Background(), s.tenant, model.Record{}, home, func(string) []string { return nil }, testHangBound,
				func(ctx context.Context, _ Process) error { <-ctx.Done(); return ctx.Err() })
		},
		"a list of models": func(s *haServer, home ProviderHomeSnapshot) error {
			_, err := s.m.readToolModelCatalog(context.Background(), home)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			a := firstHAServer(t, WithProviderDriver(NewOpenCodeDriver()), WithDriverProgram(providerDriverOpenCode, os.Args[0]))
			home := ProviderHomeSnapshot{Driver: providerDriverOpenCode, UserHome: t.TempDir(), ConfigHome: t.TempDir()}
			ended := make(chan error, 1)
			go func() { ended <- read(a, home) }()
			waitFor(t, "the tool to run", func() bool { return a.runner.alive() == 1 || len(ended) == 1 })
			if len(ended) == 1 {
				t.Fatalf("the read ended before its tool: %v", <-ended)
			}
			a.election.tell(store.LeadershipLost)
			a.election.tell(store.LeadershipElsewhere)
			waitFor(t, "the data directory to be given back", func() bool { return !a.directoryHeld() })
			if a.runner.alive() != 0 {
				t.Fatal("the data directory was given back while a tool read a home in it")
			}
			if err := <-ended; err == nil {
				t.Fatal("a read whose tool was ended says that it succeeded")
			}
			if err := read(a, home); !errors.Is(err, store.ErrNotLeader) || launchCount(a.runner.fakeRunner) != 1 {
				t.Fatalf("a read after the turn: %v after %d launches in all, want %v and no second one", err, launchCount(a.runner.fakeRunner), store.ErrNotLeader)
			}
		})
	}
}

// A turn that ends while the server takes over opens no session, gives the data directory back, and
// the next turn takes over from the beginning.
func TestATakeoverWhoseTurnEndsIsMadeAgainInTheNext(t *testing.T) {
	a := firstHAServer(t)
	run := a.session()
	b := a.nextHAServer("server-b")
	b.start()
	a.election.tell(store.LeadershipLost)
	a.election.tell(store.LeadershipElsewhere)
	waitFor(t, "the data directory to be given back", func() bool { return !a.directoryHeld() })

	var once sync.Once
	b.m.ApprovalRecoveryTenants = func(context.Context) ([]model.TenantID, error) {
		once.Do(func() { b.election.tell(store.LeadershipLost) })
		return []model.TenantID{b.tenant}, nil
	}
	b.election.lead(2)
	waitFor(t, "the takeover to begin", func() bool { return !b.election.Active() })
	waitFor(t, "the data directory to be given back", func() bool { return !b.directoryHeld() })
	if err := b.m.rt.leads.refusal(); !errors.Is(err, store.ErrNotLeader) || launchCount(b.runner.fakeRunner) != 0 {
		t.Fatalf("after a takeover whose turn ended: gate %v, %d launches; want %v and none", err, launchCount(b.runner.fakeRunner), store.ErrNotLeader)
	}

	b.election.lead(3)
	waitFor(t, "the session to go on", func() bool { return b.runsHere(run) })
	b.m.rt.approvalWG.Wait()
}

// A server that stops gives the data directory back once its sessions have ended, so that the next one
// need not wait for its process to end.
func TestAServerThatStopsGivesTheDataDirectoryBack(t *testing.T) {
	a := firstHAServer(t)
	run := a.session()
	if !a.directoryHeld() {
		t.Fatal("a server that leads does not hold the data directory")
	}
	if err := a.m.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if a.directoryHeld() || a.runner.alive() != 0 || a.m.TakesTurns() {
		t.Fatalf("after Stop: data directory held %v, %d processes", a.directoryHeld(), a.runner.alive())
	}
	if d, err := a.m.getRun(context.Background(), a.tenant, run); err != nil || d.Reason != engineStoppedReason {
		t.Fatalf("a session of a server that stops: reason %q (%v), want the engine's own stop", d.Reason, err)
	}

	// The next one goes on with it at once.
	b := a.nextHAServer("server-b")
	b.election.lead(2)
	b.start()
	waitFor(t, "the session to go on", func() bool { return b.runsHere(run) })
	b.m.rt.approvalWG.Wait()
}

// A launch that an update kept from starting is asked again by the server that leads right after it
// (WithUpdateWindow). One that stands by at its start leaves it alone, also when its turn comes later:
// the session is another server's, and may have failed long before.
func TestAServerThatStoodByAsksNoFailedLaunchAgain(t *testing.T) {
	ctx := context.Background()
	for _, standsBy := range []bool{false, true} {
		a := firstHAServer(t)
		running := a.session()
		from := time.Now()
		before := knownRunRefs(t, a.m, ctx, a.tenant)
		a.runner.fakeRunner.mu.Lock()
		a.runner.launchErr = networkBoundaryErr(errors.New("mount layer: no valid descriptor"))
		a.runner.fakeRunner.mu.Unlock()
		if _, err := a.create(ctx); err == nil {
			t.Fatal("the launch did not fail")
		}
		failed := newRunRefSince(t, a.m, ctx, a.tenant, before)
		time.Sleep(20 * time.Millisecond)
		a.opts = append(a.opts, WithUpdateWindow(from, time.Now()))

		b := a.nextHAServer("server-b")
		if standsBy {
			b.start()
		}
		if err := a.m.Stop(ctx); err != nil {
			t.Fatal(err)
		}
		b.election.lead(2)
		if !standsBy {
			b.start()
		}
		// One pass goes on with both: once it has resumed the session that ran, its end says the rest.
		waitFor(t, "the session to go on", func() bool { return b.runsHere(running) })
		b.m.rt.approvalWG.Wait()
		if state := b.row(failed).String(colState); (state == stateFailed) != standsBy {
			t.Errorf("stands by at its start %v: the session that failed is %q", standsBy, state)
		}
	}
}

// A person's shell ends with the turn of its server too.
func TestATerminalEndsWithItsServersTurn(t *testing.T) {
	requireSessionMounts(t)
	a := firstHAServer(t)
	a.m.UseAccountsRoot(t.TempDir())
	folder := mkWorkspace(t, a.m, a.tenant, CreateWorkspaceParams{})
	term := startTestTerminal(t, a.m, a.tenant, folder.WorkspaceRef)
	a.election.tell(store.LeadershipLost)
	if _, err := a.m.startTerminal(context.Background(), a.tenant, folder.WorkspaceRef, terminalWho1, 24, 80); !errors.Is(err, store.ErrNotLeader) {
		t.Fatalf("a terminal while nobody leads: %v, want %v", err, store.ErrNotLeader)
	}
	select {
	case <-term.done():
		t.Fatal("a shell ended while nobody else leads")
	case <-time.After(followLook + followLook/2):
	}
	a.election.tell(store.LeadershipElsewhere)
	waitFor(t, "the data directory to be given back", func() bool { return !a.directoryHeld() })
	select {
	case <-term.done():
	default:
		t.Fatal("a shell still runs after the data directory was given back")
	}
}

// firstTurnEnds makes the first server see that another one leads, and give the directory back.
func (s *haServer) firstTurnEnds() {
	s.t.Helper()
	s.election.tell(store.LeadershipLost)
	s.election.tell(store.LeadershipElsewhere)
	waitFor(s.t, "the data directory to be given back", func() bool { return !s.directoryHeld() })
}

// silentStorage makes the storage of the data directory keep every request for its lock until answer
// is called, as an NFS mount does whose server is away.
func silentStorage(t *testing.T) (answer func()) {
	t.Helper()
	back := make(chan struct{})
	ask, wait := tryHoldRoot, storageAnswerWait
	tryHoldRoot = func(root string) (*confine.RootHold, error) {
		<-back
		return ask(root)
	}
	storageAnswerWait = 20 * time.Millisecond
	answer = sync.OnceFunc(func() { close(back) })
	t.Cleanup(func() { answer(); tryHoldRoot, storageAnswerWait = ask, wait })
	return answer
}

// A server whose storage does not answer says so instead of waiting for it, writes nothing there, and
// takes over once it answers.
func TestAServerSaysThatItsStorageDoesNotAnswer(t *testing.T) {
	a := firstHAServer(t)
	b := a.nextHAServer("server-b")
	b.start()
	a.firstTurnEnds()
	answer := silentStorage(t)

	b.election.lead(2)
	waitFor(t, "the new leader to say that it waits", func() bool { _, why := b.m.WaitsForDataDirectory(); return why != nil })
	short, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := b.create(short)
	if _, passes := RetryAfter(err); !passes || !strings.Contains(err.Error(), "storage of the data directory, which does not answer") {
		t.Fatalf("a session while the storage does not answer: %v", err)
	}
	if note, _ := confine.ReadLockNote(b.root); !strings.HasPrefix(note.Server, "server-a") {
		t.Fatalf("the server wrote to a storage that does not answer: %+v", note)
	}
	if holder, why := b.m.WaitsForDataDirectory(); holder != "" || !errors.Is(why, ErrStorageSilent) {
		t.Fatalf("the new leader waits for %q (%v), want for a storage that does not answer", holder, why)
	}
	answer()
	waitFor(t, "sessions to start", func() bool { return b.m.rt.leads.refusal() == nil })
	if _, why := b.m.WaitsForDataDirectory(); why != nil {
		t.Fatalf("the server still says that it waits: %v", why)
	}
}

// A lock that the storage gives after the turn has ended goes back at once.
func TestALockThatComesAfterTheTurnIsGivenBack(t *testing.T) {
	a := firstHAServer(t)
	b := a.nextHAServer("server-b")
	b.start()
	a.firstTurnEnds()
	answer := silentStorage(t)
	b.election.lead(2)
	waitFor(t, "the new leader to say that it waits", func() bool { _, why := b.m.WaitsForDataDirectory(); return why != nil })
	b.election.tell(store.LeadershipLost)
	b.election.tell(store.LeadershipElsewhere)
	answer()
	a.election.lead(3)
	waitFor(t, "sessions to start on the other server", func() bool { return a.m.rt.leads.refusal() == nil })
}

// A server that is cut off from the database leaves when it reads the note of another one whose turn
// came after its own, whatever that one is called: a failover to an older copy of the database can
// give a number again, and two servers can share a host name.
func TestTheNoteOfAnotherServerEndsTheTurn(t *testing.T) {
	for name, next := range map[string]struct {
		server string
		epoch  uint64
	}{
		"a higher number":                   {"server-b", 6},
		"the same number and the same name": {"server-a", 5},
	} {
		t.Run(name, func(t *testing.T) {
			a := firstHAServer(t)
			a.election.tell(store.LeadershipLost)
			a.election.lead(5)
			waitFor(t, "sessions to start again", func() bool { return a.m.rt.leads.refusal() == nil })
			b := a.nextHAServer(next.server)
			b.start()
			b.election.lead(next.epoch)
			waitFor(t, "the new leader to say that it waits", func() bool { _, why := b.m.WaitsForDataDirectory(); return why != nil })
			a.election.tell(store.LeadershipLost)
			waitFor(t, "the first server to leave", func() bool { return b.m.rt.leads.refusal() == nil })
		})
	}
}

// A server that leads again has written its note before it recovers what waits: a late one replaces the
// note of a server that began to lead since, which then waits until this one stops.
func TestAServerThatLeadsAgainWritesItsNoteBeforeItRecoversWhatWaits(t *testing.T) {
	a := firstHAServer(t)
	a.election.tell(store.LeadershipLost)
	waitFor(t, "sessions to stop starting", func() bool { return a.m.rt.leads.refusal() != nil })
	number := make(chan uint64, 1)
	tenants := a.m.rt.ApprovalRecoveryTenants
	a.m.rt.ApprovalRecoveryTenants = func(ctx context.Context) ([]model.TenantID, error) {
		note, _ := confine.ReadLockNote(a.root)
		select {
		case number <- note.Epoch:
		default:
		}
		return tenants(ctx)
	}
	a.election.lead(5)
	select {
	case got := <-number:
		if got != 5 {
			t.Fatalf("as the recovery begins, the note has the number %d, want 5", got)
		}
	case <-time.After(time.Minute):
		t.Fatal("the server that leads again recovers nothing")
	}
}

// A note of an earlier turn ends nothing. One of the same number does when it is another server's, and
// a note of an earlier version, which has no more than the name and the number, goes by its number.
func TestANoteGoesByItsNumberAndThenByItsServer(t *testing.T) {
	root := filepath.Join(t.TempDir(), "tool-tmp")
	f := &follower{elector: &turns{epoch: 5}, server: "server-a", id: "0123456789ab", root: root}
	for _, tt := range []struct {
		note confine.LockNote
		want bool
	}{
		{confine.LockNote{Server: "server-b", Epoch: 6}, true},
		{confine.LockNote{Server: "server-b", Epoch: 5}, false},
		{confine.LockNote{Server: "server-b#ba9876543210", Epoch: 6}, true},
		{confine.LockNote{Server: "server-b#ba9876543210", Epoch: 5}, true},
		{confine.LockNote{Server: "server-b#ba9876543210", Epoch: 4}, false},
		{confine.LockNote{Server: "server-b#ba9876543210"}, true}, // no number to compare
		{confine.LockNote{Server: "server-a#0123456789ab", Epoch: 6}, false},
	} {
		if err := confine.WriteLockNote(root, tt.note); err != nil {
			t.Fatal(err)
		}
		if got := f.askedToLeave(); got != tt.want {
			t.Errorf("asked to leave by %+v = %v, want %v", tt.note, got, tt.want)
		}
	}
}

// A server's turn can end while the storage answers its request for the lock. It writes no note then:
// the server that leads again has its own there, and would end its sessions for the late one the next
// time that it loses the lead for a moment.
func TestAServerWhoseTurnEndsWhileTheStorageAnswersWritesNoNote(t *testing.T) {
	a := firstHAServer(t)
	run := a.session()
	a.election.tell(store.LeadershipLost)
	a.election.lead(3)
	note := func() confine.LockNote { n, _ := confine.ReadLockNote(a.root); return n }
	waitFor(t, "the note of the server that leads again", func() bool { return note().Epoch == 3 })
	want := note()

	b := a.nextHAServer("server-b")
	b.election.lead(2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	late := &follower{m: b.m, elector: b.election, server: "server-b", id: "ba9876543210", root: b.root, ctx: ctx, wake: make(chan struct{}, 1)}
	ask := tryHoldRoot
	defer func() { tryHoldRoot = ask }()
	tryHoldRoot = func(root string) (*confine.RootHold, error) {
		hold, err := ask(root)
		late.told(store.LeadershipLost)
		return hold, err
	}
	late.told(store.LeadershipHere)
	if late.takeDirectory() || note() != want {
		t.Fatalf("while the other server has the lock: the note is %+v, want %+v", note(), want)
	}

	// A late note that is there all the same, because the turn ended as it was written.
	if err := confine.WriteLockNote(a.root, confine.LockNote{Server: "server-b#ba9876543210", Epoch: 2}); err != nil {
		t.Fatal(err)
	}
	a.election.tell(store.LeadershipLost)
	time.Sleep(followLook + followLook/2) // it has looked once more whether another server leads
	if !a.runsHere(run) || a.runner.alive() != 1 || !a.directoryHeld() {
		t.Fatalf("a note of an earlier turn: session runs %v, %d processes, data directory held %v; want it as it was", a.runsHere(run), a.runner.alive(), a.directoryHeld())
	}

	// And when the lock is free.
	a.election.tell(store.LeadershipElsewhere)
	waitFor(t, "the data directory to be given back", func() bool { return !a.directoryHeld() })
	if err := confine.WriteLockNote(a.root, want); err != nil {
		t.Fatal(err)
	}
	late.told(store.LeadershipHere)
	took := late.takeDirectory()
	late.release()
	if !took || note() != want {
		t.Fatalf("with the lock free (taken %v): the note is %+v, want %+v", took, note(), want)
	}
}

// A server that leads twice under one number, and waits both times, says so both times.
func TestAServerSaysThatItWaitsInEachOfItsTurns(t *testing.T) {
	a := firstHAServer(t)
	b := a.nextHAServer("server-b")
	b.start()
	for _, turn := range []string{"first", "second"} {
		b.election.lead(2)
		waitFor(t, "the new leader to say in its "+turn+" turn that it waits", func() bool {
			holder, why := b.m.WaitsForDataDirectory()
			return errors.Is(why, confine.ErrChildTempHeld) && holder == "server-a"
		})
		b.election.tell(store.LeadershipLost)
		if _, why := b.m.WaitsForDataDirectory(); why != nil {
			t.Fatalf("a server that does not lead says that it waits: %v", why)
		}
	}
}
