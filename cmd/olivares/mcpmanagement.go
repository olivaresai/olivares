// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/cmd/olivares/internal/mcpgateway"
	mcpc "github.com/olivaresai/olivares/connectors/mcp"
	"github.com/olivaresai/olivares/core/airgap"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/egress"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secret"
	"github.com/olivaresai/olivares/core/store"
)

// mcpManagement keeps source ownership immutable for this boot. Store-mode reads
// are live; API writes and local protocol requests share the same gate, so a
// completed disable cannot be followed by a new local dispatch on an old cache.
type mcpManagement struct {
	mu                   sync.RWMutex
	cacheMu              sync.Mutex
	store                *auth.MCPGatewayStore
	secrets              *auth.SecretStore
	cfg                  mcpgateway.Config
	source               string
	eng                  *engine
	cache                map[string]managedMCPServer
	sessionCache         map[string]*managedSessionServer
	sessionAuthenticator sessionMCPAuthenticator
	// newToolDataFlow is the edition's reversible-token flow (nil: none);
	// sessionFlows holds one per live session launch, under cacheMu.
	newToolDataFlow func() mcpc.ToolDataFlow
	sessionFlows    map[string]mcpc.ToolDataFlow
	orchHandler     *agentOrchestrationMCPHandler
}

type managedMCPServer struct {
	version int64
	server  *mcpc.ResourceServer
}

func newMCPManagement(st store.Store, secrets *auth.SecretStore, cfg mcpgateway.Config, filePresent bool) (*mcpManagement, error) {
	if err := mcpgateway.ValidateSource(cfg); err != nil {
		return nil, err
	}
	source := cfg.MCPSource
	if source == "" {
		source = "store"
		if filePresent {
			source = "file"
		}
	}
	return &mcpManagement{store: auth.NewMCPGatewayStore(st), secrets: secrets, cfg: cfg, source: source, cache: map[string]managedMCPServer{}}, nil
}

func (m *mcpManagement) Get(ctx context.Context, tenant model.TenantID) (out auth.MCPGatewaySnapshot, err error) {
	// Ask the write's own check about a new target. An empty server ID avoids the
	// exception for retaining a target already stored by a higher edition.
	defer func() {
		if err != nil {
			return
		}
		for _, kind := range auth.MCPGatewayTargetKinds() {
			refusal := m.refuseUnofferedTargets(ctx, tenant, "", []auth.MCPGatewayTarget{{Kind: kind}})
			choice := auth.MCPGatewayTargetKind{Kind: kind, Offered: refusal == nil}
			var required *api.EditionRequiredError
			if errors.As(refusal, &required) {
				choice.Edition = required.Edition
			}
			out.TargetKinds = append(out.TargetKinds, choice)
		}
	}()

	if m.source == "file" {
		out := auth.MCPGatewaySnapshot{Source: "file", ReadOnly: true, SessionEndpoint: "/session/mcp", MCPGatewayConfig: auth.MCPGatewayConfig{SessionTools: m.cfg.SessionTools, Servers: []auth.MCPGatewayServer{}}}
		if cfg := m.cfg.MCP; cfg != nil {
			configured, present, err := parseBusinessTenant("MCP tenant", cfg.Tenant)
			if err == nil && present && configured == tenant {
				row := auth.MCPGatewayServer{ID: "file", MCPGatewayServerInput: auth.MCPGatewayServerInput{Name: "Operator file", Transport: "streamable_http", URL: safeMCPConfigURL(cfg.UpstreamURL), Enabled: cfg.Resource != "", Trust: auth.MCPGatewayTrust{Resource: safeMCPConfigURL(cfg.Resource), Issuer: safeMCPConfigURL(cfg.Issuer), JWKSURL: safeMCPConfigURL(cfg.JWKSURL)}}, Probe: auth.MCPGatewayProbe{State: "file_owned", Tools: []auth.MCPGatewayTool{}}, ProposedAllow: &[]string{}}
				for _, policy := range cfg.Tools {
					row.AllowedTools = append(row.AllowedTools, auth.MCPGatewayToolPolicy{Name: policy.Name, RequiredScope: policy.RequiredScope, Destructive: policy.Destructive})
				}
				out.Servers = append(out.Servers, row)
			}
		}
		out.Governance = map[string]string{"configuration": "operator_file_read_only", "credential": "operator_file_not_returned", "session_listener": "operator_file_listener", "content_gate": "declared_inventory_and_consent", "deep_content_inspection": "not_configured", "egress": "operator_provisioned", "redirects": "legacy_forwarder"}
		return out, nil
	}
	out, err = m.store.Get(ctx, tenant)
	if err != nil {
		return out, err
	}
	out.Governance = managedMCPGovernance()
	return out, nil
}

