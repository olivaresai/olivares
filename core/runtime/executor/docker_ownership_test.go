// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package executor

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// dockerRaisedExecutor is the operator's shared backend where an apply may replace.
func dockerRaisedExecutor(b *DockerBackend) *Executor {
	return New(WithBackend(b), WithCredentialSource(mockCredSource(time.Hour)),
		WithBlastRadiusPolicy(BlastRadiusPolicy{MaxApplyDestructive: 1, AllowDestroy: true}))
}

func dockerOnlyReads(t *testing.T, d *dockerFakeDaemon) {
	t.Helper()
	for _, req := range d.reqs {
		if !strings.HasPrefix(req, "GET ") {
			t.Fatalf("a refused change reached the daemon: %s", req)
		}
	}
}

// A container somebody else created keeps running whatever a deployment of the same name asks.
func TestDockerLeavesAForeignContainerAlone(t *testing.T) {
	ctx := context.Background()
	want := dockerDesired("postgres", "postgres:17")
	for _, tc := range []struct {
		name    string
		image   string
		running bool
		act     func(*Executor) error
	}{
		{"retire", "postgres:17", true, func(e *Executor) error { _, err := e.Retire(ctx, want); return err }},
		{"replace", "postgres:16", true, func(e *Executor) error { _, err := e.Apply(ctx, want); return err }},
		{"start", "postgres:17", false, func(e *Executor) error { _, err := e.Apply(ctx, want); return err }},
		{"plan a replace", "postgres:16", true, func(e *Executor) error { _, err := e.Plan(ctx, want); return err }},
		{"plan a compute update", "postgres:17", true, func(e *Executor) error {
			withCompute := want
			withCompute.Resources = map[string]string{"cpu": "500m", "mem": "256Mi"}
			_, err := e.Plan(ctx, withCompute)
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newDockerFakeDaemon(t)
			d.seedForeign("postgres", tc.image, tc.running)
			before := d.containers["/postgres"]
			err := tc.act(dockerRaisedExecutor(dockerTestBackend(d)))
			if !errors.Is(err, errDockerForeign) || !strings.Contains(err.Error(), `"postgres"`) {
				t.Fatalf("err = %v, want a refusal that names the container", err)
			}
			if after := d.containers["/postgres"]; after.id != before.id || after.running != before.running {
				t.Fatalf("the foreign container changed: %+v, was %+v", after, before)
			}
			dockerOnlyReads(t, d)
		})
	}

	t.Run("appears after the plan", func(t *testing.T) {
		d := newDockerFakeDaemon(t)
		b := dockerTestBackend(d)
		p, err := b.Plan(ctx, want, mockCred())
		if err != nil {
			t.Fatal(err)
		}
		d.seedForeign("postgres", "postgres:17", false)
		if _, err := b.Apply(ctx, p, mockCred()); !errors.Is(err, errDockerForeign) {
			t.Fatalf("apply err = %v, want the foreign container refused", err)
		}
		if _, err := b.Rollback(ctx, p, mockCred()); !errors.Is(err, errDockerForeign) {
			t.Fatalf("rollback err = %v, want the foreign container refused", err)
		}
		dockerOnlyReads(t, d)
	})

	t.Run("already as desired", func(t *testing.T) {
		d := newDockerFakeDaemon(t)
		d.seedForeign("postgres", "postgres:17", true)
		b := dockerTestBackend(d)
		if _, err := b.Plan(ctx, want, mockCred()); !errors.Is(err, errDockerForeign) {
			t.Fatalf("plan of a definition that was never applied: err = %v, want a refusal", err)
		}
		if _, err := b.Observe(ctx, want, mockCred()); !errors.Is(err, errDockerForeign) {
			t.Fatalf("verify of a definition that was never applied: err = %v, want a refusal", err)
		}
		applied := want
		applied.AppliedBefore = true
		if p, err := b.Plan(ctx, applied, mockCred()); err != nil || !p.Diff.Empty() {
			t.Fatalf("a plan that changes nothing must stay empty, got %+v err %v", p.Diff, err)
		}
		if rs, err := b.Observe(ctx, applied, mockCred()); err != nil || !rs.InSync {
			t.Fatalf("reading it must keep working, got %+v err %v", rs, err)
		}
		dockerOnlyReads(t, d)
	})
}

