// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package executor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// ownedRuntime is one runtime of the operator, shared by every organization, with something
// behind it that keeps what was applied. What is there is always of the name in want.
type ownedRuntime struct {
	backend Backend
	want    Desired            // org-a's definition
	state   func() string      // all that is there, "" for nothing
	owner   func() string      // whose it says it is
	give    func(owner string) // writes another owner on what is there; "" for none, as before 1.0.6
	replace func()             // org-b's object takes the name; nil where only this process writes, or its own test covers it
	drop    func()             // what is there goes away
}

func (rt *ownedRuntime) executor() *Executor { return sharedExecutor(rt.backend) }

func sharedExecutor(b Backend) *Executor {
	return New(WithBackend(b), WithCredentialSource(mockCredSource(time.Hour)),
		WithBlastRadiusPolicy(BlastRadiusPolicy{MaxApplyDestructive: 1, AllowDestroy: true}))
}

// ownedOps are the four things an organization can ask for a definition.
func ownedOps(e *Executor, d Desired) map[string]error {
	ctx := context.Background()
	_, plan := e.Plan(ctx, d)
	_, apply := e.Apply(ctx, d)
	_, verify := e.Verify(ctx, d)
	_, retire := e.Retire(ctx, d)
	return map[string]error{"plan": plan, "apply": apply, "verify": verify, "retire": retire}
}

func forEachOwnedRuntime(t *testing.T, test func(t *testing.T, name string, rt *ownedRuntime)) {
	for name, start := range map[string]func(*testing.T) *ownedRuntime{
		"k8s": ownedKube, "crossplane": ownedCrossplane, "nomad": ownedNomad, "gitops": ownedGitOps, "docker": ownedDocker,
	} {
		t.Run(name, func(t *testing.T) {
			rt := start(t)
			rt.want.Tenant, rt.want.SubjectRef, rt.want.Image = "org-a", "support-bot", "agent:1"
			test(t, name, rt)
		})
	}
}

func mustApply(t *testing.T, e *Executor, d Desired) {
	t.Helper()
	if _, err := e.Apply(context.Background(), d); err != nil {
		t.Fatalf("apply: %v", err)
	}
}

// A new workload says whose it is, and its organization works with it as before.
func TestOwnerIsWrittenAndServed(t *testing.T) {
	forEachOwnedRuntime(t, func(t *testing.T, _ string, rt *ownedRuntime) {
		ctx := context.Background()
		e := rt.executor()
		mustApply(t, e, rt.want)
		if rt.owner() != "org-a" {
			t.Fatalf("owner = %q, want org-a, in %s", rt.owner(), rt.state())
		}
		before := rt.state()
		if diff, err := e.Plan(ctx, rt.want); err != nil || !diff.Empty() {
			t.Fatalf("plan of what is applied = %+v, %v, want nothing to change", diff, err)
		}
		mustApply(t, e, rt.want)
		if rt.state() != before {
			t.Fatalf("an apply of what is applied changed it:\n%s\nwas\n%s", rt.state(), before)
		}
		if _, err := e.Verify(ctx, rt.want); err != nil {
			t.Fatalf("verify: %v", err)
		}
		next := rt.want
		next.Image = "agent:2"
		mustApply(t, e, next)
		if rt.owner() != "org-a" || !strings.Contains(rt.state(), "agent:2") {
			t.Fatalf("the change did not arrive: %s", rt.state())
		}
		if _, err := e.Retire(ctx, next); err != nil {
			t.Fatalf("retire: %v", err)
		}
		if rt.state() != "" {
			t.Fatalf("the retire left %s", rt.state())
		}
	})
}

// Another organization's workload is not planned, changed, read or retired, not even by a
// definition that was applied before, and the refusal does not say whose it is.
func TestAnotherOrganizationsWorkloadIsRefused(t *testing.T) {
	forEachOwnedRuntime(t, func(t *testing.T, _ string, rt *ownedRuntime) {
		e := rt.executor()
		mustApply(t, e, rt.want)
		before := rt.state()
		for _, applied := range []bool{false, true} {
			for _, image := range []string{"agent:1", "agent:2"} {
				theirs := rt.want
				theirs.Tenant, theirs.Image, theirs.AppliedBefore = "org-b", image, applied
				for op, err := range ownedOps(e, theirs) {
					if !errors.Is(err, ErrNotOwned) || strings.Contains(err.Error(), "org-a") {
						t.Errorf("%s of %s, applied before %v: err = %v, want a refusal that does not name the owner", op, image, applied, err)
					}
				}
			}
		}
		if rt.state() != before {
			t.Fatalf("another organization changed it:\n%s\nwas\n%s", rt.state(), before)
		}
	})
}

