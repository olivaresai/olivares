// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/olivaresai/olivares/connectors/local"
	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/core/airgap"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/egress"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions"
	"github.com/olivaresai/olivares/sdk"
)

// providerwire.go is the composition-root half of the provider records.
//
// It supplies the two things the sessions module declares and is deliberately not
// allowed to be:
//
//   - the VAULT, over the engine's own sealed secret store. The module holds no
//     store handle for the auth partition and no key material, which is what makes
//     "a module can never read an operator secret" true rather than aspirational.
//     Sealing here keeps that sentence true and reuses the sealer, the AAD binding
//     and the audit trail the engine already has.
//   - the PROBE, an outbound HTTPS call that lists a provider's models. It lives
//     here and not in the module for the same reason every other egress does: a
//     module describes what it needs, the root decides what may leave the box.
//
// Both are wired only when their dependency exists. With no sealer the vault is NOT
// wired, so registering a provider is refused with the wiring named — the engine
// never stores a credential it cannot protect, and it says so.

// providerSecretVault seals provider credentials in the engine's runtime secret
// store, under a name derived from the record's own reference.
//
// The SCOPE is the record's TENANT and not the global scope the operator's own
// secrets use, and that is a decision with two consequences worth stating. First,
// the sealer binds the scope as AAD, so a tenant's sealed provider credential does
// not open under another tenant's scope even with the same key. Second, these
// entries do not appear in the operator's global secret list, which is correct:
// they are not operator-authored references, they are product state with their own
// CRUD, their own permission tier and their own rotation.
type providerSecretVault struct{ store *auth.SecretStore }

// Seal stores (or replaces) one provider credential and returns its locator.
//
// The locator IS the name. It is returned rather than assumed so the port stays
// honest about who owns the addressing: a future vault backed by an external
// secret manager would return that manager's own handle, and nothing above here
// would change.
func (v providerSecretVault) Seal(
	ctx context.Context,
	actor auth.Principal,
	tenant model.TenantID,
	name string,
	value []byte,
) (string, error) {
	if v.store == nil {
		return "", errors.New("provider vault: no secret store")
	}
	if _, err := v.store.Put(ctx, actor, tenant, name, string(value),
		"provider credential registered through the sessions provider plane"); err != nil {
		return "", err
	}
	return name, nil
}

// Open returns the sealed credential for one launch or one connection test. A launch
// names the person and the session it opens a secret for in ctx (auth.WithSecretUse);
// without them the use is the engine's own (a provider key, a probe).
func (v providerSecretVault) Open(ctx context.Context, tenant model.TenantID, locator string) ([]byte, error) {
	if v.store == nil {
		return nil, errors.New("provider vault: no secret store")
	}
	return v.store.ResolveFor(ctx, tenant, locator, auth.SecretUseFrom(ctx, auth.SecretUseEngine))
}

// ChangedAt is when the stored secret's value last changed: the sessions module masks a dead
// engine's run of a secret it attached only while the store's value is still the one the session
// was given.
func (v providerSecretVault) ChangedAt(ctx context.Context, tenant model.TenantID, locator string) (time.Time, error) {
	if v.store == nil {
		return time.Time{}, errors.New("provider vault: no secret store")
	}
	view, ok, err := v.store.Get(ctx, tenant, locator)
	switch {
	case err != nil:
		return time.Time{}, err
	case !ok:
		return time.Time{}, auth.ErrSecretNotFound
	}
	return view.UpdatedAt.Time(), nil
}

// RefuseUse records a use the sessions module refused at a launch (no grant covers it).
func (v providerSecretVault) RefuseUse(ctx context.Context, tenant model.TenantID, locator string, use auth.SecretUse, reason string) error {
	if v.store == nil {
		return errors.New("provider vault: no secret store")
	}
	return v.store.RefuseUse(ctx, tenant, locator, use, reason)
}

// Revoke destroys the sealed credential. A value that is already gone is success:
// the caller asked for a postcondition, and the postcondition holds.
func (v providerSecretVault) Revoke(
	ctx context.Context,
	actor auth.Principal,
	tenant model.TenantID,
	locator string,
) error {
	if v.store == nil {
		return errors.New("provider vault: no secret store")
	}
	err := v.store.Delete(ctx, actor, tenant, locator)
	if errors.Is(err, auth.ErrSecretNotFound) {
		return nil
	}
	return err
}

// --- the connection probe -----------------------------------------------------

