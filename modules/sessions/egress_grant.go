// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"encoding/json"
	"net"
	"net/url"
	"strings"

	"github.com/olivaresai/olivares/core/model"
)

// A run's egress grants are destinations a person approved for that run while the session proxy
// refused unlisted destinations (colRunEgressGrants, exact host:port). The network is now the
// organization's: a running session's proxy passes an unlisted destination through and refuses
// nothing to approve, so no grant is made any more. The grants a run already stores are still
// read: its next launch's policy lists them and its reach shows them.

// applyEgressGrants hands the run's granted destinations to a confined launch's
// policy. The proxy resolves and checks them at its start (egress.Policy.Granted),
// once, on the addresses it pins; nothing is resolved here.
func applyEgressGrants(p *CreateRunParams, spec *LaunchSpec) {
	policy := spec.NetworkPolicy
	if len(p.egressGrants) == 0 || policy == nil || policy.Offline || policy.OwnNetwork || policy.Open || len(policy.Providers) == 0 {
		return
	}
	policy.Granted = append(policy.Granted, p.egressGrants...)
	var named []string
	for _, grant := range p.egressGrants {
		if d := grantDestination(grant); d != "" {
			named = append(named, d)
		}
	}
	if len(named) == 0 {
		return
	}
	if p.egressDetail != "" {
		p.egressDetail += "; "
	}
	p.egressDetail += "egress grants " + strings.Join(named, ",")
}

// grantDestination is the host:port of a grant or policy URL, the default port
// of its scheme filled in; "" when it is not one.
func grantDestination(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443", "ssh": "22"}[u.Scheme]
	}
	return net.JoinHostPort(strings.ToLower(u.Hostname()), port)
}

// decodeEgressGrants reads colRunEgressGrants: none when it is empty.
func decodeEgressGrants(raw string) ([]string, error) {
	if raw == "" {
		return nil, nil
	}
	var grants []string
	if err := json.Unmarshal([]byte(raw), &grants); err != nil {
		return nil, err
	}
	return grants, nil
}

// egressGranted is the host:port of each of the run's grants, for its reach.
func egressGranted(rec model.Record) []string {
	grants, _ := decodeEgressGrants(rec.String(colRunEgressGrants))
	var out []string
	for _, grant := range grants {
		if d := grantDestination(grant); d != "" {
			out = append(out, d)
		}
	}
	return out
}
