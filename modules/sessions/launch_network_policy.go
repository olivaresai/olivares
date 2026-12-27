// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// launchResourceKind is the resource a session launch is asked about in the organization's
// policy rules, with the string attribute network ("true" or "false"). A rule reads
// `resource.kind == "session.launch" && resource.network == "true"`.
const launchResourceKind = "session.launch"

// overlayRefuser is the authorizer's question to the organization's policy rules alone
// (auth.Authorizer.OverlayRefusal): it grants nothing and never asks the role grants, so
// a person the route already admitted is refused only by a rule.
type overlayRefuser interface {
	OverlayRefusal(context.Context, auth.Request) (auth.Decision, bool)
}

// askNetworkAccess is the launcher's network question: may this person start a session
// with (or without) network access. nil when no authorizer with policy rules is wired.
func (m *Module) askNetworkAccess(ctx context.Context, tenant model.TenantID, principal auth.Principal) func(network bool) error {
	var refuse func(context.Context, auth.Request) (auth.Decision, bool)
	switch authorizer := m.WorkAuthorizer.(type) {
	case interface {
		PolicyRefusal(context.Context, auth.Request) (auth.Decision, bool)
	}:
		refuse = authorizer.PolicyRefusal
	case overlayRefuser:
		refuse = authorizer.OverlayRefusal
	default:
		return nil
	}
	return func(network bool) error {
		dec, refused := refuse(ctx, auth.Request{
			Principal: principal, Tenant: tenant, Permission: permRunWrite,
			Resource: auth.ResourceAttrs{Kind: launchResourceKind, Extra: map[string]string{"network": strconv.FormatBool(network)}},
		})
		if !refused {
			return nil
		}
		what := "without network access"
		if network {
			what = "with network access"
		}
		return forbiddenErr("an organization policy refuses you a session " + what + " (" + strings.TrimPrefix(dec.Reason, "policy: ") + ")")
	}
}

// refuseNetwork asks the network question for a launch or resume. A launch with no caller
// to ask is not asked. An engine resume with a restored launcher is asked too.
func (a callerAsks) refuseNetwork(network bool) error {
	if a.networkAccess == nil {
		return nil
	}
	return a.networkAccess(network)
}

// providerHosts are the hosts a launch's network policy names for its bound provider (or
// its tool's own login) before anything else is added to it.
func providerHosts(p *egress.Policy) map[string]bool {
	own := map[string]bool{}
	if p != nil {
		for _, h := range slices.Concat(p.Providers, p.PublicProviders) {
			own[h] = true
		}
	}
	return own
}

// launchReachesBeyondProvider is the session's network access: its launch reaches a host
// beyond its bound provider. With no boundary, a container's own network or a policy that opens
// the network (egress.Policy.OpensNetwork: every session's own, bound to a provider or not) it
// reaches what the organization's network reaches, whatever the policy names; offline it reaches
// nothing; held to its listed hosts, it reaches any host, granted destination or secret address
// the final policy names besides the provider's own hosts, and any managed credential, whose
// helper reaches its own service (egress.Policy.Listeners). The engine's own hook and relay
// controls are not the network.
func launchReachesBeyondProvider(final *egress.Policy, provider map[string]bool) bool {
	switch {
	case final == nil || final.OwnNetwork || final.OpensNetwork():
		return true
	case final.Offline:
		return false
	case len(final.Granted) > 0 || len(final.Secrets) > 0 || len(final.Listeners) > 0:
		return true
	}
	for _, h := range slices.Concat(final.Providers, final.PublicProviders) {
		if !provider[h] {
			return true
		}
	}
	return false
}