// Probe bounds. They are small on purpose: this is a diagnostic an operator waits
// on with a spinner, not a job. A provider that cannot answer a model list in ten
// seconds is reported as unreachable, which is the honest answer for a console.
const (
	providerProbeTimeout  = 10 * time.Second
	providerProbeBodyCap  = 1 << 20 // 1 MiB of model list is already absurd
	providerProbeMaxHops  = 3
	providerProbeUserData = "olivares-provider-test"
)

// Official endpoints per kind. openai_compatible has none by design: a record of
// that kind carries its own, and assuming one would be assuming somebody's
// deployment.
const (
	anthropicDefaultBase = "https://api.anthropic.com"
	openaiDefaultBase    = "https://api.openai.com"
	xaiDefaultBase       = "https://api.x.ai"
)

// anthropicVersionHeader is the API version the models list is requested under.
// It is pinned rather than omitted because Anthropic's API refuses a request with
// no version, and a refusal for a missing header would be reported to the operator
// as a refused CREDENTIAL, which is the wrong remedy.
const anthropicVersionHeader = "2023-06-01"

// providerProbe asks a provider which models it serves.
//
// Ordinary probes send no completion. Deep explicitly adds three bounded requests
// for a selected self-hosted OpenAI-compatible model.
type providerProbe struct {
	// client, when set, is used as it is (a test's fake transport); otherwise every test
	// connects through a client made for its record's reach (newProviderClient).
	client *http.Client
}

type providerProbeModel struct {
	ID            string          `json:"id"`
	MaxModelLen   json.RawMessage `json:"max_model_len"`
	ContextLength json.RawMessage `json:"context_length"`
}

var newProviderProbe = func() providerProbe { return providerProbe{} }

// clientFor is the client one connection test uses.
func (p providerProbe) clientFor(reach sessions.ProviderReach) *http.Client {
	if p.client != nil {
		return p.client
	}
	return newProviderClient(providerProbeTimeout, providerDialRule{reach: reach})
}

// newProviderClient is the client the engine reaches a provider record's endpoint with: the
// connection test and a model call on the record's key alike. It follows at most
// providerProbeMaxHops redirects, never to another host and never from HTTPS down, and it
// connects only to the addresses rule allows, decided on the concrete address of every
// connection when it is dialed. It keeps no connection between requests: a pooled connection
// is not dialed again, so its address would not be decided again.
func newProviderClient(timeout time.Duration, rule providerDialRule) *http.Client {
	// cli-transport-exempt: this is not the CLI talking to a control plane. `cliTransport`
	// carries the OPERATOR's --ca-cert, --pin-sha256 and --insecure for the one host they
	// chose to trust as their engine; this is the ENGINE reaching a THIRD PARTY the tenant
	// named, over the public web PKI, from inside the server process. Borrowing the
	// operator's pins for it would mean a pin set for their control plane silently decides
	// whether a provider's certificate is acceptable — two different trust questions
	// answered by one anchor. The hardening this path does need is here and not there:
	// a bounded timeout, a redirect cap, a refusal to follow a hop to another host, and the
	// address rule at every dial.
	return &http.Client{
		Timeout:   timeout,
		Transport: newProviderTransport(rule),
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= providerProbeMaxHops {
				return errors.New("too many redirects")
			}
			// A redirect that leaves the host the operator registered would send the
			// credential somewhere else. The Go client already strips Authorization
			// across hosts, and this refuses the hop as well: a silently unauthenticated
			// request to a third host would be reported as a refused credential.
			if len(via) > 0 && req.URL.Host != via[0].URL.Host {
				return fmt.Errorf("refusing a redirect to another host")
			}
			if len(via) > 0 && via[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
				return errors.New("refusing a redirect that downgrades HTTPS")
			}
			return nil
		},
	}
}

// providerDialRule is what one connection to a provider record's endpoint may reach.
type providerDialRule struct {
	reach sessions.ProviderReach
	// local is a call priced as a model server on the organization's own network, at zero:
	// it may reach only a loopback or private address.
	local bool
}

// providerDialRefusal is a connection the rule refused. Its sentence names the rule; it never
// names the address.
type providerDialRefusal struct{ rule string }

func (e *providerDialRefusal) Error() string { return e.rule }

// The rules a connection can be refused by.
const (
	providerDialOwned  = "a person's own provider record may connect to public addresses only"
	providerDialVendor = "this provider record may connect to public addresses only: an internal address is for an administrator's record of a model server on the organization's own network"
	providerDialLocal  = "this record is priced as a model server on the organization's own network, at no cost, but its address is not on that network"
	providerDialAirgap = "this server is in air-gap mode: it connects to a provider only on this server itself or at an address in " + airgap.EnvAirgapAllowCIDRs
	providerDialCloud  = "a provider record never connects to the address where a cloud keeps a server's metadata and credentials"
)

