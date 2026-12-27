// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// The organization a command works in when no flag, variable or saved sign-in names one.
// `olivares login` saves the only organization of the sign-in; a script that passes the
// server and a token, and nothing else, gets the same answer from the engine here.

// requireCLITarget refuses a call that cannot be addressed: it needs an engine, a credential
// and an organization, and names the flag or variable that is missing. An organization nobody
// named is the sign-in's only one. An empty --tenant is one the caller meant to give (an unset
// variable in a script), so it is refused, not guessed.
func requireCLITarget(ctx context.Context, opts cliTransportOptions, tenantGiven bool) (cliResolvedConfig, error) {
	resolved := opts.Resolved
	switch {
	case resolved.Server == "":
		return resolved, missingCLIValueError("server", "--server", "OLIVARES_SERVER_URL", resolved)
	case resolved.Token == "":
		return resolved, missingCLIValueError("token", "--token", "OLIVARES_TOKEN", resolved)
	}
	if resolved.Tenant == "" && !tenantGiven {
		var err error
		if resolved.Tenant, err = askOnlyOrganization(ctx, opts); err != nil {
			return resolved, err
		}
	}
	if resolved.Tenant == "" {
		return resolved, missingCLIValueError("tenant", "--tenant", "OLIVARES_TENANT", resolved)
	}
	return resolved, nil
}

// askOnlyOrganization is singleOrganization before the command has a client of its own.
func askOnlyOrganization(ctx context.Context, opts cliTransportOptions) (string, error) {
	// The command's own request says --insecure and the rest; this one stays quiet.
	opts.Stderr = io.Discard
	client, headers, err := cliTransport(opts)
	if err != nil {
		return "", redactCodedServer(err, opts.Resolved.Token)
	}
	return singleOrganization(ctx, client, opts.Resolved.Server, headers)
}

// target is requireCLITarget for a command of the shared connection flags.
func (f *authClientFlags) target(cmd *cobra.Command, resolved cliResolvedConfig) (cliResolvedConfig, error) {
	return requireCLITarget(cmd.Context(), cliTransportOptions{
		Resolved: resolved, Insecure: f.insecure, AllowCleartext: f.allowCleartext, Timeout: f.timeout,
	}, cmd.Flags().Changed("tenant"))
}

// singleOrganization asks the engine who the credential is and returns its only organization:
// the one it belongs to or, for a superadmin that belongs to none, the only one of the
// installation. "" means the engine named none. A credential of several is refused with their
// names, because the command cannot choose.
func singleOrganization(ctx context.Context, client *http.Client, server string, headers http.Header) (string, error) {
	whoami, err := readAuthWhoami(ctx, client, server, headers)
	if err != nil {
		return "", err
	}
	switch len(whoami.Grants) {
	case 0:
		return strings.TrimSpace(whoami.OnlyTenant), nil
	case 1:
		return whoami.Grants[0].Tenant, nil
	}
	held := make([]string, 0, len(whoami.Grants))
	for _, grant := range whoami.Grants {
		one := safeCLIValue(grant.Tenant, "")
		if grant.TenantName != "" {
			one = safeCLIValue(grant.TenantName, "") + " (" + one + ")"
		}
		held = append(held, one)
	}
	return "", exitcode.New(exitcode.Usage, fmt.Errorf(
		"no tenant: this sign-in belongs to %d organizations; pass --tenant or set OLIVARES_TENANT with the id of one of: %s",
		len(held), strings.Join(held, ", ")))
}

// maxTenantRefusalSize bounds how much of a 400 is read to know whether it asks for a tenant.
const maxTenantRefusalSize = 64 << 10

// inOnlyOrganization answers the engine's «tenant required»: req again, in the sign-in's only
// organization. The engine refuses with it before it does anything, so sending the request
// again repeats nothing. It returns resp itself, readable from its start, when the answer is
// any other one or the engine names no organization.
func inOnlyOrganization(client *http.Client, req *http.Request, resp *http.Response) (*http.Response, error) {
	if resp.StatusCode != http.StatusBadRequest || req.Header.Get("X-Olivares-Tenant") != "" ||
		req.Header.Get("Authorization") == "" || (req.Body != nil && req.Body != http.NoBody && req.GetBody == nil) {
		return resp, nil
	}
	server, _, found := strings.Cut(req.URL.String(), "/v1/")
	if !found {
		return resp, nil
	}
	head, readErr := io.ReadAll(io.LimitReader(resp.Body, maxTenantRefusalSize))
	resp.Body = &prefixedBody{Reader: io.MultiReader(bytes.NewReader(head), resp.Body), body: resp.Body}
	var refusal apiErrorEnvelope
	if readErr != nil || json.Unmarshal(head, &refusal) != nil || refusal.Error.Message != "tenant required" {
		return resp, nil
	}
	tenant, err := singleOrganization(req.Context(), client, server, http.Header{"Authorization": req.Header.Values("Authorization")})
	if err != nil || tenant == "" {
		if err != nil && exitcode.From(err) == exitcode.Usage {
			_ = resp.Body.Close() // the credential belongs to several: say which
			return nil, err
		}
		return resp, nil
	}
	again := req.Clone(req.Context())
	if req.GetBody != nil {
		if again.Body, err = req.GetBody(); err != nil {
			return resp, nil
		}
	}
	again.Header.Set("X-Olivares-Tenant", tenant)
	_ = resp.Body.Close()
	return cliSend(client, again)
}

// prefixedBody is a response body whose start was already read.
type prefixedBody struct {
	io.Reader
	body io.Closer
}

func (b *prefixedBody) Close() error { return b.body.Close() }