// A workload that does not say whose it is belongs only to the organization that applied it
// before. The owner alone is no change: it is written with the next one.
func TestWorkloadWithoutAnOwner(t *testing.T) {
	forEachOwnedRuntime(t, func(t *testing.T, name string, rt *ownedRuntime) {
		ctx := context.Background()
		e := rt.executor()
		mustApply(t, e, rt.want)
		rt.give("")
		before := rt.state()
		if rt.owner() != "" {
			t.Fatalf("owner = %q, want none", rt.owner())
		}

		for _, image := range []string{"agent:1", "agent:2"} {
			fresh := rt.want
			fresh.Image = image
			for op, err := range ownedOps(e, fresh) {
				if !errors.Is(err, ErrNotOwned) {
					t.Errorf("%s of %s, never applied: err = %v, want it refused", op, image, err)
				} else if name != "docker" && !strings.Contains(err.Error(), "set "+ownerMark+" to org-a on it") {
					t.Errorf("%s of %s: %v, want it to say how to take it over", op, image, err)
				}
			}
		}
		if rt.state() != before {
			t.Fatalf("a refused definition changed it:\n%s\nwas\n%s", rt.state(), before)
		}

		mine := rt.want
		mine.AppliedBefore = true
		if diff, err := e.Plan(ctx, mine); err != nil || !diff.Empty() {
			t.Fatalf("plan = %+v, %v, want a missing owner to be no change", diff, err)
		}
		mustApply(t, e, mine)
		if _, err := e.Verify(ctx, mine); err != nil {
			t.Fatalf("verify: %v", err)
		}
		if rt.state() != before {
			t.Fatalf("an apply that changes nothing wrote something:\n%s\nwas\n%s", rt.state(), before)
		}

		mine.Image = "agent:2"
		mustApply(t, e, mine)
		if rt.owner() != "org-a" {
			t.Fatalf("owner after the next change = %q, want org-a", rt.owner())
		}
		rt.give("")
		if _, err := e.Retire(ctx, mine); err != nil || rt.state() != "" {
			t.Fatalf("retire = %v and left %q, want it gone", err, rt.state())
		}
	})
}

// Without an organization nothing can say whose a workload is, so nothing is done.
func TestRequestWithoutAnOrganizationIsRefused(t *testing.T) {
	forEachOwnedRuntime(t, func(t *testing.T, _ string, rt *ownedRuntime) {
		rt.want.Tenant, rt.want.AppliedBefore = " ", true
		for op, err := range ownedOps(rt.executor(), rt.want) {
			if err == nil || !strings.Contains(err.Error(), "names no organization") {
				t.Errorf("%s: err = %v, want a refusal", op, err)
			}
		}
		if rt.state() != "" {
			t.Fatalf("a request of nobody made %s", rt.state())
		}
	})
}

// meetingBackend holds a plan back until another one was made too, or it is clear that none will.
type meetingBackend struct {
	Backend
	planned chan struct{}
}

func (m meetingBackend) Plan(ctx context.Context, d Desired, cred Credential) (Plan, error) {
	p, err := m.Backend.Plan(ctx, d, cred)
	if err == nil {
		select {
		case m.planned <- struct{}{}:
		case <-m.planned:
		case <-time.After(200 * time.Millisecond):
		}
	}
	return p, err
}

// Two organizations that take one free name at the same moment do not both get it.
func TestTwoFirstAppliesAtOnce(t *testing.T) {
	forEachOwnedRuntime(t, func(t *testing.T, _ string, rt *ownedRuntime) {
		e := sharedExecutor(meetingBackend{rt.backend, make(chan struct{})})
		orgs := []string{"org-a", "org-b"}
		errs := make([]error, len(orgs))
		var wg sync.WaitGroup
		for i, org := range orgs {
			wg.Go(func() {
				d := rt.want
				d.Tenant = org
				_, errs[i] = e.Apply(context.Background(), d)
			})
		}
		wg.Wait()
		won := 0
		if errs[0] != nil {
			won = 1
		}
		if errs[won] != nil || !errors.Is(errs[1-won], ErrNotOwned) {
			t.Fatalf("errors = %v, want one apply and one refusal", errs)
		}
		if rt.owner() != orgs[won] {
			t.Fatalf("owner = %q, but the apply of %s succeeded", rt.owner(), orgs[won])
		}
	})
}