// check decides one concrete address.
func (r providerDialRule) check(ip netip.Addr) error {
	ip = ip.Unmap()
	if egress.MetadataAddress(net.IP(ip.AsSlice())) {
		return &providerDialRefusal{providerDialCloud}
	}
	if r.local && !ip.IsLoopback() && !ip.IsPrivate() {
		return &providerDialRefusal{providerDialLocal}
	}
	if r.reach.Internal || !internalAddress(ip) {
		return nil
	}
	if r.reach.Owned {
		return &providerDialRefusal{providerDialOwned}
	}
	return &providerDialRefusal{providerDialVendor}
}

// internalAddress reports an address that is not on the public internet: loopback, private,
// link-local, multicast, unspecified, the reserved ranges egress classifies, and this
// server's own addresses.
func internalAddress(ip netip.Addr) bool {
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	return egress.ReservedAddress(net.IP(ip.AsSlice())) || serverAddress(ip)
}

// serverAddress reports an address of this server's own interfaces. A server whose
// interfaces cannot be read counts every address as its own: refused, not allowed.
var serverAddress = func(ip netip.Addr) bool {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return true
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok {
			if own, ok := netip.AddrFromSlice(n.IP); ok && own.Unmap() == ip {
				return true
			}
		}
	}
	return false
}

// viaProxy marks a request the transport sends through the environment's proxy: its dial is
// to the proxy, and the endpoint's own addresses were decided before it.
type viaProxy struct{}

// providerTransport applies a dial rule to every connection of a provider call.
type providerTransport struct {
	base *http.Transport
	rule providerDialRule
}

func newProviderTransport(rule providerDialRule) providerTransport {
	base := http.DefaultTransport.(*http.Transport).Clone()
	base.DisableKeepAlives = true
	guarded := &net.Dialer{Timeout: 10 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return &providerDialRefusal{"the provider's address could not be read"}
		}
		ip, err := netip.ParseAddr(host)
		if err != nil {
			return &providerDialRefusal{"the provider's address could not be read"}
		}
		return rule.check(ip)
	}}
	plain := &net.Dialer{Timeout: 10 * time.Second}
	base.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if ctx.Value(viaProxy{}) != nil {
			return plain.DialContext(ctx, network, addr)
		}
		return guarded.DialContext(ctx, network, addr)
	}
	// The dialer above replaced the one the default transport came with, and the air-gap fence
	// with it: put the fence back in front of both ways out.
	return providerTransport{base: airgap.GuardTransport(base), rule: rule}
}

// RoundTrip sends req. Through a proxy the proxy resolves the endpoint, so every address the
// endpoint's name has here is decided first; directly, the dial decides the one it connects to.
// In air-gap mode there is no proxy, and the fence decides every address before the rule does.
func (t providerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.roundTrip(req)
	if errors.Is(err, airgap.ErrAirgapEgressBlocked) {
		return nil, &providerDialRefusal{providerDialAirgap}
	}
	return resp, err
}

func (t providerTransport) roundTrip(req *http.Request) (*http.Response, error) {
	var proxy *url.URL
	if t.base.Proxy != nil {
		var err error
		if proxy, err = t.base.Proxy(req); err != nil {
			return nil, err
		}
	}
	if proxy != nil {
		ips, err := lookupProviderHost(req.Context(), req.URL.Hostname())
		if err != nil {
			return nil, err
		}
		for _, ip := range ips {
			if err := t.rule.check(ip); err != nil {
				return nil, err
			}
		}
		req = req.WithContext(context.WithValue(req.Context(), viaProxy{}, true))
	}
	return t.base.RoundTrip(req)
}

// lookupProviderHost is every address host has here.
func lookupProviderHost(ctx context.Context, host string) ([]netip.Addr, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{ip}, nil
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, &providerDialRefusal{"the provider's address could not be resolved"}
	}
	return ips, nil
}