func managedMCPGovernance() map[string]string {
	return map[string]string{"configuration": "tenant_store", "credential": "tenant_sealed_reference", "session_listener": "control_plane_http_listener", "content_gate": "declared_inventory_and_consent", "deep_content_inspection": "not_configured", "egress": "exact_https_destination_and_pinned_addresses", "redirects": "refused", "tool_policy": "explicit_scope_and_destructive_approval", "tasks": "not_provisioned", "subscriptions": "not_provisioned", "local_execution": "session_runner_engine_user_session_folder", "process_confinement": "reported_by_session_runner", "network_confinement": "listed_egress_hosts_for_local_commands"}
}

func safeMCPConfigURL(raw string) string {
	if secret.ContainsInlineCredential(raw) {
		return "configured_in_file"
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "configured_in_file"
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

// mcpSecretMissing is a store:mcp/<name> reference this organization's secrets do
// not hold: auth.ErrSecretNotFound (404 not_found) in a sentence that names the
// scope. It never says whether the deployment-wide store holds the name, which an
// organization admin may not read.
type mcpSecretMissing string

func (n mcpSecretMissing) Error() string {
	return fmt.Sprintf("No secret %q is stored for this organization.", string(n))
}

func (mcpSecretMissing) Unwrap() error { return auth.ErrSecretNotFound }

// ClientMessage is Error: the sentence names the caller's own reference and its scope.
func (n mcpSecretMissing) ClientMessage() string { return n.Error() }

func (m *mcpManagement) PutServer(ctx context.Context, p auth.Principal, tenant model.TenantID, version int64, id string, in auth.MCPGatewayServerInput) (auth.MCPGatewaySnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.source != "store" {
		return auth.MCPGatewaySnapshot{}, auth.ErrMCPGatewayFileOwned
	}
	in = in.WithDefaults()
	if err := m.refuseUnofferedTargets(ctx, tenant, id, in.Targets); err != nil {
		return auth.MCPGatewaySnapshot{}, err
	}
	if err := m.pinDeclaredTool(ctx, tenant, id, &in); err != nil {
		return auth.MCPGatewaySnapshot{}, err
	}
	references := slices.Collect(maps.Values(in.EnvSecretRefs))
	if in.CredentialRef != "" {
		references = append(references, in.CredentialRef)
	}
	for _, reference := range references {
		ref, ok := secret.ParseReference(reference)
		if !ok || ref.Scheme != secret.SchemeStore || reference != "store:"+ref.Locator || !strings.HasPrefix(ref.Locator, "mcp/") {
			return auth.MCPGatewaySnapshot{}, auth.ErrMCPGatewayInvalid
		}
		if m.secrets == nil {
			return auth.MCPGatewaySnapshot{}, auth.ErrMCPGatewayUnavailable
		}
		if _, found, err := m.secrets.Get(ctx, tenant, ref.Locator); err != nil {
			return auth.MCPGatewaySnapshot{}, err
		} else if !found {
			return auth.MCPGatewaySnapshot{}, mcpSecretMissing(ref.Locator)
		}
	}
	if in.Enabled && in.Trust.Resource != "" && !managedMCPResourcePath(in.Trust.Resource, tenant, id) {
		return auth.MCPGatewaySnapshot{}, auth.ErrMCPGatewayInvalid
	}
	if in.Enabled && in.Trust.Resource != "" && m.eng != nil {
		if _, err := m.buildServer(tenant, auth.MCPGatewayServer{ID: id, MCPGatewayServerInput: in}); err != nil {
			return auth.MCPGatewaySnapshot{}, auth.ErrMCPGatewayInvalid
		}
	}
	out, err := m.store.PutServer(ctx, p, tenant, version, id, in)
	if err != nil {
		return out, err
	}
	m.invalidate(tenant)
	return m.Get(ctx, tenant)
}

func (m *mcpManagement) DeleteServer(ctx context.Context, p auth.Principal, tenant model.TenantID, version int64, id string) (auth.MCPGatewaySnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.source != "store" {
		return auth.MCPGatewaySnapshot{}, auth.ErrMCPGatewayFileOwned
	}
	if _, err := m.store.DeleteServer(ctx, p, tenant, version, id); err != nil {
		return auth.MCPGatewaySnapshot{}, err
	}
	m.invalidate(tenant)
	return m.Get(ctx, tenant)
}

func (m *mcpManagement) SetSessionTools(ctx context.Context, p auth.Principal, tenant model.TenantID, version int64, enabled bool) (auth.MCPGatewaySnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.source != "store" {
		return auth.MCPGatewaySnapshot{}, auth.ErrMCPGatewayFileOwned
	}
	if _, err := m.store.SetSessionTools(ctx, p, tenant, version, enabled); err != nil {
		return auth.MCPGatewaySnapshot{}, err
	}
	m.invalidate(tenant)
	return m.Get(ctx, tenant)
}

func (m *mcpManagement) invalidate(tenant model.TenantID) {
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	m.invalidateSessions(tenant)
	for key, cached := range m.cache {
		if strings.HasPrefix(key, tenant.String()+"/") {
			cached.server.EndQuestions()
			delete(m.cache, key)
		}
	}
}

func managedMCPResourcePath(resource string, tenant model.TenantID, id string) bool {
	u, err := url.Parse(resource)
	return err == nil && id != "" && u.EscapedPath() == "/mcp/gateway/"+tenant.String()+"/"+id
}

var errManagedMCPEgress = errors.New("managed MCP destination not admitted")
var errManagedMCPRefused = errors.New("managed MCP authentication refused")
var errManagedMCPInvalidResponse = errors.New("managed MCP invalid response")
var errManagedMCPRedirect = errors.New("managed MCP redirect refused")

// errManagedMCPResolve is a name that did not resolve. It is not an egress refusal: the
// policy never saw an address.
var errManagedMCPResolve = errors.New("managed MCP host did not resolve")

type managedMCPTransport struct {
	inner    http.RoundTripper
	endpoint string
}

func (t managedMCPTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.String() != t.endpoint || req.Method != http.MethodPost {
		return nil, errManagedMCPEgress
	}
	resp, err := t.inner.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		_ = resp.Body.Close()
		return nil, errManagedMCPRedirect
	}
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		_ = resp.Body.Close()
		return nil, errManagedMCPRefused
	}
	return resp, nil
}