// A turn that does not come in time ends with the caller's deadline, and leaves the turn free.
func TestTurnWaitsForAsLongAsTheCallerDoes(t *testing.T) {
	var turns turns
	done, err := turns.take(context.Background(), "k8s/support-bot")
	if err != nil {
		t.Fatal(err)
	}
	other, err := turns.take(context.Background(), "k8s/other-bot")
	if err != nil {
		t.Fatalf("another workload waits: %v", err)
	}
	other()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := turns.take(ctx, "k8s/support-bot"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want the caller's deadline", err)
	}
	done()
	again, err := turns.take(context.Background(), "k8s/support-bot")
	if err != nil {
		t.Fatal(err)
	}
	again()
	if len(turns.busy) != 0 {
		t.Fatalf("turns left behind: %v", turns.busy)
	}
}

// Somebody else writes to a cluster too. What was planned is applied only to the object that
// was looked at.
func TestObjectReplacedSinceThePlan(t *testing.T) {
	forEachOwnedRuntime(t, func(t *testing.T, name string, rt *ownedRuntime) {
		if rt.replace == nil {
			return // only this process writes there
		}
		ctx := context.Background()
		mustApply(t, rt.executor(), rt.want)
		next := rt.want
		next.Image = "agent:2"
		change, err := rt.backend.Plan(ctx, next, mockCred())
		if err != nil {
			t.Fatal(err)
		}
		retire, err := rt.backend.DestroyPlan(ctx, rt.want, mockCred())
		if err != nil {
			t.Fatal(err)
		}

		rt.replace()
		before := rt.state()
		if _, err := rt.backend.Apply(ctx, change, mockCred()); err == nil {
			t.Error("the change was applied to an object that took the name since")
		}
		if name != "nomad" { // Nomad deregisters a job by its name only
			if _, err := rt.backend.Apply(ctx, retire, mockCred()); err == nil {
				t.Error("the retire removed an object that took the name since")
			}
		}
		if rt.state() != before {
			t.Fatalf("the other object changed:\n%s\nwas\n%s", rt.state(), before)
		}

		rt.drop()
		if _, err := rt.backend.Apply(ctx, change, mockCred()); err == nil || rt.state() != "" {
			t.Fatalf("err = %v and %q is there, want no new object from the plan of a change", err, rt.state())
		}
	})
}

// A workload the plan did not find is not taken over either when it appears before the apply.
func TestNomadJobAppearsAfterThePlan(t *testing.T) {
	ctx := context.Background()
	rt := ownedNomad(t)
	rt.want.Image = "agent:1"
	stale, err := rt.backend.Plan(ctx, rt.want, mockCred())
	if err != nil {
		t.Fatal(err)
	}
	theirs := rt.want
	theirs.Tenant = "org-b"
	mustApply(t, rt.executor(), theirs)
	before := rt.state()
	if _, err := rt.backend.Apply(ctx, stale, mockCred()); err == nil || !strings.Contains(err.Error(), "changed since the plan") {
		t.Fatalf("err = %v, want the register refused", err)
	}
	if rt.state() != before {
		t.Fatalf("the other job changed: %s, was %s", rt.state(), before)
	}
}

// --- Kubernetes and Crossplane -----------------------------------------------------

// objectAPI is a Kubernetes API server with one object. It keeps the server's rules for a uid:
// an apply that names one is refused when no object is there (409) or another one is (422), and
// so is a delete whose precondition names another one (409).
type objectAPI struct {
	mu     sync.Mutex
	object map[string]any
	uids   int
}

func objectPart(object map[string]any, key string) map[string]any {
	part, _ := object[key].(map[string]any)
	return part
}