// The operator's shared backend keeps two tenants that use one name apart.
func TestDockerSharedBackendTenantOwnership(t *testing.T) {
	ctx := context.Background()
	d := newDockerFakeDaemon(t)
	b := dockerTestBackend(d)
	e := dockerRaisedExecutor(b)
	mine := dockerDesired("support-bot", "agent:1")
	mine.Tenant = "tenant-a"
	theirs := mine
	theirs.Tenant, theirs.Image = "tenant-b", "agent:2"

	stale, err := b.Plan(ctx, theirs, mockCred())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Apply(ctx, mine); err != nil {
		t.Fatal(err)
	}
	rec := d.containers["/support-bot"]
	if rec.labels[dockerTenantLabel] != "tenant-a" {
		t.Fatalf("labels = %v, want the tenant written", rec.labels)
	}

	d.reqs = nil
	for name, act := range map[string]func() error{
		"plan":             func() error { _, err := e.Plan(ctx, theirs); return err },
		"apply":            func() error { _, err := e.Apply(ctx, theirs); return err },
		"verify":           func() error { _, err := e.Verify(ctx, theirs); return err },
		"retire":           func() error { _, err := e.Retire(ctx, theirs); return err },
		"apply saved plan": func() error { _, err := b.Apply(ctx, stale, mockCred()); return err },
	} {
		if err := act(); !errors.Is(err, errDockerOwnership) {
			t.Errorf("%s of another tenant's container: err = %v, want it refused", name, err)
		}
	}
	if got := d.containers["/support-bot"]; got.id != rec.id || !got.running {
		t.Fatalf("another tenant changed the container: %+v, was %+v", got, rec)
	}
	dockerOnlyReads(t, d)

	if _, err := e.Retire(ctx, mine); err != nil {
		t.Fatalf("the owner must be able to retire: %v", err)
	}
	if _, ok := d.containers["/support-bot"]; ok {
		t.Fatal("the owner's retire left the container")
	}
}

// New containers carry only the olivares.ai labels, on both kinds of backend.
func TestDockerWritesOnlyTheCurrentLabels(t *testing.T) {
	for name, cfg := range map[string]DockerConfig{"shared": {}, "saved": {Tenant: "t1"}} {
		t.Run(name, func(t *testing.T) {
			d := newDockerFakeDaemon(t)
			b := NewDockerBackend(cfg)
			b.client, b.baseURL = d.srv.Client(), d.srv.URL
			want := dockerDesired("support-bot", "agent:1")
			if _, err := dockerRaisedExecutor(b).Apply(context.Background(), want); err != nil {
				t.Fatal(err)
			}
			labels := dockerCreateBodyOf(t, d).Labels
			if len(labels) != 2 || labels["olivares.ai/spec-hash"] != dockerSpecHash(dockerApplyFor(want)) || labels["olivares.ai/tenant"] != "t1" {
				t.Fatalf("labels = %v, want olivares.ai/spec-hash and olivares.ai/tenant only", labels)
			}
		})
	}
}

// The backend of one tenant does not even read a container that names no tenant.
func TestDockerSavedBackendRefusesAnUnmarkedContainer(t *testing.T) {
	ctx := context.Background()
	d := newDockerFakeDaemon(t)
	b := NewDockerBackend(DockerConfig{Tenant: "t1"})
	b.client, b.baseURL = d.srv.Client(), d.srv.URL
	want := dockerDesired("support-bot", "agent:1")
	name, err := b.dockerName(want)
	if err != nil {
		t.Fatal(err)
	}
	d.seedForeign(name, "agent:1", true)
	e := dockerRaisedExecutor(b)
	for op, act := range map[string]func() error{
		"plan":   func() error { _, err := e.Plan(ctx, want); return err },
		"apply":  func() error { _, err := e.Apply(ctx, want); return err },
		"verify": func() error { _, err := e.Verify(ctx, want); return err },
		"retire": func() error { _, err := e.Retire(ctx, want); return err },
	} {
		if err := act(); !errors.Is(err, errDockerForeign) || !strings.Contains(err.Error(), "remove it on the Docker host yourself and apply again") {
			t.Errorf("%s: err = %v, want a refusal that says what to do", op, err)
		}
	}
	dockerOnlyReads(t, d)
}