// The policy is evaluated at connection time and its exact addresses are dialed.
// No environment proxy, redirect, second DNS lookup or arbitrary private-network
// flag can move an upstream credential to a different destination.
func newManagedMCPClient(in auth.MCPGatewayServerInput, timeout time.Duration) (*http.Client, error) {
	destination, err := egress.ParseDestination(in.URL)
	if err != nil {
		return nil, errManagedMCPEgress
	}
	policy := egress.Policy{InForce: true, Allow: []egress.Rule{{Host: destination.Host, Ports: []egress.PortRange{{Low: destination.Port, High: destination.Port}}}}}
	for _, cidr := range in.EgressCIDRs {
		policy.Allow = append(policy.Allow, egress.Rule{CIDR: cidr, Ports: []egress.PortRange{{Low: destination.Port, High: destination.Port}}})
	}
	if policy.Validate() != nil {
		return nil, errManagedMCPEgress
	}
	base := http.DefaultTransport.(*http.Transport).Clone()
	base.Proxy = nil
	base.DisableKeepAlives = true // every dispatch re-evaluates DNS and current address admission
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	base.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, errManagedMCPEgress
		}
		canonical, err := egress.CanonicalHost(host)
		if err != nil || canonical != destination.Host || port != destinationPort(in.URL) {
			return nil, errManagedMCPEgress
		}
		ips, err := egress.Resolve(ctx, egress.NetResolver{}, destination)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", errManagedMCPResolve, err)
		}
		// The shared evaluator permits loopback for existing local connectors.
		// Managed gateway admission is explicit even for that address class.
		for _, ip := range ips {
			if !egress.ReservedAddress(ip) {
				continue
			}
			admitted := false
			for _, cidr := range in.EgressCIDRs {
				_, network, _ := net.ParseCIDR(cidr)
				if network != nil && network.Contains(ip) {
					admitted = true
					break
				}
			}
			if !admitted {
				return nil, errManagedMCPEgress
			}
		}
		decision := egress.Evaluate(policy, destination, ips)
		if !decision.Permitted {
			return nil, errManagedMCPEgress
		}
		ctx = egress.WithPin(ctx, decision.Pin)
		ctx = egress.WithReservedAuthorization(ctx, decision.ReservedAuthorized)
		// The air-gap fence goes inside: in front of this function it would hand over the address
		// it resolved, and the host is compared by name above.
		return egress.DialPinned(ctx, airgap.GuardDialer(dialer.DialContext), network, address)
	}
	// cli-transport-exempt: ENGINE→upstream MCP server, not a CLI-to-control-plane call.
	// The tenant's upstream credential uses exact destination and DNS-pinned egress;
	// a human CLI context must not supply its transport, credential or tenant scope.
	return &http.Client{Transport: managedMCPTransport{inner: base, endpoint: in.URL}, Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return errManagedMCPRedirect }}, nil
}