func (a *objectAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var sent map[string]any
	if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
		if err := json.Unmarshal(raw, &sent); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
	}
	live := objectPart(a.object, "metadata")
	code := http.StatusOK
	switch r.Method {
	case http.MethodGet:
		if a.object == nil {
			code = http.StatusNotFound
		}
	case http.MethodPatch:
		meta := objectPart(sent, "metadata")
		switch uid := meta["uid"]; {
		case uid != nil && a.object == nil:
			code = http.StatusConflict
		case uid != nil && uid != live["uid"]:
			code = http.StatusUnprocessableEntity
		case a.object == nil:
			a.uids++
			meta["uid"] = fmt.Sprint("uid-", a.uids)
			a.object = sent
		default:
			labels := map[string]any{}
			maps.Copy(labels, objectPart(live, "labels"))
			maps.Copy(labels, objectPart(meta, "labels"))
			meta["uid"], meta["labels"] = live["uid"], labels
			a.object = sent
		}
	case http.MethodDelete:
		uid := objectPart(sent, "preconditions")["uid"]
		switch {
		case a.object == nil:
			code = http.StatusNotFound
		case uid != nil && uid != live["uid"]:
			code = http.StatusConflict
		default:
			a.object = nil
		}
	default:
		code = http.StatusMethodNotAllowed
	}
	nomadWriteJSON(w, code, a.object)
}

func (a *objectAPI) owned(b Backend, want Desired) *ownedRuntime {
	labels := func() map[string]any { return objectPart(objectPart(a.object, "metadata"), "labels") }
	give := func(owner string) {
		delete(labels(), ownerMark)
		if owner != "" {
			labels()[ownerMark] = owner
		}
	}
	return &ownedRuntime{
		backend: b, want: want, give: give,
		state: func() string {
			if a.object == nil {
				return ""
			}
			raw, _ := json.Marshal(a.object)
			return string(raw)
		},
		owner: func() string { owner, _ := labels()[ownerMark].(string); return owner },
		replace: func() {
			a.uids++
			objectPart(a.object, "metadata")["uid"] = fmt.Sprint("uid-", a.uids)
			give("org-b")
		},
		drop: func() { a.object = nil },
	}
}

func ownedKube(t *testing.T) *ownedRuntime {
	api := &objectAPI{}
	srv := httptest.NewTLSServer(api)
	t.Cleanup(srv.Close)
	kb, d := newKubeFor(t, srv)
	return api.owned(kb, d)
}

func ownedCrossplane(t *testing.T) *ownedRuntime {
	api := &objectAPI{}
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	cb, d := newCrossplaneFor(t, srv)
	return api.owned(cb, d)
}

// --- Nomad --------------------------------------------------------------------------

// jobAPI is a Nomad server with one job. It keeps Nomad's rule for EnforceIndex: a job is
// registered only while its index is the one that was sent, 0 while there is none.
type jobAPI struct {
	mu    sync.Mutex
	job   map[string]any // as it was registered
	index uint64
}

func (a *jobAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var sent struct {
		Job            map[string]any
		EnforceIndex   bool
		JobModifyIndex uint64
	}
	if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
		if err := json.Unmarshal(raw, &sent); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
	}
	var current uint64
	if a.job != nil {
		current = a.index
	}
	switch {
	case r.Method == http.MethodGet && a.job == nil:
		w.WriteHeader(http.StatusNotFound)
	case r.Method == http.MethodGet:
		live := maps.Clone(a.job)
		live["Status"], live["JobModifyIndex"] = "running", a.index
		nomadWriteJSON(w, http.StatusOK, live)
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/plan"):
		change := "Edited"
		if a.job == nil {
			change = "Added"
		} else if reflect.DeepEqual(a.job, sent.Job) {
			change = "None"
		}
		nomadWriteJSON(w, http.StatusOK, map[string]any{"Diff": map[string]any{"Type": change}, "JobModifyIndex": current})
	case r.Method == http.MethodPost && sent.EnforceIndex && sent.JobModifyIndex != current:
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = fmt.Fprintf(w, "Enforcing job modify index %d: job exists with conflicting job modify index: %d", sent.JobModifyIndex, current)
	case r.Method == http.MethodPost:
		a.index++
		a.job = sent.Job
		nomadWriteJSON(w, http.StatusOK, map[string]any{"EvalID": "e1"})
	case r.Method == http.MethodDelete:
		a.job = nil
		nomadWriteJSON(w, http.StatusOK, map[string]any{"EvalID": "e2"})
	}
}