// modelsURL builds the model-list URL of one kind. Each uses the
// provider's own documented listing path.
func modelsURL(kind, baseURL string) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	switch kind {
	case sessions.ProviderKindGemini:
		if base != "" {
			return "", errors.New("Gemini providers cannot override Google's API address") //nolint:revive,staticcheck // error-strings, ST1005: starts with the proper noun Gemini
		}
		return "https://generativelanguage.googleapis.com/v1beta/models", nil
	case sessions.ProviderKindAnthropic:
		if base == "" {
			base = anthropicDefaultBase
		}
		return base + "/v1/models", nil
	case sessions.ProviderKindOpenAI:
		if base == "" {
			base = openaiDefaultBase
		}
		return base + "/v1/models", nil
	case sessions.ProviderKindXAI:
		if base == "" {
			return xaiDefaultBase + "/v1/models", nil
		}
		// Grok Build is launched on base_url as registered, with its /v1 like the
		// vendor default (providerVendorEndpoints), so the probe asks that address.
		return base + "/models", nil
	case sessions.ProviderKindOpenAICompatible:
		if base == "" {
			return "", errors.New("an openai_compatible provider has no endpoint to test")
		}
		return base + "/models", nil
	}
	return "", fmt.Errorf("unknown provider kind")
}

// authHeaders sets the credential header each kind documents. Anthropic uses
// x-api-key plus a version, unless a preset row says its vendor takes a bearer
// token (auth); the other three are bearer.
func authHeaders(req *http.Request, kind string, auth modelprovider.AuthScheme, key string) {
	switch kind {
	case sessions.ProviderKindGemini:
		req.Header.Set("x-goog-api-key", key)
	case sessions.ProviderKindAnthropic:
		if auth == modelprovider.AuthBearer {
			req.Header.Set("Authorization", "Bearer "+key)
		} else {
			req.Header.Set("x-api-key", key)
		}
		req.Header.Set("anthropic-version", anthropicVersionHeader)
	case sessions.ProviderKindOpenAICompatible:
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
	default:
		req.Header.Set("Authorization", "Bearer "+key)
	}
}

// Probe performs the model-list call and classifies the answer.
//
// The classification is the product of this function, not the model list: 401 and
// 403 are the PROVIDER's verdict on the credential and are reported as a refusal;
// everything else — a timeout, a DNS failure, a 5xx, a body that is not the shape
// the provider documents — is reported as unreachable, because none of them is
// evidence about the key.
func (p providerProbe) Probe(ctx context.Context, req sessions.ProviderProbeRequest) (sessions.ProviderProbeResult, error) {
	return p.ProbeService(ctx, req, "")
}