func destinationPort(endpoint string) string {
	u, _ := url.Parse(endpoint)
	if u.Port() != "" {
		return u.Port()
	}
	return "443"
}

type tenantMCPCredentialProvider struct {
	store  *auth.SecretStore
	tenant model.TenantID
	ref    string
	target string
	// use names the server and, for a session's gateway, the person and the session.
	use auth.SecretUse
}

// mcpSecretUse is the use of an MCP server's credential: the server and, for a
// session's gateway, the person and the session (sp is the session's principal).
func mcpSecretUse(row auth.MCPGatewayServer, sp ...auth.Principal) auth.SecretUse {
	use := auth.SecretUse{Kind: auth.SecretUseMCP, Via: row.Name}
	if len(sp) == 1 {
		use.Person, use.Session = sp[0].UserID, sp[0].SessionRunRef
	}
	return use
}

func (p tenantMCPCredentialProvider) Credential(ctx context.Context, target string) (string, error) {
	if target != p.target {
		return "", errManagedMCPEgress
	}
	if p.ref == "" {
		return "", nil
	}
	ref, ok := secret.ParseReference(p.ref)
	if !ok || ref.Scheme != secret.SchemeStore || p.store == nil || p.ref != "store:"+ref.Locator || !strings.HasPrefix(ref.Locator, "mcp/") {
		return "", auth.ErrMCPGatewayUnavailable
	}
	raw, err := p.store.ResolveFor(ctx, p.tenant, ref.Locator, p.use)
	if err != nil {
		return "", auth.ErrSecretNotFound
	}
	value := string(raw)
	if value == "" || len(value) > 8192 || strings.ContainsAny(value, "\r\n\x00") {
		return "", auth.ErrMCPGatewayInvalid
	}
	// The reference names an Authorization header value, as in file upstream_auth.
	return value, nil
}