func ownedNomad(t *testing.T) *ownedRuntime {
	api := &jobAPI{index: 6}
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	give := func(owner string) {
		api.index++
		delete(api.job, "Meta")
		if owner != "" {
			api.job["Meta"] = map[string]any{ownerMark: owner}
		}
	}
	return &ownedRuntime{
		backend: nomadTestBackend(t, srv), want: nomadDesired(), give: give,
		state: func() string {
			if api.job == nil {
				return ""
			}
			raw, _ := json.Marshal(api.job)
			return fmt.Sprint(api.index, " ", string(raw))
		},
		owner:   func() string { owner, _ := objectPart(api.job, "Meta")[ownerMark].(string); return owner },
		replace: func() { give("org-b") },
		drop:    func() { api.job = nil },
	}
}

// --- GitOps and Docker --------------------------------------------------------------

func ownedGitOps(t *testing.T) *ownedRuntime {
	gb, d, _ := gitopsNewBackend(t, &gitopsFakeRunner{})
	rt := &ownedRuntime{backend: gb, want: d}
	rt.state = func() string {
		raw, err := os.ReadFile(gb.gitopsAbsPath(rt.want))
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return string(raw)
	}
	rt.owner = func() string {
		_, after, _ := strings.Cut(rt.state(), "\n    "+ownerMark+": ")
		line, _, _ := strings.Cut(after, "\n")
		return strings.Trim(line, `"`)
	}
	rt.give = func(owner string) {
		var kept []string
		for line := range strings.Lines(rt.state()) {
			if !strings.Contains(line, ownerMark) {
				kept = append(kept, line)
			} else if owner != "" {
				kept = append(kept, "    "+ownerMark+": "+owner+"\n")
			}
		}
		if err := os.WriteFile(gb.gitopsAbsPath(rt.want), []byte(strings.Join(kept, "")), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return rt
}

// The replaced container is covered by TestDockerSharedBackendTenantOwnership.
func ownedDocker(t *testing.T) *ownedRuntime {
	daemon := newDockerFakeDaemon(t)
	labels := func() map[string]string { return daemon.containers["/support-bot"].labels }
	return &ownedRuntime{
		backend: dockerTestBackend(daemon), want: desired("docker"),
		state: func() string {
			if len(daemon.containers) == 0 {
				return ""
			}
			return fmt.Sprintf("%+v", daemon.containers)
		},
		owner: func() string { return labels()[dockerTenantLabel] },
		give: func(owner string) {
			delete(labels(), dockerTenantLabel)
			if owner != "" {
				labels()[dockerTenantLabel] = owner
			}
		},
	}
}

// A definition's own words cannot pass for the owner of its manifest.
func TestGitOpsOwnerIsReadFromTheLabel(t *testing.T) {
	gb, d, _ := gitopsNewBackend(t, &gitopsFakeRunner{})
	d.Tenant = ""
	d.Command = "serve\n    " + ownerMark + ": org-b"
	d.EnvRefs = []SecretBinding{{Name: ownerMark, SecretRef: "k8s:" + ownerMark + ": org-b/x"}}
	d.SubjectKind = "agent\n    " + ownerMark + ": org-b"
	d.Resources = map[string]string{ownerMark: "org-b"}
	if owner := gitopsOwner(gb.gitopsRenderManifest(d)); owner != "" {
		t.Errorf("owner = %q, want none in a manifest that names none", owner)
	}
	d.Tenant = "org-a"
	if owner := gitopsOwner(gb.gitopsRenderManifest(d)); owner != "org-a" {
		t.Errorf("owner = %q, want org-a", owner)
	}
	for text, want := range map[string]string{
		"    " + ownerMark + ": org-a\n":               "org-a",
		"    '" + ownerMark + "': 'org-a'  # ours\r\n": "org-a",
		"    \"" + ownerMark + "\" : \"org-a\"\n":      "org-a",
		"    # " + ownerMark + ": org-a\n":             "",
		"    " + ownerMark + "-unit: org-a\n":          "",
	} {
		if got := gitopsOwner(text); got != want {
			t.Errorf("gitopsOwner(%q) = %q, want %q", text, got, want)
		}
	}
}

// --- OpenTofu and Terraform ----------------------------------------------------------

// fakeWorkspaces is a WorkspaceRegister in memory.
type fakeWorkspaces struct {
	mu     sync.Mutex
	owners map[string]string
	fail   error
}

func (f *fakeWorkspaces) Owner(_ context.Context, workspace string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.owners[workspace], f.fail
}

func (f *fakeWorkspaces) Move(_ context.Context, workspace, from, to string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return f.fail
	}
	if f.owners[workspace] != from {
		return ErrNotOwned
	}
	if f.owners == nil {
		f.owners = map[string]string{}
	}
	if f.owners[workspace] = to; to == "" {
		delete(f.owners, workspace)
	}
	return nil
}

const (
	tofuCreates = `"resource_changes":[{"address":"docker_container.bot","type":"docker_container","change":{"actions":["create"]}}]`
	tofuDeletes = `"resource_changes":[{"address":"docker_container.bot","type":"docker_container","change":{"actions":["delete"]}}]`
	tofuManages = `"prior_state":{"format_version":"1.0","values":{"root_module":{"resources":[{"address":"docker_container.old","mode":"managed"}]}}}`
	tofuNested  = `"prior_state":{"values":{"root_module":{"child_modules":[{"child_modules":[{"resources":[{"mode":"data"},{"mode":"managed"}]}]}]}}}`
	tofuReads   = `"prior_state":{"values":{"root_module":{"resources":[{"mode":"data"}],"child_modules":[{"resources":[{"mode":"data"}]}]}}}`
)

// tofuShared is one workspace every organization can name, and the register behind it.
func tofuShared(t *testing.T, fr *fakeRunner) (*TofuBackend, *fakeWorkspaces, func(org string) Desired, string) {
	t.Helper()
	tb, d := newTofuFor(t, tofuWorkspace(t, "s3"), fr)
	dir, err := tb.workdir(d)
	if err != nil {
		t.Fatal(err)
	}
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		t.Fatal(err)
	}
	register := &fakeWorkspaces{owners: map[string]string{}}
	tb.cfg.Workspaces = register
	return tb, register, func(org string) Desired {
		d := d
		d.Tenant = org
		return d
	}, dir
}