func (p providerProbe) ProbeService(ctx context.Context, req sessions.ProviderProbeRequest, service string) (sessions.ProviderProbeResult, error) {
	// A service is one row of the preset catalog, and the probe asks only the
	// endpoint that row names, with the credential header it names.
	var row modelprovider.Preset
	if service != "" {
		var ok bool
		if row, ok = modelprovider.LookupPreset(service); !ok || req.Kind != row.Kind || (!row.Local && req.BaseURL != row.BaseURL) {
			return sessions.ProviderProbeResult{}, errors.New("unsupported provider service or endpoint")
		}
	}
	ctx, cancel := context.WithTimeout(ctx, providerProbeTimeout)
	defer cancel()
	if req.Kind == sessions.ProviderKindOllama {
		source := local.NewWithClient(providerMetadataClient{client: p.clientFor(req.Reach)})
		if err := source.Open(ctx, sdk.Config{Settings: map[string]string{"ollama_url": req.BaseURL, "vllm_url": ""}}); err != nil {
			return sessions.ProviderProbeResult{}, err
		}
		defer source.Close(ctx)
		catalog, err := source.Snapshot(ctx)
		if err != nil {
			if refused := (*providerDialRefusal)(nil); errors.As(err, &refused) {
				return sessions.ProviderProbeResult{}, refused
			}
			return sessions.ProviderProbeResult{}, fmt.Errorf("the local model endpoint could not be read")
		}
		models := make([]string, 0, len(catalog.Models))
		for _, model := range catalog.Models {
			models = append(models, model.Ref)
		}
		sort.Strings(models)
		return sessions.ProviderProbeResult{Models: models, Detail: fmt.Sprintf("%d local models listed", len(models))}, nil
	}
	endpoint, err := modelsURL(req.Kind, req.BaseURL)
	if row.ModelsURL != "" {
		endpoint, err = row.ModelsURL, nil
	}
	if err != nil {
		return sessions.ProviderProbeResult{}, err
	}
	client := *p.clientFor(req.Reach)
	if service != "" {
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	var models []string
	var modelMetadata []providerProbeModel
	for page := 0; page < 10; page++ {
		hreq, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return sessions.ProviderProbeResult{}, err
		}
		authHeaders(hreq, req.Kind, row.Auth, req.APIKey)
		hreq.Header.Set("Accept", "application/json")
		hreq.Header.Set("User-Agent", providerProbeUserData+"/"+version)
		resp, err := client.Do(hreq)
		if err != nil {
			// The transport error can embed the URL. It cannot embed the key — the key
			// is a header, never a query parameter, which is why modelsURL builds a path
			// and nothing else. A refusal of the record's address rule says its rule.
			if refused := (*providerDialRefusal)(nil); errors.As(err, &refused) {
				return sessions.ProviderProbeResult{}, refused
			}
			return sessions.ProviderProbeResult{}, fmt.Errorf("the provider endpoint could not be reached")
		}
		switch {
		case service != "" && resp.StatusCode >= 300 && resp.StatusCode < 400:
			_ = resp.Body.Close()
			return sessions.ProviderProbeResult{}, errors.New("provider service redirects are refused")
		case resp.StatusCode == http.StatusUnauthorized, resp.StatusCode == http.StatusForbidden:
			_ = resp.Body.Close()
			return sessions.ProviderProbeResult{}, fmt.Errorf(
				"%w: the provider answered %d for this credential", sessions.ErrProviderRefused, resp.StatusCode)
		case resp.StatusCode == http.StatusNotFound:
			_ = resp.Body.Close()
			// A 404 on a model list is an ENDPOINT answer, not a credential one. An
			// openai_compatible deployment that serves no /v1/models is the common case,
			// and calling it a bad key would send the operator to regenerate one.
			return sessions.ProviderProbeResult{}, fmt.Errorf(
				"the endpoint answered 404 for the model list; the credential was not tested")
		case resp.StatusCode < 200 || resp.StatusCode >= 300:
			_ = resp.Body.Close()
			return sessions.ProviderProbeResult{}, fmt.Errorf("the provider answered %d", resp.StatusCode)
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, providerProbeBodyCap+1))
		_ = resp.Body.Close()
		if err != nil {
			return sessions.ProviderProbeResult{}, fmt.Errorf("the provider's answer could not be read")
		}
		if len(body) > providerProbeBodyCap {
			return sessions.ProviderProbeResult{}, errors.New("the provider model list exceeded its response bound")
		}
		var payload struct {
			Data   []providerProbeModel `json:"data"`
			Models []struct {
				Name    string   `json:"name"`
				Methods []string `json:"supportedGenerationMethods"`
			} `json:"models"`
			NextPageToken string `json:"nextPageToken"`
			HasMore       bool   `json:"has_more"`
			LastID        string `json:"last_id"`
		}
		if json.Unmarshal(body, &payload) != nil || req.Kind == sessions.ProviderKindGemini && payload.Models == nil || req.Kind != sessions.ProviderKindGemini && payload.Data == nil {
			return sessions.ProviderProbeResult{}, errors.New("the provider returned an invalid model list")
		}
		if req.Kind == sessions.ProviderKindGemini {
			for _, md := range payload.Models {
				if !strings.HasPrefix(md.Name, "models/") {
					return sessions.ProviderProbeResult{}, errors.New("the provider returned an invalid model name")
				}
				for _, method := range md.Methods {
					if method == "generateContent" {
						payload.Data = append(payload.Data, providerProbeModel{ID: strings.TrimPrefix(md.Name, "models/")})
						break
					}
				}
			}
			payload.HasMore, payload.LastID = payload.NextPageToken != "", payload.NextPageToken
		}
		for _, md := range payload.Data {
			if !validProviderModelID(md.ID) {
				return sessions.ProviderProbeResult{}, errors.New("the provider returned an invalid model list")
			}
			if req.APIKey != "" && strings.Contains(md.ID, req.APIKey) {
				return sessions.ProviderProbeResult{}, errors.New("the provider returned unsafe model metadata")
			}
			models = append(models, md.ID)
			modelMetadata = append(modelMetadata, md)
		}
		if len(models) > 1000 {
			return sessions.ProviderProbeResult{}, errors.New("the provider model catalog exceeded its model bound")
		}
		if !payload.HasMore {
			sort.Strings(models)
			detail := fmt.Sprintf("%d models listed", len(models))
			if row.KeyCheckURL != "" {
				check, err := http.NewRequestWithContext(ctx, http.MethodGet, row.KeyCheckURL, nil)
				if err != nil {
					return sessions.ProviderProbeResult{}, err
				}
				authHeaders(check, req.Kind, row.Auth, req.APIKey)
				check.Header.Set("Accept", "application/json")
				check.Header.Set("User-Agent", providerProbeUserData+"/"+version)
				answer, err := client.Do(check)
				if err != nil {
					if refused := (*providerDialRefusal)(nil); errors.As(err, &refused) {
						return sessions.ProviderProbeResult{}, refused
					}
					return sessions.ProviderProbeResult{}, errors.New("the provider key endpoint could not be reached")
				}
				_ = answer.Body.Close()
				if answer.StatusCode == http.StatusUnauthorized || answer.StatusCode == http.StatusForbidden {
					return sessions.ProviderProbeResult{}, fmt.Errorf("%w: the provider answered %d for this credential", sessions.ErrProviderRefused, answer.StatusCode)
				}
				if answer.StatusCode != http.StatusOK {
					return sessions.ProviderProbeResult{}, fmt.Errorf("the provider key endpoint answered %d", answer.StatusCode)
				}
			}
			if len(models) == 0 {
				detail = "the provider accepted the credential and listed no models"
			}
			result := sessions.ProviderProbeResult{Models: models, Detail: detail}
			if req.Deep {
				if req.Kind != sessions.ProviderKindOpenAICompatible || service != "" {
					result.Capabilities = &sessions.ProviderCapabilities{Model: req.Model, Detail: "Deep tests require a self-hosted openai_compatible provider."}
					return result, nil
				}
				result.Capabilities, err = p.deepProviderProbe(ctx, req, modelMetadata)
				if err != nil {
					result.Capabilities = &sessions.ProviderCapabilities{Model: req.Model, Detail: "Deep qualification could not be completed; the model list was obtained."}
				}
			}
			return result, nil
		}
		if (req.Kind != sessions.ProviderKindAnthropic && req.Kind != sessions.ProviderKindGemini) || payload.LastID == "" || len(payload.LastID) > 4096 {
			return sessions.ProviderProbeResult{}, errors.New("the provider model list cannot be paged")
		}
		if req.APIKey != "" && strings.Contains(payload.LastID, req.APIKey) {
			return sessions.ProviderProbeResult{}, errors.New("the provider returned unsafe model metadata")
		}
		next, parseErr := url.Parse(endpoint)
		if parseErr != nil {
			return sessions.ProviderProbeResult{}, parseErr
		}
		query := next.Query()
		cursor := "after_id"
		if req.Kind == sessions.ProviderKindGemini {
			cursor = "pageToken"
		}
		if query.Get(cursor) == payload.LastID {
			return sessions.ProviderProbeResult{}, errors.New("the provider model cursor did not advance")
		}
		query.Set(cursor, payload.LastID)
		if req.Kind == sessions.ProviderKindGemini {
			query.Set("pageSize", "100")
		} else {
			query.Set("limit", "100")
		}
		next.RawQuery = query.Encode()
		endpoint = next.String()
	}
	return sessions.ProviderProbeResult{}, errors.New("the provider model catalog exceeded its page bound")
}