func (m *mcpManagement) TestServer(ctx context.Context, p auth.Principal, tenant model.TenantID, version int64, id string) (auth.MCPGatewaySnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.source != "store" {
		return auth.MCPGatewaySnapshot{}, auth.ErrMCPGatewayFileOwned
	}
	snapshot, err := m.store.Get(ctx, tenant)
	if err != nil {
		return snapshot, err
	}
	if snapshot.Version != version {
		return auth.MCPGatewaySnapshot{}, store.ErrConflict
	}
	var row *auth.MCPGatewayServer
	for i := range snapshot.Servers {
		if snapshot.Servers[i].ID == id {
			row = &snapshot.Servers[i]
			break
		}
	}
	if row == nil {
		return auth.MCPGatewaySnapshot{}, store.ErrNotFound
	}
	probe := auth.MCPGatewayProbe{State: "unreachable", TestedAt: time.Now().UTC().Format(time.RFC3339), Tools: []auth.MCPGatewayTool{}}
	if row.Transport == "stdio" {
		tools, probeErr := m.probeLocalServer(ctx, tenant, *row)
		if probeErr == nil {
			probe.State = "ok"
			probe.Tools = managedMCPProbeTools(tools)
		} else if errors.Is(probeErr, mcpc.ErrUpstreamCredentialDisclosure) {
			probe.State = "invalid_response"
		} else if errors.Is(probeErr, auth.ErrSecretNotFound) {
			probe.State = "credential_unavailable"
		} else {
			probe.Reason, probe.Detail = stdioProbeFailure(probeErr)
			m.warnStdioFailure(id, probeErr)
		}
	} else {
		client, err := newManagedMCPClient(row.MCPGatewayServerInput, 10*time.Second)
		if err != nil {
			probe.State = "egress_denied"
		} else {
			credential := tenantMCPCredentialProvider{store: m.secrets, tenant: tenant, ref: row.CredentialRef, target: row.URL, use: mcpSecretUse(*row)}
			header, cerr := credential.Credential(ctx, row.URL)
			if cerr == nil {
				_, cerr = mcpgateway.CredentialPatterns(header)
				if cerr != nil && m.eng != nil && m.eng.log != nil {
					m.eng.log.Warn("mcp-gateway: upstream credential configuration refused", "reason", cerr)
				}
			}
			if cerr != nil {
				probe.State = "credential_unavailable"
			} else {
				ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
				defer cancel()
				status := &mcpProbeStatus{inner: mcpgateway.CredentialTransport{Inner: client.Transport}}
				client.Transport = status
				reader, createErr := mcpc.NewHTTPInspectionClient(row.URL, map[string]string{"Authorization": header}, client)
				if createErr != nil {
					return auth.MCPGatewaySnapshot{}, auth.ErrMCPGatewayUnavailable
				}
				defer reader.Close()
				init, initErr := reader.Connect(ctx)
				err = initErr
				if err == nil && init.ProtocolVersion != mcpc.LatestRevision && init.ProtocolVersion != mcpc.LegacyRevision {
					err = errManagedMCPInvalidResponse
				}
				var tools []mcpc.Tool
				if err == nil {
					tools, err = reader.ListTools(ctx)
				}
				switch {
				case err == nil:
					probe.State = "ok"
					probe.Tools = managedMCPProbeTools(tools)
				case errors.Is(err, mcpc.ErrUpstreamCredentialDisclosure):
					probe.State = "invalid_response"
					if m.eng != nil && m.eng.log != nil {
						m.eng.log.Warn("mcp-gateway: upstream credential response refused", "reason", mcpc.ErrUpstreamCredentialDisclosure)
					}
				case errors.Is(err, errManagedMCPRefused):
					probe.State = "refused"
				case errors.Is(err, errManagedMCPInvalidResponse), errors.Is(err, mcpc.ErrInspectionCatalogInvalid):
					probe.State = "invalid_response"
				case errors.Is(err, errManagedMCPRedirect):
					probe.State = "redirect_refused"
				case errors.Is(err, errManagedMCPEgress):
					probe.State = "egress_denied"
				default:
					probe.State = "unreachable"
					probe.Reason, probe.HTTPStatus = mcpProbeReason(err, status.code)
				}
			}
		}
	}
	_, err = m.store.SaveProbe(ctx, p, tenant, version, id, probe)
	if errors.Is(err, auth.ErrMCPGatewayInvalid) {
		probe.State = "invalid_response"
		probe.Reason, probe.Detail, probe.HTTPStatus = "", "", 0
		probe.Tools = []auth.MCPGatewayTool{}
		_, err = m.store.SaveProbe(ctx, p, tenant, version, id, probe)
	}
	if err != nil {
		return auth.MCPGatewaySnapshot{}, err
	}
	m.invalidate(tenant)
	return m.Get(ctx, tenant)
}

// mcpProbeStatus remembers the HTTP status of a connection test's last response, so a
// failed test can say "the server answered 404" instead of "unreachable".
type mcpProbeStatus struct {
	inner http.RoundTripper
	code  int
}

func (t *mcpProbeStatus) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.inner.RoundTrip(req)
	if resp != nil {
		t.code = resp.StatusCode
	}
	return resp, err
}