func (f *fakeRunner) ran(sub string) (n int) {
	for _, call := range f.calls {
		if call[1] == sub {
			n++
		}
	}
	return n
}

// The first apply takes the workspace, before anything is created in it. It stays taken when
// that apply fails, and is free again once everything in it is destroyed.
func TestTofuWorkspaceIsTakenAndGivenBack(t *testing.T) {
	ctx := context.Background()
	fr := &fakeRunner{planExit: 2, destroyExit: 2, applyExit: 1, showJSON: "{" + tofuCreates + "}"}
	tb, register, of, dir := tofuShared(t, fr)
	e := sharedExecutor(tb)

	if _, err := e.Plan(ctx, of("org-a")); err != nil || len(register.owners) != 0 {
		t.Fatalf("plan = %v and owners %v, want a plan that takes nothing", err, register.owners)
	}
	if rs, err := e.Verify(ctx, of("org-a")); err != nil || rs.Observable {
		t.Fatalf("verify before the first apply = %+v, %v, want an honest gap", rs, err)
	}
	if _, err := e.Apply(ctx, of("org-a")); err == nil || register.owners[dir] != "org-a" {
		t.Fatalf("failed apply = %v and owners %v, want the workspace taken: something may be in it", err, register.owners)
	}

	calls := len(fr.calls)
	theirs := of("org-b")
	theirs.AppliedBefore = true
	for op, err := range ownedOps(e, theirs) {
		if !errors.Is(err, ErrNotOwned) || strings.Contains(err.Error(), "org-a") {
			t.Errorf("%s of another organization: err = %v, want a refusal that does not name the owner", op, err)
		}
	}
	if len(fr.calls) != calls {
		t.Errorf("a refused request ran tofu: %v", fr.calls[calls:])
	}

	fr.applyExit, fr.showJSON = 0, "{"+tofuManages+","+tofuCreates+"}"
	mustApply(t, e, of("org-a"))
	if rs, err := e.Verify(ctx, of("org-a")); err != nil || !rs.InSync {
		t.Fatalf("verify = %+v, %v, want in sync", rs, err)
	}

	fr.applyExit, fr.showJSON = 1, "{"+tofuManages+","+tofuDeletes+"}"
	if _, err := e.Retire(ctx, of("org-a")); err == nil || register.owners[dir] != "org-a" {
		t.Fatalf("failed retire = %v and owners %v, want the workspace kept", err, register.owners)
	}
	fr.applyExit = 0
	if _, err := e.Retire(ctx, of("org-a")); err != nil || len(register.owners) != 0 {
		t.Fatalf("retire = %v and owners %v, want the workspace free", err, register.owners)
	}
	fr.showJSON = "{" + tofuCreates + "}"
	mustApply(t, e, of("org-b"))
	if register.owners[dir] != "org-b" {
		t.Fatalf("owners = %v, want org-b in the free workspace", register.owners)
	}

	// An apply that failed before it created anything leaves nothing to destroy.
	fr.destroyExit, fr.showJSON = 0, "{}"
	if _, err := e.Retire(ctx, of("org-b")); err != nil || len(register.owners) != 0 {
		t.Fatalf("retire of an empty workspace = %v and owners %v, want it free", err, register.owners)
	}
}