// A container of an earlier version carries the same labels under another olivares.*
// domain. It stays its deployment's: read, started, replaced and retired as before, and a
// replacement writes the current labels only. The operator's shared backend wrote no
// tenant label then.
func TestDockerEarlierLabelsMoveToTheCurrentOnes(t *testing.T) {
	ctx := context.Background()
	was := dockerDesired("support-bot", "agent:1")
	was.AppliedBefore = true
	was.Command = "serve"
	was.EnvRefs = []SecretBinding{{Name: "API_KEY", SecretRef: "store:env/A"}}
	command, env, image := was, was, was
	command.Command = "serve --verbose"
	env.EnvRefs = []SecretBinding{{Name: "API_KEY", SecretRef: "store:env/B"}}
	image.Image = "agent:2"

	for route, cfg := range map[string]DockerConfig{"shared": {}, "saved": {Tenant: "t1"}} {
		start := func(t *testing.T, tenant string) (*dockerFakeDaemon, *Executor, string) {
			t.Helper()
			d := newDockerFakeDaemon(t)
			b := NewDockerBackend(cfg)
			b.client, b.baseURL = d.srv.Client(), d.srv.URL
			name, err := b.dockerName(was)
			if err != nil {
				t.Fatal(err)
			}
			d.seedForeign(name, was.Image, true)
			rec := d.containers["/"+name]
			rec.labels = map[string]string{"olivares.legacy/spec-hash": dockerSpecHash(dockerApplyFor(was)), "other.example/tenant": "x"}
			if tenant != "" {
				rec.labels["olivares.legacy/tenant"] = tenant
			}
			d.containers["/"+name] = rec
			return d, dockerRaisedExecutor(b), "/" + name
		}

		t.Run(route+"/unchanged, then retired", func(t *testing.T) {
			d, e, key := start(t, cfg.Tenant)
			if p, err := e.Plan(ctx, was); err != nil || !p.Empty() {
				t.Fatalf("plan = %+v err %v, want nothing to change", p, err)
			}
			if rs, err := e.Verify(ctx, was); err != nil || !rs.InSync {
				t.Fatalf("verify = %+v err %v, want in sync", rs, err)
			}
			dockerOnlyReads(t, d)
			if _, err := e.Retire(ctx, was); err != nil {
				t.Fatal(err)
			}
			if _, ok := d.containers[key]; ok {
				t.Fatal("the retire left the container")
			}
		})

		t.Run(route+"/stopped", func(t *testing.T) {
			d, e, key := start(t, cfg.Tenant)
			rec := d.containers[key]
			rec.running = false
			d.containers[key] = rec
			if _, err := e.Apply(ctx, was); err != nil {
				t.Fatal(err)
			}
			if got := d.containers[key]; got.id != rec.id || !got.running {
				t.Fatalf("container = %+v, want the same one started", got)
			}
		})

		for change, want := range map[string]Desired{"command": command, "environment": env, "image": image} {
			t.Run(route+"/changed "+change, func(t *testing.T) {
				d, e, key := start(t, cfg.Tenant)
				if rs, err := e.Verify(ctx, want); err != nil || rs.InSync {
					t.Fatalf("verify = %+v err %v, want the change seen", rs, err)
				}
				if p, err := e.Plan(ctx, want); err != nil || len(p.Updates) != 1 || p.Updates[0].Action != "replace" {
					t.Fatalf("plan = %+v err %v, want one replace", p, err)
				}
				if _, err := e.Apply(ctx, want); err != nil {
					t.Fatal(err)
				}
				labels := d.containers[key].labels
				if len(labels) != 2 || labels[dockerSpecHashLabel] != dockerSpecHash(dockerApplyFor(want)) || labels[dockerTenantLabel] != "t1" {
					t.Fatalf("labels = %v, want the current ones only", labels)
				}
				if rs, err := e.Verify(ctx, want); err != nil || !rs.InSync {
					t.Fatalf("verify after the apply = %+v err %v, want in sync", rs, err)
				}
			})
		}

		t.Run(route+"/of another tenant", func(t *testing.T) {
			d, e, _ := start(t, "t2")
			for op, act := range map[string]func() error{
				"plan":   func() error { _, err := e.Plan(ctx, image); return err },
				"apply":  func() error { _, err := e.Apply(ctx, image); return err },
				"verify": func() error { _, err := e.Verify(ctx, was); return err },
				"retire": func() error { _, err := e.Retire(ctx, was); return err },
			} {
				if err := act(); !errors.Is(err, errDockerOwnership) {
					t.Errorf("%s: err = %v, want it refused", op, err)
				}
			}
			dockerOnlyReads(t, d)
		})
	}
}

// The current label wins over an earlier one, and a key that only resembles it is not read.
func TestDockerLabel(t *testing.T) {
	for _, tc := range []struct {
		labels map[string]string
		want   string
	}{
		{nil, ""},
		{map[string]string{"olivares.ai/tenant": "a", "olivares.0/tenant": "b"}, "a"},
		{map[string]string{"olivares.legacy/tenant": "b"}, "b"},
		{map[string]string{"olivares.legacy/spec-hash": "b", "tenant": "c", "other.example/tenant": "d", "olivares/tenant": "e", "olivares.legacy/x/tenant": "f"}, ""},
	} {
		if got := dockerLabel(tc.labels, dockerTenantLabel); got != tc.want {
			t.Errorf("dockerLabel(%v) = %q, want %q", tc.labels, got, tc.want)
		}
	}
}

// Nobody can tell what a container without our label runs. When the definition asks for a
// command or an environment, saying that it is already as desired would be a guess: an
// apply reported success and changed nothing.
func TestDockerForeignContainerIsNotTakenForTheSpec(t *testing.T) {
	ctx := context.Background()
	command := dockerDesired("postgres", "postgres:17")
	command.AppliedBefore = true
	env := command
	command.Command = "postgres -c fsync=on"
	env.EnvRefs = []SecretBinding{{Name: "PGPASSWORD", SecretRef: "store:env/PG"}}
	for name, want := range map[string]Desired{"command": command, "environment": env} {
		t.Run(name, func(t *testing.T) {
			d := newDockerFakeDaemon(t)
			d.seedForeign("postgres", "postgres:17", true)
			e := dockerRaisedExecutor(dockerTestBackend(d))
			if _, err := e.Plan(ctx, want); !errors.Is(err, errDockerForeign) {
				t.Errorf("plan err = %v, want a refusal", err)
			}
			if _, err := e.Apply(ctx, want); !errors.Is(err, errDockerForeign) {
				t.Errorf("apply err = %v, want a refusal", err)
			}
			if rs, err := e.Verify(ctx, want); err != nil || rs.InSync {
				t.Errorf("verify = %+v err %v, want it not in sync", rs, err)
			}
			dockerOnlyReads(t, d)
		})
	}
}