// mcpProbeReason names why an otherwise "unreachable" test failed: the name did not
// resolve, TLS failed, the server answered an HTTP error, nothing accepted the
// connection, or nothing answered in time. "" when the error has no finer class.
func mcpProbeReason(err error, status int) (string, int) {
	var dnsErr *net.DNSError
	var certErr *tls.CertificateVerificationError
	var hostErr x509.HostnameError
	var authorityErr x509.UnknownAuthorityError
	var invalidErr x509.CertificateInvalidError
	var recordErr tls.RecordHeaderError
	var netErr net.Error
	switch {
	case status >= 400 && status <= 599:
		return "http_status", status
	case errors.Is(err, errManagedMCPResolve), errors.As(err, &dnsErr):
		return "dns", 0
	case errors.As(err, &certErr), errors.As(err, &hostErr), errors.As(err, &authorityErr),
		errors.As(err, &invalidErr), errors.As(err, &recordErr):
		return "tls", 0
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return "timeout", 0
	case errors.Is(err, syscall.ECONNREFUSED):
		return "connection_refused", 0
	}
	return "", 0
}

func (m *mcpManagement) buildServer(tenant model.TenantID, row auth.MCPGatewayServer) (*mcpc.ResourceServer, error) {
	if m.eng == nil {
		return nil, auth.ErrMCPGatewayUnavailable
	}
	client, err := newManagedMCPClient(row.MCPGatewayServerInput, 60*time.Second)
	if err != nil {
		return nil, err
	}
	upstream := &mcpgateway.UpstreamForwarder{URL: row.URL, Client: client, CredProv: tenantMCPCredentialProvider{store: m.secrets, tenant: tenant, ref: row.CredentialRef, target: row.URL, use: mcpSecretUse(row)}}
	mcpgateway.EnableManagedForwarding(upstream)
	cfg := &mcpgateway.MCPConfig{Resource: row.Trust.Resource, Issuer: row.Trust.Issuer, IssuerJWKS: row.Trust.JWKS, JWKSURL: row.Trust.JWKSURL,
		AuthorizationServers: []string{row.Trust.Issuer}, Tenant: tenant.String(), UpstreamURL: row.URL, UpstreamRevision: mcpc.LegacyRevision, RevisionMode: "legacy",
		ManagedUpstream: upstream, ManagedUpstreamDescriptor: "managed-https:" + row.URL + "|server:" + row.ID + "|credential-ref:" + row.CredentialRef, ManagedServerID: row.ID}
	for _, policy := range row.AllowedTools {
		cfg.Tools = append(cfg.Tools, mcpc.ToolPolicy{Name: policy.Name, RequiredScope: policy.RequiredScope, Destructive: policy.Destructive})
	}
	rs, _, err := buildMCPResourceServer(m.eng, cfg, m.eng.log)
	return rs, err
}

func isMCPMetadataPath(p string) bool {
	const prefix = "/.well-known/oauth-protected-resource"
	return p == prefix || strings.HasPrefix(p, prefix+"/")
}

func (m *mcpManagement) ServeGatewayHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if isMCPMetadataPath(r.URL.Path) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
	} else if r.Method == http.MethodPost && thisEdition.routeGate != nil {
		// Managed MCP gateway runtime dispatch requires Engineer (row R14, mcp-gateway).
		// GET /.well-known/oauth-protected-resource/... stays open for stored metadata (rule 2.5).
		if err := thisEdition.routeGate(http.MethodPost, "/v1/console/mcp-gateway/servers"); err != nil {
			if !api.WriteEditionRefusal(w, err) {
				http.Error(w, "forbidden", http.StatusForbidden)
			}
			return
		}
	}
	if m.source != "store" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	tenant, err := model.ParseTenantID(chi.URLParam(r, "tenant"))
	id := chi.URLParam(r, "id")
	parsed, idErr := model.ParseID(id)
	if err != nil || idErr != nil || parsed.IsZero() || parsed.String() != id || tenant.String() != chi.URLParam(r, "tenant") {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	m.mu.RLock()
	release := sync.OnceFunc(m.mu.RUnlock)
	defer release()
	snapshot, err := m.store.Get(r.Context(), tenant)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	var row *auth.MCPGatewayServer
	for i := range snapshot.Servers {
		if snapshot.Servers[i].ID == id && snapshot.Servers[i].Enabled {
			row = &snapshot.Servers[i]
			break
		}
	}
	if row == nil || row.Transport == "stdio" || row.Trust.Resource == "" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	// Building a server per request would lose its operation/task inventory. Cache
	// publication has its own lock; API writes remain blocked by the read gate until
	// the answer begins.
	rs, err := m.cachedServer(tenant, snapshot.Version, *row)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	rs.ServeHTTP(gatedAnswer{ResponseWriter: w, begun: release}, r)
}