// A workspace that manages something and has no recorded owner is taken only by the
// organization that applied it before.
func TestTofuWorkspaceWithoutAnOwner(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		prior string
		free  bool
	}{
		"manages a resource":           {prior: tofuManages},
		"manages one in a module":      {prior: tofuNested},
		"only reads data":              {prior: tofuReads, free: true},
		"is empty":                     {prior: `"format_version":"1.2"`, free: true},
		"is empty and says it with {}": {prior: `"prior_state":{}`, free: true},
	} {
		for _, exit := range []int{0, 2} {
			t.Run(fmt.Sprintf("%s, exit %d", name, exit), func(t *testing.T) {
				fr := &fakeRunner{planExit: exit, destroyExit: exit, showJSON: "{" + tc.prior + "," + tofuCreates + "}"}
				tb, register, of, dir := tofuShared(t, fr)
				e := sharedExecutor(tb)
				_, plan := e.Plan(ctx, of("org-a"))
				_, retire := e.Retire(ctx, of("org-a"))
				_, apply := e.Apply(ctx, of("org-a"))
				for op, err := range map[string]error{"plan": plan, "retire": retire, "apply": apply} {
					if tc.free && err != nil || !tc.free && !errors.Is(err, ErrNotOwned) {
						t.Errorf("%s: err = %v, free = %v", op, err, tc.free)
					}
				}
				if tc.free {
					return
				}
				if fr.ran("apply") != 0 || len(register.owners) != 0 {
					t.Fatalf("a refused definition ran apply %d times and left owners %v", fr.ran("apply"), register.owners)
				}

				mine := of("org-a")
				mine.AppliedBefore = true
				mustApply(t, e, mine)
				if want := map[int]string{0: "", 2: "org-a"}[exit]; register.owners[dir] != want {
					t.Fatalf("owner = %q, want %q: it is recorded with the next change", register.owners[dir], want)
				}
				if rs, err := e.Verify(ctx, mine); err != nil || !rs.Observable {
					t.Fatalf("verify = %+v, %v, want it read", rs, err)
				}
			})
		}
	}
}

// The operator's list says who may use the workspaces, and one name alone gives them away.
func TestTofuWorkspacesOfListedOrganizations(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		list   []string
		owner  string // recorded before
		prior  string
		want   error
		record string
	}{
		"not listed":                              {list: []string{"org-b"}, prior: `"format_version":"1.2"`, want: ErrNotOwned},
		"not listed, recorded":                    {list: []string{"org-b"}, owner: "org-a", prior: tofuManages, want: ErrNotOwned, record: "org-a"},
		"alone":                                   {list: []string{"org-a"}, prior: tofuManages, record: "org-a"},
		"alone, recorded for one not listed":      {list: []string{"org-a"}, owner: "org-x", prior: tofuManages, record: "org-a"},
		"one of two":                              {list: []string{"org-a", "org-b"}, prior: tofuManages, want: ErrNotOwned},
		"one of two, empty":                       {list: []string{"org-a", "org-b"}, prior: `"format_version":"1.2"`, record: "org-a"},
		"one of two, recorded for the other":      {list: []string{"org-a", "org-b"}, owner: "org-b", prior: tofuManages, want: ErrNotOwned, record: "org-b"},
		"one of two, recorded for one not listed": {list: []string{"org-a", "org-b"}, owner: "org-x", prior: tofuManages, want: ErrNotOwned, record: "org-x"},
	} {
		t.Run(name, func(t *testing.T) {
			fr := &fakeRunner{planExit: 2, showJSON: "{" + tc.prior + "," + tofuCreates + "}"}
			tb, register, of, dir := tofuShared(t, fr)
			tb.cfg.Organizations = tc.list
			if tc.owner != "" {
				register.owners[dir] = tc.owner
			}
			_, err := sharedExecutor(tb).Apply(ctx, of("org-a"))
			if !errors.Is(err, tc.want) || register.owners[dir] != tc.record {
				t.Fatalf("err = %v and owner %q, want %v and %q", err, register.owners[dir], tc.want, tc.record)
			}
			if applied := fr.ran("apply") == 1; applied != (tc.want == nil) {
				t.Fatalf("tofu apply ran %d times", fr.ran("apply"))
			}
		})
	}
}

