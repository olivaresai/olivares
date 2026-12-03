// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitpublish

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	gp "github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
)

// HostPullRequests lists every open pull request of the target's repository as the
// host shows it now, whoever opened it. It is a read: the caller is admitted to read
// the stored target in its workspace, the credential binding's own capability is
// minted for observation and released, and nothing is written, the server repository
// included. The secret never leaves custody and the connector. A host failure is a
// named refusal, never an empty list: host_credential_refused, host_rate_limited or
// host_unavailable; a host kind that opens no pull request is unsupported_requirement.
func (m *Module) HostPullRequests(ctx context.Context, c Caller, target model.ID) ([]gp.PullRequest, bool, error) {
	actx, cancel := m.admissionContext(ctx)
	defer cancel()
	tg, err := m.admitted(actx, c, "", target, permTargetRead, "")
	if err != nil {
		return nil, false, err
	}
	reader, ok := m.opts.Custody.(RepositoryReader)
	if !ok {
		return nil, false, errUnavailable
	}
	cb, rb, e := m.resolveBindings(actx, c.Tenant, tg.Workspace, tg.CredentialBinding, tg.RepositoryBinding, reader.ReadRepositoryBinding)
	if e != nil {
		return nil, false, e
	}
	if !gp.TargetCapabilitiesFor(cb.Host).Supports(gp.EffectPullRequest, "") {
		return nil, false, errUnsupported
	}
	// Admitted and its bindings approved now, every time; only the host's answer is kept.
	key := hostPullsKey{tenant: c.Tenant, target: tg.ID, version: tg.Version, credential: tg.CredentialBinding, repository: tg.RepositoryBinding}
	if list, more, ok := m.hostPulls.get(key, m.opts.Now()); ok {
		return list, more, nil
	}
	host, err := m.opts.Custody.OpenHost(actx, c.Tenant, cb, rb)
	if errors.Is(err, ErrBindingNotApproved) {
		return nil, false, refuse("binding_not_approved", http.StatusUnprocessableEntity)
	}
	if err != nil {
		return nil, false, refuse("host_unavailable", http.StatusBadGateway)
	}
	tok, err := host.Mint(actx, gp.EffectObserve)
	if err != nil {
		// A wider token the host answered and the revoke could not withdraw is
		// still live: report it as publish and reconcile do, then refuse.
		if errors.Is(err, gp.ErrTokenScope) && errors.Is(err, gp.ErrHostUnavailable) && m.opts.OnReleaseFailure != nil {
			m.opts.OnReleaseFailure(tg.ID, hostCode(err))
		}
		return nil, false, m.hostReadFailed(tg.ID, err)
	}
	rel := &releaser{host: host, tok: tok}
	defer rel.release(ctx) // a panic still releases; release runs once
	list, more, err := gp.ListOpenPullRequests(actx, host, tok)
	// The capability can only observe and expires by itself: a failed release is
	// reported, as the review-rule read reports it, and the list still answers.
	if code := rel.release(ctx); code != "" && m.opts.OnReleaseFailure != nil {
		m.opts.OnReleaseFailure(tg.ID, code)
	}
	if err != nil {
		return nil, false, m.hostReadFailed(tg.ID, err)
	}
	m.hostPulls.put(key, list, more, m.opts.Now())
	return list, more, nil
}

// hostPullRequestsKept is how long a target's host answer is kept. Any reader of the
// target may ask, and each read mints a capability and spends the installation's rate
// budget, which publishing shares: within this while a read reaches no host.
const hostPullRequestsKept = 30 * time.Second

// hostPullsMax bounds the answers kept; past it the expired ones go, then all.
const hostPullsMax = 1024

// hostPullsKey names one target as it stands: its tenant, its id, its version and the
// two bindings it was resolved through. An edit of the target is another key.
type hostPullsKey struct {
	tenant                 model.TenantID
	target                 model.ID
	version                int64
	credential, repository string
}

type hostPullsAnswer struct {
	list []gp.PullRequest
	more bool
	at   time.Time
}

// hostPullsCache keeps the host's successful answers per target for
// hostPullRequestsKept. A failure is never kept. The zero value is ready.
type hostPullsCache struct {
	mu      sync.Mutex
	answers map[hostPullsKey]hostPullsAnswer
}

func (c *hostPullsCache) get(k hostPullsKey, now time.Time) ([]gp.PullRequest, bool, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	a, ok := c.answers[k]
	if !ok || now.Sub(a.at) >= hostPullRequestsKept || now.Before(a.at) {
		return nil, false, false
	}
	return append([]gp.PullRequest(nil), a.list...), a.more, true
}

func (c *hostPullsCache) put(k hostPullsKey, list []gp.PullRequest, more bool, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.answers == nil {
		c.answers = map[hostPullsKey]hostPullsAnswer{}
	}
	if len(c.answers) >= hostPullsMax {
		for key, a := range c.answers {
			if now.Sub(a.at) >= hostPullRequestsKept {
				delete(c.answers, key)
			}
		}
		if len(c.answers) >= hostPullsMax {
			clear(c.answers)
		}
	}
	c.answers[k] = hostPullsAnswer{list: append([]gp.PullRequest(nil), list...), more: more, at: now}
}

// hostReadFailed names a host read's failure and hands its bounded cause to
// OnLookupFailure. Only a failure of the credential or of the rate is told apart
// from an unavailable host; none of them carries the token.
func (m *Module) hostReadFailed(target model.ID, err error) *Error {
	var e *Error
	switch {
	case errors.Is(err, gp.ErrNotSupported):
		return errUnsupported
	case errors.Is(err, gp.ErrRateLimited):
		e = refuse("host_rate_limited", http.StatusServiceUnavailable)
	case errors.Is(err, gp.ErrCredentialRefused), errors.Is(err, gp.ErrTokenScope):
		e = refuse("host_credential_refused", http.StatusBadGateway)
	default:
		e = refuse("host_unavailable", http.StatusBadGateway)
	}
	e.cause = err
	m.lookupFailed(target, e)
	return e
}

// hostPullRequestDTO is one open pull request as the list answers it.
type hostPullRequestDTO struct {
	Number    int    `json:"number"`
	Title     string `json:"title"`
	State     string `json:"state"` // open or draft
	URL       string `json:"url,omitempty"`
	HeadRef   string `json:"head_ref"`
	BaseRef   string `json:"base_ref"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

// handleHostPullRequests lists every open pull request of the target's repository as
// the host shows it now, whoever opened it, each with its state and its page on the
// host. Newest update first; has_more says the host has more than were read.
func (m *Module) handleHostPullRequests(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	list, more, err := m.HostPullRequests(r.Context(), callerOf(mc), idParam(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	items := make([]hostPullRequestDTO, 0, len(list))
	for _, p := range list {
		d := hostPullRequestDTO{Number: p.Number, Title: p.Title, State: "open", URL: p.URL, HeadRef: p.HeadRef, BaseRef: p.BaseRef}
		if p.Draft {
			d.State = "draft"
		}
		if !p.UpdatedAt.IsZero() {
			d.UpdatedAt = p.UpdatedAt.UTC().Format(time.RFC3339)
		}
		items = append(items, d)
	}
	writeResponse(w, http.StatusOK, map[string]any{"items": items, "has_more": more})
}
