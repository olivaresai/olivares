// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package executor

import (
	"context"
	"strings"
	"testing"
	"time"
)

// The compute a deployment declares reaches its container: at the create, and in place, without a
// replacement, on one that has other settings.
func TestDockerGivesAContainerTheDeclaredCompute(t *testing.T) {
	ctx, cred := context.Background(), Credential{Token: "t", NotAfter: time.Now().Add(time.Hour)}
	d := newDockerFakeDaemon(t)
	b := dockerTestBackend(d)
	want := dockerDesired("web", "nginx:1.27")
	want.Resources = map[string]string{"cpu": "500m", "mem": "512Mi"}
	compute := dockerCompute{CPUShares: 512, MemoryReservation: 512 << 20}
	apply := func(action string) {
		t.Helper()
		p, err := b.Plan(ctx, want, cred)
		if err != nil {
			t.Fatal(err)
		}
		if item, ok := dockerSoleItem(p.Diff); !ok || item.Action != action || item.Destructive {
			t.Fatalf("the plan is %+v, want one %s that removes nothing", p.Diff.Items(), action)
		}
		if _, err := b.Apply(ctx, p, cred); err != nil {
			t.Fatal(err)
		}
		if got := d.containers["/web"]; got.compute != compute || !got.running {
			t.Fatalf("after the %s the container is %+v, want it running with %+v", action, got, compute)
		}
		if p, err = b.Plan(ctx, want, cred); err != nil || !p.Diff.Empty() {
			t.Fatalf("a second plan: %+v, %v; want nothing to do", p.Diff.Items(), err)
		}
		if real, err := b.Observe(ctx, want, cred); err != nil || !real.InSync {
			t.Fatalf("after the %s: %+v, %v; want it in sync", action, real, err)
		}
	}
	apply("create")

	// A container from before, or one that somebody changed.
	id := d.containers["/web"].id
	for _, have := range []dockerCompute{{}, {CPUShares: 512}, {CPUShares: 1024, MemoryReservation: 512 << 20}} {
		rec := d.containers["/web"]
		rec.compute = have
		d.containers["/web"] = rec
		if real, err := b.Observe(ctx, want, cred); err != nil || real.InSync || len(real.Drift) != 1 || real.Drift[0].Action != "update" {
			t.Fatalf("a container with %+v: %+v, %v; want one update", have, real, err)
		}
		apply("update")
	}
	if d.containers["/web"].id != id {
		t.Error("the container was replaced for its compute")
	}

	// A deployment that declares nothing asks nothing of the container.
	want.Resources = nil
	if p, err := b.Plan(ctx, want, cred); err != nil || !p.Diff.Empty() {
		t.Errorf("no compute declared: %+v, %v; want nothing to do", p.Diff.Items(), err)
	}
}

// What Docker does not do is said where the change is approved and checked, and nothing is refused
// for it: the deployments that declare it already run.
func TestDockerSaysWhatItLeavesOut(t *testing.T) {
	ctx, cred := context.Background(), Credential{Token: "t", NotAfter: time.Now().Add(time.Hour)}
	d := newDockerFakeDaemon(t)
	b := dockerTestBackend(d)
	want := dockerDesired("web", "nginx:1.27")
	want.Replicas = 3
	want.Resources = map[string]string{"cpu": "two", "memory": "64Mi", "nvidia.com/gpu": "1"}
	p, err := b.Plan(ctx, want, cred)
	if err != nil {
		t.Fatal(err)
	}
	const left = "left out: 3 replicas, cpu two, nvidia.com/gpu 1"
	if !strings.HasSuffix(p.Diff.Summary, left) {
		t.Errorf("the plan says %q, want it to end in %q", p.Diff.Summary, left)
	}
	if res, err := b.Apply(ctx, p, cred); err != nil || !strings.HasSuffix(res.Detail, left) {
		t.Errorf("the apply says %q, %v; want it to end in %q", res.Detail, err, left)
	}
	if real, err := b.Observe(ctx, want, cred); err != nil || !real.InSync || !strings.HasSuffix(real.Detail, left) {
		t.Errorf("the check says %+v, %v; want it to end in %q", real, err, left)
	}
	if got := d.containers["/web"].compute; got != (dockerCompute{MemoryReservation: 64 << 20}) {
		t.Errorf("the container has %+v, want the memory alone", got)
	}
	want.Replicas, want.Resources = 1, map[string]string{"cpu": "1"}
	if got := dockerLeavesOut(want); got != "" {
		t.Errorf("one replica and a CPU: %q, want nothing", got)
	}
}

func TestDockerComputeStaysInTheBoundsOfDocker(t *testing.T) {
	for quantity, want := range map[string]dockerCompute{
		"1m":  {CPUShares: 2, MemoryReservation: 6 << 20},
		"1.5": {CPUShares: 1536, MemoryReservation: 6 << 20},
		"1E":  {CPUShares: 262144, MemoryReservation: 1e18},
		"0":   {}, "-1": {}, "NaN": {}, "": {}, "1GB": {},
	} {
		if got := dockerComputeFor(Desired{Resources: map[string]string{"cpu": quantity, "memory": quantity}}); got != want {
			t.Errorf("%q is %+v, want %+v", quantity, got, want)
		}
	}
}