// Two organizations that planned one free workspace do not both apply there.
func TestTofuTwoFirstAppliesAtOnce(t *testing.T) {
	ctx := context.Background()
	fr := &fakeRunner{planExit: 2, showJSON: "{" + tofuCreates + "}"}
	tb, register, of, dir := tofuShared(t, fr)
	first, err := tb.Plan(ctx, of("org-a"), mockCred())
	if err != nil {
		t.Fatal(err)
	}
	defer first.Cleanup()
	second, err := tb.Plan(ctx, of("org-b"), mockCred())
	if err != nil {
		t.Fatal(err)
	}
	defer second.Cleanup()
	if _, err := tb.Apply(ctx, first, mockCred()); err != nil {
		t.Fatal(err)
	}
	if _, err := tb.Apply(ctx, second, mockCred()); !errors.Is(err, ErrNotOwned) {
		t.Fatalf("err = %v, want the second refused", err)
	}
	if fr.ran("apply") != 1 || register.owners[dir] != "org-a" {
		t.Fatalf("tofu apply ran %d times, owners %v", fr.ran("apply"), register.owners)
	}
}

// One directory is one workspace under every name it has, and only those under the root count.
func TestTofuWorkspaceNames(t *testing.T) {
	ctx := context.Background()
	fr := &fakeRunner{planExit: 2, showJSON: "{" + tofuCreates + "}"}
	tb, _, of, dir := tofuShared(t, fr)
	e := sharedExecutor(tb)
	mustApply(t, e, of("org-a"))
	alias := filepath.Join(tb.cfg.WorkdirRoot, "alias")
	if err := os.Symlink(dir, alias); err != nil {
		t.Fatal(err)
	}
	theirs := of("org-b")
	theirs.Target = "tofu.workspace/alias"
	if _, err := e.Apply(ctx, theirs); !errors.Is(err, ErrNotOwned) {
		t.Errorf("apply through a link: err = %v, want it refused", err)
	}
	calls := len(fr.calls)
	for _, target := range []string{"tofu.workspace/..", "tofu.workspace/a/.."} {
		theirs.Target = target
		for op, err := range ownedOps(e, theirs) {
			if err == nil || !strings.Contains(err.Error(), "outside the workspace root") {
				t.Errorf("%s of %s: err = %v, want it refused", op, target, err)
			}
		}
	}
	if len(fr.calls) != calls {
		t.Errorf("a refused target ran tofu: %v", fr.calls[calls:])
	}
}

// Nothing runs in a workspace while nobody can say whose it is.
func TestTofuWithoutItsRegisterIsRefused(t *testing.T) {
	broken := errors.New("the store is closed")
	for name, register := range map[string]WorkspaceRegister{"none": nil, "broken": &fakeWorkspaces{fail: broken}} {
		t.Run(name, func(t *testing.T) {
			fr := &fakeRunner{planExit: 2, destroyExit: 2, showJSON: "{" + tofuCreates + "}"}
			tb, _, of, _ := tofuShared(t, fr)
			tb.cfg.Workspaces = register
			mine := of("org-a")
			mine.AppliedBefore = true
			for op, err := range ownedOps(sharedExecutor(tb), mine) {
				if err == nil || errors.Is(err, ErrNotOwned) || register != nil && !errors.Is(err, broken) {
					t.Errorf("%s: err = %v, want it to fail", op, err)
				}
			}
			if len(fr.calls) != 0 {
				t.Errorf("tofu ran: %v", fr.calls)
			}
		})
	}
}