func validProviderModelID(id string) bool {
	return id != "" && len(id) <= 200 && strings.IndexFunc(id, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) < 0
}

// providerMetadataClient bounds a native metadata response before the connector
// decodes it. It retains the same timeout, host/redirect policy and auth behavior.
type providerMetadataClient struct{ client *http.Client }

func (c providerMetadataClient) Do(req *http.Request) (*http.Response, error) {
	response, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, providerProbeBodyCap+1))
	if err != nil {
		return nil, err
	}
	if len(body) > providerProbeBodyCap {
		return nil, errors.New("native metadata response exceeds its bound")
	}
	// Validate the native list before the connector fans out metadata reads.
	// Missing/null lists are malformed; an explicit empty list is successful.
	if req.Method == http.MethodGet && strings.HasSuffix(req.URL.Path, "/api/tags") && response.StatusCode >= 200 && response.StatusCode < 300 {
		var catalog struct {
			Models []struct {
				Name string `json:"name"`
			} `json:"models"`
		}
		if json.Unmarshal(body, &catalog) != nil || catalog.Models == nil || len(catalog.Models) > 1000 {
			return nil, errors.New("the provider returned an invalid model list")
		}
		for _, entry := range catalog.Models {
			if !validProviderModelID(entry.Name) {
				return nil, errors.New("the provider returned an invalid model list")
			}
		}
	}
	response.Body = io.NopCloser(bytes.NewReader(body))
	return response, nil
}