// gatedAnswer gives the read gate back when the answer begins. The dispatch is over then, and an answer
// with a question to its client can stay open for the minutes that a person takes.
type gatedAnswer struct {
	http.ResponseWriter
	begun func()
}

func (w gatedAnswer) WriteHeader(status int) {
	w.begun()
	w.ResponseWriter.WriteHeader(status)
}

func (w gatedAnswer) Write(p []byte) (int, error) {
	w.begun()
	return w.ResponseWriter.Write(p)
}

func (w gatedAnswer) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (m *mcpManagement) cachedServer(tenant model.TenantID, version int64, row auth.MCPGatewayServer) (*mcpc.ResourceServer, error) {
	// Called under mu.RLock: a separate cache mutex avoids a read-to-write upgrade.
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	key := tenant.String() + "/" + row.ID
	cached, ok := m.cache[key]
	if ok && cached.version == version {
		return cached.server, nil
	}
	if !ok && len(m.cache) >= 128 {
		return nil, auth.ErrMCPGatewayUnavailable
	}
	rs, err := m.buildServer(tenant, row)
	if err != nil {
		return nil, err
	}
	if ok {
		cached.server.EndQuestions()
	}
	m.cache[key] = managedMCPServer{version: version, server: rs}
	return rs, nil
}

func (m *mcpManagement) ServeSessionHTTP(w http.ResponseWriter, r *http.Request) {
	if m.source != "store" || m.eng == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	scope := sessionOrchestrationWorkScope{st: m.eng.store, module: m.eng.sessionsMod}
	authenticator := sessionMCPAuthenticator(m.eng.authr)
	if m.sessionAuthenticator != nil {
		authenticator = m.sessionAuthenticator
	}
	h := &sessionMCPHandler{authr: authenticator, issuedSessionOnly: m.sessionAuthenticator != nil, admits: m.eng.admits(), work: m.eng.sessionsMod.CallSessionWork, fromRun: m.eng.sessionBearerFrom, managed: m.serveManagedSession, managedTools: m.aggregateSessionTools, managedCall: m.aggregateSessionCall, enabled: func(ctx context.Context, tenant model.TenantID) (bool, error) {
		snapshot, err := m.store.Get(ctx, tenant)
		return sessionMCPAvailable(snapshot), err
	},
		configurer: m.eng, publisher: m.eng.sessionPublisher(), secretRequester: m.eng.sessionSecretRequester(), streams: m.eng.sessionStreams,
		checkOrchestration: func(ctx context.Context, p auth.Principal, tenant model.TenantID) error {
			return scope.WithScope(ctx, p, tenant, false, func(store.Scope) error { return nil })
		}}
	if m.eng.sessionsMod != nil {
		h.connections = m.eng.sessionsMod
	}
	h.ServeHTTP(w, r)
}

func managedMCPProbeTools(tools []mcpc.Tool) []auth.MCPGatewayTool {
	out := make([]auth.MCPGatewayTool, 0, len(tools))
	for _, tool := range tools {
		encoded, _ := json.Marshal(tool)
		hash := sha256.Sum256(encoded)
		// MCP destructiveHint applies only when readOnlyHint is false.
		readOnly := tool.Annotations != nil && tool.Annotations.ReadOnlyHint != nil && *tool.Annotations.ReadOnlyHint
		out = append(out, auth.MCPGatewayTool{Name: tool.Name, Fingerprint: hex.EncodeToString(hash[:]), ReadOnly: readOnly})
	}
	return out
}

// UseSessionCredentials binds PEP's single in-process session credential service.
// When bound, legacy work/communication and operator bearers have no fallback.
func (m *mcpManagement) UseSessionCredentials(service sessionMCPAuthenticator) {
	m.sessionAuthenticator = service
}
