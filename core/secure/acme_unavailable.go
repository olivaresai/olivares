// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secure

import "slices"

// LegoModule is the pinned ACME client module the provider table follows (core/go.mod). The
// sources below are lines of this version.
const LegoModule = "github.com/go-acme/lego/v4@v4.35.2"

// ACMEUnavailableProvider is a DNS provider of the pinned lego module the server does not offer,
// with why: Reason is a fixed code a console words in its language, Detail the same in English,
// and Sources the lines of LegoModule that show it.
type ACMEUnavailableProvider struct {
	Name    string   `json:"name"`
	Reason  string   `json:"reason"`
	Detail  string   `json:"detail"`
	Sources []string `json:"sources"`
}

// The reasons a provider of the pinned module is not offered.
const (
	ACMEShutDownUpstream        = "shut_down_upstream"
	ACMEReplacedUpstream        = "replaced_upstream"
	ACMERunsExternalProgram     = "runs_external_program"
	ACMEWaitsOnStandardInput    = "waits_on_standard_input"
	ACMEKeepsRegistrationsApart = "keeps_registrations_outside"
)

var acmeUnavailable = []ACMEUnavailableProvider{
	{Name: "acme-dns", Reason: ACMEKeepsRegistrationsApart,
		Detail:  "acme-dns keeps a registration per domain in a file on disk or in an external storage service, outside the server's sealed store.",
		Sources: []string{LegoModule + "/providers/dns/acmedns/acmedns.go:250", LegoModule + "/providers/dns/acmedns/acmedns.go:253"}},
	{Name: "azure", Reason: ACMEReplacedUpstream,
		Detail:  "The legacy Azure provider is replaced upstream by azuredns, which the server offers.",
		Sources: []string{LegoModule + "/providers/dns/azure/azure.go:143"}},
	{Name: "cloudxns", Reason: ACMEShutDownUpstream,
		Detail:  "CloudXNS has shut down: the provider refuses every configuration upstream.",
		Sources: []string{LegoModule + "/providers/dns/cloudxns/cloudxns.go:50"}},
	{Name: "exec", Reason: ACMERunsExternalProgram,
		Detail:  "exec runs an external program the configuration names, outside the server's checks.",
		Sources: []string{LegoModule + "/providers/dns/exec/exec.go:122"}},
	{Name: "googledomains", Reason: ACMEShutDownUpstream,
		Detail:  "Google Domains has shut down: the provider refuses every configuration upstream.",
		Sources: []string{LegoModule + "/providers/dns/googledomains/googledomains.go:47"}},
	{Name: "manual", Reason: ACMEWaitsOnStandardInput,
		Detail:  "manual waits for a person to press Enter on standard input, which a server does not have.",
		Sources: []string{LegoModule + "/challenge/dns01/dns_challenge_manual.go:40"}},
}

// ACMEUnavailableProviders lists the providers of the pinned module the server does not offer.
func ACMEUnavailableProviders() []ACMEUnavailableProvider {
	out := make([]ACMEUnavailableProvider, len(acmeUnavailable))
	for i, p := range acmeUnavailable {
		p.Sources = slices.Clone(p.Sources)
		out[i] = p
	}
	return out
}

// acmeUnavailableProvider is the entry for name, if the server does not offer it.
func acmeUnavailableProvider(name string) (ACMEUnavailableProvider, bool) {
	for _, p := range acmeUnavailable {
		if p.Name == name {
			return p, true
		}
	}
	return ACMEUnavailableProvider{}, false
}
