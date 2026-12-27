// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package executor

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
)

// ownerMark is where a workload says which organization it belongs to: a label on Kubernetes,
// Crossplane and GitOps objects, a meta key on a Nomad job. A Docker container says it in
// dockerTenantLabel, and an OpenTofu workspace has its owner in the WorkspaceRegister. The mark
// is not olivares.ai/tenant: the admission policies in deploy/policy ask for that one on every
// Deployment and take any text the operator chooses.
const ownerMark = "olivares.ai/organization"

// ErrNotOwned is returned for a workload that is another organization's, or that nothing shows to
// be this organization's. One runtime target serves every organization and finds a workload by the
// name its definition gives, so the name alone is no claim to what already carries it.
var ErrNotOwned = errors.New("executor: this is not the organization's workload")

// checkOwner decides whether d may plan, change, read or retire a workload that is already there.
// mark is the organization written on it ("" for none).
func checkOwner(d Desired, object, mark string) error {
	switch {
	case mark == d.Tenant:
		return nil
	case mark != "":
		return fmt.Errorf("%w: %s belongs to another organization, so it is left as it is; use another subject reference or target", ErrNotOwned, object)
	case d.AppliedBefore:
		// From before 1.0.6, when no owner was written. Its next change writes it.
		return nil
	default:
		return fmt.Errorf("%w: %s is already there and does not say whose it is, so it is left as it is; if it is yours, set %s to %s on it and try again, or use another subject reference", ErrNotOwned, object, ownerMark, d.Tenant)
	}
}

// turns lets one change at a time through for each key. Two organizations that apply one new name
// at the same moment would otherwise both find it free, and the second would change what the first
// has just made.
type turns struct {
	mu   sync.Mutex
	busy map[string]chan struct{}
}

// take waits for the key's turn for as long as ctx allows, and returns what ends it.
func (t *turns) take(ctx context.Context, key string) (func(), error) {
	for {
		t.mu.Lock()
		running, taken := t.busy[key]
		if !taken {
			done := make(chan struct{})
			if t.busy == nil {
				t.busy = map[string]chan struct{}{}
			}
			t.busy[key] = done
			t.mu.Unlock()
			return func() {
				t.mu.Lock()
				delete(t.busy, key)
				t.mu.Unlock()
				close(done)
			}, nil
		}
		t.mu.Unlock()
		select {
		case <-running:
		case <-ctx.Done():
			return nil, fmt.Errorf("executor: another change to this workload is still running: %w", ctx.Err())
		}
	}
}

// turn takes the turn of d's workload. What a target means is up to each backend, so the key is
// the name alone, folded the way GitOps folds it: at worst two unrelated workloads of one name wait
// for each other. An OpenTofu workspace is claimed in the WorkspaceRegister instead, because an
// apply there can take many minutes.
func (e *Executor) turn(ctx context.Context, b Backend, d Desired) (func(), error) {
	if _, ok := b.(*TofuBackend); ok {
		return func() {}, nil
	}
	name := d.SubjectRef
	if strings.TrimSpace(name) == "" {
		name = d.Name
	}
	return e.turns.take(ctx, b.Kind()+"/"+gitopsSanitizeLabel(name))
}
