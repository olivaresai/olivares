// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package egress confines a session's network to its resolved provider endpoints.
package egress

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/stripe/goproxy"
	"github.com/stripe/smokescreen/pkg/smokescreen"
	acl "github.com/stripe/smokescreen/pkg/smokescreen/acl/v1"
	"github.com/stripe/smokescreen/pkg/smokescreen/conntrack"

	"github.com/olivaresai/olivares/core/airgap"
	coreegress "github.com/olivaresai/olivares/core/egress"
	"github.com/olivaresai/olivares/modules/sessions/internal/unixsock"
	"github.com/olivaresai/olivares/sdk/netbind"
)

// ReadinessTimeout bounds how long a session's network boundary may take to report that
// it is ready. It is there for a helper that never answers: one that fails closes its pipe
// and is refused at once, so a longer bound costs a healthy host nothing. The helper's
// confined stages each start a copy of the engine and need processor time, which a busy or
// overcommitted host may not give for many seconds: 15 s refused sessions there that were
// only slow. The Codex sandbox check, which runs inside the same boundary, waits as long.
const ReadinessTimeout = 60 * time.Second

// readinessTimeout is ReadinessTimeout. A variable so a test can shorten it.
var readinessTimeout = ReadinessTimeout

const destinationDeniedMessage = "session request denied: the session proxy takes no client-selected upstream proxy, " +
	"and a request it decrypted for the bound provider stays with the bound provider."

const offlineMessage = "session destination denied: this session has no network now (it is not running)."

const listedOnlyMessage = "session destination denied: this program reaches only the hosts listed for it."

// Policy is resolved by the engine, never from a child's proxy environment.
// Controls are existing authenticated HTTP hook/MCP URLs. They grant only
// their exact paths, never a CONNECT tunnel to the engine's API listener.
// PublicOnly admits no loopback or private address for a provider, whatever
// its name resolves to: one that resolves to a reserved address refuses the
// launch. For a vendor's public hosts (VendorPolicy), not a bound provider.
type Policy struct {
	Providers []string
	// PublicProviders are the hosts an administrator listed beside the bound
	// provider, which may itself be a loopback or private endpoint. A listed host
	// that resolves to a reserved address (core/egress ReservedAddress) refuses the
	// launch by name: the proxy's allowed-address list is address-global, so a
	// listed name pinned to an address another destination is allowed at would be
	// admitted. A listed host takes no key check.
	PublicProviders []string
	Controls        []string
	PublicOnly      bool
	// ProviderOffServer is a bound provider (the first of Providers, or a tunnel) that a person
	// added for themselves: one that resolves to this server itself (GrantRefused) refuses the
	// launch. Such a record names its address freely, and the proxy, which runs in the engine,
	// would open the server's own loopback to it. What the engine adds beside it, such as a
	// package registry of the profile, may be on this server as before.
	ProviderOffServer bool `json:",omitempty"`
	// OwnNetwork keeps the container's own runtime network and relays only the
	// engine's loopback Providers and Controls into it over the mounted Unix
	// socket. It adds no proxy variable and no socket filter, and needs no
	// provider. Container launches only.
	OwnNetwork bool `json:",omitempty"`
	// Offline retains the same OS network boundary without granting any endpoint.
	// Local session tools such as Git use it even after the agent has stopped.
	Offline bool
	// Open is a session held to no host: no bound provider and no vendor's hosts, only the
	// organization's network (proxy_open.go) from a namespace of its own, with the socket
	// filter, so this server's own loopback, addresses, metadata services and unix sockets
	// stay out of reach. It needs no provider; what it declares are the engine's own
	// endpoints its tool calls (Controls, Tunnels, an http inference gateway in Providers).
	Open bool `json:",omitempty"`
	// ListedOnly holds the child to the endpoints this policy names. Its proxy refuses every other
	// destination, and its network namespace gets no route (a container, no network), so what does
	// not go through the proxy reaches nothing. It is for a program that was given a list of hosts,
	// such as a local MCP server with egress hosts. A session's own policy leaves it unset: its
	// network is the organisation's (proxy_open.go).
	ListedOnly bool `json:",omitempty"`
	// Tunnels are https endpoints of this engine (its inference gateway) that the session
	// reaches as an opaque tunnel to the address pinned at the proxy's start: never
	// decrypted, so the tool checks the endpoint's certificate itself, as it did on this
	// server's network, and never refused as this server's own address. Only the engine
	// names them, never a child.
	Tunnels []string `json:",omitempty"`
	// Listeners are services of the engine that this session alone reaches, each at its own
	// address on the loopback of the session's network (Policy.Listen, listener.go). They are
	// not endpoints of this server, so they take no room of MaxEndpoints. A copy of the policy
	// for another process (a terminal, a tool's helper) leaves them out.
	Listeners []*Listener `json:",omitempty"`
	// ManagedToolsRoot is the configured root directory owning Olivares-managed tool
	// installations. Container exec stages unwrap managed launchers only under this root.
	ManagedToolsRoot string `json:",omitempty"`
	// RefuseLauncherMismatch makes container exec stages refuse launch with an actionable
	// error when an Olivares launcher points to an unrecognized vendor script.
	RefuseLauncherMismatch bool `json:",omitempty"`
	// LoopbackPorts and Loopback chose, up to 1.0.5, which sessions reached their own
	// loopback without the proxy. Every session does now (sessionLoopback), and nothing sets
	// or reads them. They stay because an engine of those releases that still runs while an
	// update replaces its binary sends them, and this binary knows every field such an engine
	// sends (CheckHelperSpec); the supervisor itself would ignore them.
	LoopbackPorts []int `json:",omitempty"`
	Loopback      bool  `json:",omitempty"`
	// CredentialSHA256 is the digest of the one credential the session presents to
	// its bound endpoint: its session token when ProviderKey is set, else the key it
	// holds. All zero means no credential is checked. Only the first provider, the
	// bound endpoint, is checked: later ones (package registries) take their own
	// credentials. It and OnRefusal stay out of the helper's JSON, which travels in argv.
	CredentialSHA256 [sha256.Size]byte `json:"-"`
	// ProviderKey is the organization's provider key, held by the server: the session
	// holds a token of its own (the credential CredentialSHA256 names) and the proxy puts
	// this key in place of it, in a credential header only, on a request whose decrypted
	// URL and Host name the bound endpoint (a CONNECT's TLS name must match its CONNECT
	// authority; a request may name the bound endpoint inside another destination's
	// tunnel, and its key still goes only to the bound endpoint). A request that carries
	// the token anywhere else, or in a URL, is refused and reported; TRACE to the bound
	// endpoint is refused, and an answer whose headers carry the key is replaced by 502.
	// The proxy runs in the engine, so the key is handed to it in memory and never
	// crosses a process boundary: it is not in the helper's JSON, arguments or
	// environment. The proxy clears its own copy when it closes.
	ProviderKey []byte `json:"-"`
	// Secrets are the secrets that agents use which a grant gives this session's launcher
	// (SecretDoor). They stay out of the helper's JSON, as ProviderKey does.
	Secrets []SecretDoor `json:"-"`
	// Resolver answers the proxy's one lookup of each destination when it starts; nil is
	// this server's own resolver. It stays in the engine, as OnRefusal does: a test gives
	// fixed answers, so that no test's verdict depends on the host's DNS.
	Resolver smokescreen.Resolver `json:"-"`
	// OnRefusal is told of a request refused for carrying another key. An error
	// means the report was not kept; the next refusal of that host and header
	// reports again.
	OnRefusal func(Refusal) error `json:"-"`
	// Granted are the destinations a person approved for the run after the proxy
	// refused them, each "scheme://host:port" with https, http or ssh. They take
	// only the room the endpoints above leave and are never key-checked. A grant
	// that is malformed, overlaps another destination, names loopback by address
	// or as localhost, or whose address pinned at the proxy's start GrantRefused
	// names (or that does not resolve) is left out; it never fails the launch.
	Granted []string `json:",omitempty"`
	// ControlDial, when set, carries only the declared Controls addresses. A remote
	// node uses it for central PEP/MCP relay connections; providers never use it.
	ControlDial func(context.Context, string, string) (net.Conn, error) `json:"-"`
	// Relayed are the Providers and PublicProviders that a session on another node reaches
	// through the server that started it, never from its node (RelayProvider): that server puts
	// its key in place of the session's token and decides on each request. The bound provider is
	// one of them, or there is none.
	Relayed []string `json:",omitempty"`
	// ProviderDial connects a session on another node to the proxy that relays its Relayed
	// hosts. The server that starts the session gets it from RelayProvider, and its node sets
	// one that reaches that server over the node's own connection to it.
	ProviderDial func(context.Context) (net.Conn, error) `json:"-"`
	// KeyFile is where PrepareContainer writes the proxy's key for the container's relay, which
	// reads it there: a file that does not exist yet, in a directory no other session is
	// granted (the run's own directory under the data directory), which the caller mounts in
	// the container read-only. Empty writes it beside the sockets (a launch with no run
	// directory). It stays out of the helper's JSON; the path the relay reads travels there.
	KeyFile string `json:"-"`
	// PassThrough is a session that keeps this server's network: no namespace and no
	// socket filter, only the proxy variables of its environment point at this proxy, on a
	// loopback port that serves the run's own processes only (StartPassThrough, passthrough.go). A
	// destination the policy does not declare is carried as is, so the session reaches
	// what it reached without the proxy; the declared ones keep their handling (a granted
	// secret is added at its declared host), and the Controls are refused through it.
	PassThrough bool `json:"-"`
	// Upstream is the proxy this server goes out through (coreegress.UpstreamFromEnv): what the
	// policy does not list goes through it where it names one for the destination, and never to
	// this server itself (proxy_upstream.go). Nil dials every such destination direct. The child is
	// never told of it: it reaches the session's proxy only.
	Upstream *coreegress.Upstream `json:"-"`
	// FromRun answers, for a pass-through proxy, whether the client end of a connection to it
	// (client; server is the proxy's own end) is held by one of the run's own processes: nil
	// admits it. The launch sets it from the run's origin, which asks the kernel; it may wait
	// for the run's first process to be reported, within ctx. A pass-through proxy without it
	// is not started. Like the other functions here, it stays out of the helper's JSON.
	FromRun func(ctx context.Context, client, server netip.AddrPort) error `json:"-"`
	// Origin is the run's stamp: the proxy puts it in OriginHeader on every request it
	// carries to one of the Controls, and removes that header from every other request, so
	// the engine's session endpoints know which run a request came through. It is a secret
	// of the engine and stays out of the helper's JSON, as ProviderKey does. Empty stamps
	// nothing (a terminal's proxy, a Git command's), and the header is removed all the same.
	Origin string `json:"-"`
	// OnResponseHeaders, when set, receives a clone of upstream response headers for
	// non-control provider traffic so the engine can observe vendor rate-limit and quota
	// headers without reading response bodies or credentials. It stays in memory in the
	// engine and never crosses into the helper's JSON.
	OnResponseHeaders func(host string, headers http.Header) `json:"-"`
	// UseModel, when set, is asked for each request to a provider with the model the
	// request names ("" when it names none the proxy can read), and a refusal is answered
	// to the session instead of the provider (model_use.go): the organization's source
	// bindings decide each request, not only the launch. It stays in the engine.
	UseModel func(ctx context.Context, model string) error `json:"-"`
	// OnTLSError, when set, is notified when an upstream HTTPS request fails TLS
	// certificate verification against the server's trust store (receiving only the
	// destination host and a safe static verification reason, never credentials).
	OnTLSError func(host, detail string) `json:"-"`
	// ContentInspector, when set with Mode != off, inspects outbound keyed provider requests
	// strictly before ProviderKey credential substitution (dlp_hook.go). Nil or off leaves
	// request handling unchanged with zero buffering overhead. Stays in the engine.
	ContentInspector EgressContentInspector `json:"-"`
	// ResponseInspector, when set, wraps keyed provider responses after credential
	// scrubbing so streaming detokenization or response inspection can plug in cleanly
	// without rewriting proxy.go. Stays in the engine.
	ResponseInspector ResponseStreamInspector `json:"-"`
}

// OpensNetwork reports whether a child under p reaches the organisation's network and not only the
// endpoints p names: through its proxy (proxy_open.go), and by the route of its own namespace
// (route_linux.go) or of its container. Whatever gives a child a network asks it here.
func (p Policy) OpensNetwork() bool { return !p.Offline && !p.ListedOnly }

// OriginHeader is the header a session's proxy stamps with its run's Origin on a request to
// the engine's control endpoints (the session MCP endpoint among them).
const OriginHeader = "Olivares-Session-Origin"

// Closed reports whether the policy names the hosts its session is for: its provider's or its
// vendor's, and what the launch adds to them. A session with no policy, an Open one, and one that
// keeps a network this policy does not give it have no such list. Every caller that asks whether a
// session's network is closed asks here: that a policy exists says nothing, since every session on
// this server has one. What becomes of a destination off the list is the proxy's (proxy_open.go).
func (p *Policy) Closed() bool {
	return p != nil && !p.Open && !p.OwnNetwork && !p.PassThrough
}

// VendorPolicy holds a session on a tool's own sign-in to its vendor's hosts: the
// first is the tool's API, the rest the hosts it also calls. They are public names,
// so one that resolves to a reserved address refuses the launch. The policy has its
// own copies, so a launch that adds to it never writes the caller's table.
func VendorPolicy(hosts []string) *Policy {
	return &Policy{Providers: slices.Clone(hosts[:1]), PublicProviders: slices.Clone(hosts[1:]), PublicOnly: true}
}

// MaxEndpoints bounds a policy: the provider, up to three hook and session
// relays, eight registries and four declared hosts on https and on ssh (1+3+8+8).
// A workspace's approved push remotes and a run's destination grants take what room is left.
const MaxEndpoints = 20

// schemeTunnel is the scheme of a destination from Policy.Tunnels: like ssh, a raw TCP
// tunnel that is never decrypted, to an engine endpoint the policy names.
const schemeTunnel = "tunnel"

type destination struct {
	granted    bool // a run-scoped grant (Policy.Granted)
	host, port string
	scheme     string // http, https, or ssh and tunnel: a raw TCP tunnel, never decrypted
	control    bool
	provider   bool // declared in Policy.Providers (never receives a granted secret)
	public     bool
	listed     bool // an administrator-listed host (Policy.PublicProviders)
	relayed    bool // reached through the server that started the session (Policy.Relayed)
	keyed      bool // only the session's own key is forwarded here
	offServer  bool // never this server itself (Policy.ProviderOffServer)
	secret     bool // a secret's stand-in is replaced by its value here (Policy.Secrets)
	secretOnly bool // a destination only because a secret declares it
	paths      map[string]bool
}

func (d destination) address() string { return net.JoinHostPort(d.host, d.port) }

func destinations(p Policy) ([]destination, error) {
	if p.ListedOnly && (p.Open || p.OwnNetwork || p.PassThrough) {
		return nil, errors.New("session egress held to its listed hosts cannot have another network")
	}
	declared := len(p.Providers) + len(p.PublicProviders) + len(p.Controls) + len(p.Tunnels)
	if p.Offline {
		if declared != 0 {
			return nil, errors.New("offline session egress cannot grant endpoints")
		}
		return nil, nil
	}
	if len(p.Providers) == 0 && !p.OwnNetwork && !p.PassThrough && !p.Open || declared > MaxEndpoints {
		return nil, errors.New("session egress requires a bounded provider endpoint list")
	}
	if len(p.Secrets) > MaxSecretDoors {
		return nil, errors.New("session egress requires a bounded list of secret addresses")
	}
	var out []destination
	for _, group := range []struct {
		urls                   []string
		control, public, bound bool // bound: its first URL is the session's bound provider
		listed                 bool
	}{{p.Providers, false, p.PublicOnly, true, false}, {p.PublicProviders, false, true, false, true}, {p.Controls, true, false, false, false}} {
		for i, raw := range group.urls {
			u, err := url.Parse(raw)
			if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "ssh") {
				return nil, errors.New("session egress endpoint is invalid")
			}
			// An opaque tunnel is only for a host an administrator listed.
			if u.Scheme == "ssh" && !group.listed {
				return nil, errors.New("session ssh endpoint must be a listed host")
			}
			host := strings.ToLower(u.Hostname())
			if strings.ContainsAny(host, "*%\\\r\n\x00") {
				return nil, errors.New("session egress endpoint host is invalid")
			}
			port := u.Port()
			if port == "" {
				port = map[string]string{"http": "80", "https": "443", "ssh": "22"}[u.Scheme]
			}
			n, err := strconv.Atoi(port)
			if err != nil || n < 1 || n > 65535 {
				return nil, errors.New("session egress endpoint port is invalid")
			}
			d := destination{host: host, port: strconv.Itoa(n), scheme: u.Scheme, control: group.control, provider: group.bound, public: group.public, listed: group.listed,
				relayed:   !group.control && slices.Contains(p.Relayed, raw),
				offServer: group.bound && i == 0 && p.ProviderOffServer,
				keyed:     group.bound && i == 0 && p.CredentialSHA256 != ([sha256.Size]byte{})}
			if group.control {
				// The owned PEP listener is plaintext loopback; opening TLS CONNECT
				// here would lose the HTTP path boundary.
				ip := net.ParseIP(host)
				if u.Scheme != "http" || ip == nil || !ip.IsLoopback() {
					return nil, errors.New("session control relay requires an HTTP loopback endpoint")
				}
				path := u.EscapedPath()
				if path == "" {
					path = "/"
				}
				if path != "/" && path != "/permission-prompt" && path != "/session/mcp" {
					return nil, errors.New("session control relay path is invalid")
				}
				d.paths = map[string]bool{path: true}
			}
			merged := false
			for i := range out {
				if out[i].address() != d.address() {
					continue
				}
				if out[i].control != d.control || out[i].scheme != d.scheme {
					return nil, errors.New("session provider and control endpoints overlap")
				}
				for path := range d.paths {
					out[i].paths[path] = true
				}
				out[i].keyed = out[i].keyed || d.keyed
				out[i].provider = out[i].provider || d.provider
				out[i].relayed = out[i].relayed || d.relayed
				out[i].offServer = out[i].offServer || d.offServer
				merged = true
			}
			if !merged {
				out = append(out, d)
			}
		}
	}
	for _, raw := range p.Tunnels {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return nil, errors.New("session egress tunnel is invalid")
		}
		host := strings.ToLower(u.Hostname())
		if strings.ContainsAny(host, "*%\\\r\n\x00") {
			return nil, errors.New("session egress tunnel host is invalid")
		}
		port := u.Port()
		if port == "" {
			port = "443"
		}
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return nil, errors.New("session egress tunnel port is invalid")
		}
		d := destination{host: host, port: strconv.Itoa(n), scheme: schemeTunnel, offServer: p.ProviderOffServer}
		if i := slices.IndexFunc(out, func(o destination) bool { return o.address() == d.address() }); i >= 0 {
			if out[i].scheme != schemeTunnel {
				return nil, errors.New("session tunnel and another endpoint overlap")
			}
			continue
		}
		out = append(out, d)
	}
	out = withSecrets(out, p)
	return withGrants(out, p.Granted, MaxEndpoints-declared), nil
}

// withGrants adds up to room grants after the policy's own destinations,
// leaving out any it cannot take (Policy.Granted).
func withGrants(out []destination, grants []string, room int) []destination {
	for _, raw := range grants {
		if room <= 0 {
			break
		}
		u, err := url.Parse(raw)
		if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") ||
			(u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "ssh") {
			continue
		}
		host, port := strings.ToLower(u.Hostname()), u.Port()
		n, err := strconv.Atoi(port)
		if host == "" || host == "localhost" || strings.ContainsAny(host, "*%\\\r\n\x00") || err != nil || n < 1 || n > 65535 {
			continue
		}
		if ip := net.ParseIP(host); ip != nil && GrantRefused([]net.IP{ip}) != "" {
			continue
		}
		d := destination{granted: true, host: host, port: strconv.Itoa(n), scheme: u.Scheme}
		if slices.ContainsFunc(out, func(o destination) bool { return o.address() == d.address() }) {
			continue
		}
		out = append(out, d)
		room--
	}
	return out
}

// OffServerRule ends the refusal of a person's own provider that is on this server itself
// (Policy.ProviderOffServer) with what the person can do.
const OffServerRule = "a provider that you add for yourself never reaches this server itself. " +
	"An administrator adds a model server that runs on this server"

// GrantRefused says why a destination that resolves to ips is never granted, or
// "" when it may be: loopback, link-local, an address that names no single host,
// a cloud metadata service (metadataAddrs), or an address of this server itself (the
// engine's own listeners). Private LAN addresses may be granted. When the server's own addresses
// cannot be listed, nothing is granted: it cannot be shown not to be one of them.
func GrantRefused(ips []net.IP) string { return grantRefused(ips, net.InterfaceAddrs) }

// grantRefused is GrantRefused with the server's address inventory given.
func grantRefused(ips []net.IP, inventory func() ([]net.Addr, error)) string {
	var own []net.Addr
	var ownErr error
	listed := false
	for _, ip := range ips {
		switch {
		case ip.IsLoopback():
			return "it resolves to the loopback interface"
		case ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast():
			return "it resolves to a link-local address"
		case ip.IsUnspecified() || ip.IsMulticast():
			return "it resolves to an address that names no single host"
		case coreegress.MetadataAddress(ip):
			return "it resolves to a cloud metadata service"
		}
		if !listed {
			own, ownErr = inventory()
			listed = true
		}
		if ownErr != nil {
			return "the server's own addresses cannot be listed, so it cannot be shown not to resolve to this server itself"
		}
		for _, addr := range own {
			if n, ok := addr.(*net.IPNet); ok && n.IP.Equal(ip) {
				return "it resolves to this server itself"
			}
		}
	}
	return ""
}

type proxy struct {
	dir, socket string
	// key is what every connection to socket presents first (relay_key.go). It is held in
	// memory: the session's network helper gets it on a pipe, a container's relay from the
	// file PrepareContainer writes where Policy.KeyFile names.
	key         string
	keylessOnce sync.Once
	// origin is stamped on the requests this proxy carries to a control (Policy.Origin).
	origin            string
	onResponseHeaders func(host string, headers http.Header)
	onTLSError        func(host, detail string)
	// useModel decides the model of each request to a provider (Policy.UseModel).
	useModel func(ctx context.Context, model string) error
	// contentInspector inspects outbound provider requests before credential swap (Policy.ContentInspector).
	contentInspector EgressContentInspector
	// responseInspector wraps non-control provider responses after credential scrubbing (Policy.ResponseInspector).
	responseInspector ResponseStreamInspector
	guard             *credentialGuard
	// openDial reaches a destination the policy does not list (proxy_open.go); openRT is the
	// transport of the plain requests sent there.
	openDial func(ctx context.Context, network, address string) (net.Conn, error)
	openOnce sync.Once
	openRT   http.RoundTripper
	open     bool
	// upstream is the server's own way out for those destinations, nil when it has none
	// (proxy_upstream.go); upstreamRT is the transport of the plain requests sent to it.
	upstream     *openUpstream
	upstreamOnce sync.Once
	upstreamRT   http.RoundTripper
	// unlisted answers a destination the policy does not list when the network is not open.
	unlisted string
	// listeners are the engine's services for this session, by address (Policy.Listeners).
	listeners map[string]*Listener
	// relayRT carries the requests to the relayed destinations (provider_relay.go).
	relayRT http.RoundTripper
	// destinations are those the proxy serves: the policy's, with the grants
	// whose pinned addresses GrantRefused names left out.
	destinations []destination
	server       *http.Server
	transport    *http.Transport
	caPEM        []byte
	tlsConfig    *tls.Config
	controlDial  func(context.Context, string, string) (net.Conn, error)
	// tunnelDial dials a declared ssh host at an address pinned at launch.
	tunnelDial func(ctx context.Context, host, port string) (net.Conn, error)
	// passThrough is the proxy of a session that keeps this server's network
	// (Policy.PassThrough, passthrough.go): it listens on a loopback TCP port, serves only a
	// connection fromRun admits, and carries a destination the policy does not declare as is.
	passTransport *http.Transport
	passThrough   bool
	fromRun       func(ctx context.Context, client, server netip.AddrPort) error
	addr          string
	// core is the request handler without the run's check: a CONNECT tunnel's inner requests
	// come through it, the tunnel's own connection having been admitted.
	core        http.Handler
	mu          sync.Mutex
	closed      bool
	connections map[*trackedConn]bool
	done        chan struct{}
	// closeRoute closes the descriptor socket was bound through (listenUnix).
	closeRoute func()
}

// Track both accepted sockets and outbound tunnels: net/http does not close
// hijacked CONNECT connections during Server.Close.
type trackedConn struct {
	net.Conn
	owner *proxy
}

func (c *trackedConn) Close() error {
	err := c.Conn.Close()
	c.owner.mu.Lock()
	delete(c.owner.connections, c)
	c.owner.mu.Unlock()
	return err
}
func (p *proxy) track(c net.Conn) (net.Conn, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		_ = c.Close()
		return nil, net.ErrClosed
	}
	t := &trackedConn{Conn: c, owner: p}
	p.connections[t] = true
	return t, nil
}

type trackedListener struct {
	net.Listener
	owner *proxy
}

func (l trackedListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return l.owner.track(&keyedConn{Conn: c, owner: l.owner})
}

func withControlDial(dial func(context.Context, string, string) (net.Conn, error)) proxyOption {
	return func(p *proxy) { p.controlDial = dial }
}

// withOrigin makes the proxy stamp origin on the requests it carries to a control.
func withOrigin(origin string) proxyOption {
	return func(p *proxy) { p.origin = origin }
}

// withResponseHeaders observes upstream response headers on non-control provider traffic.
func withResponseHeaders(fn func(host string, headers http.Header)) proxyOption {
	return func(p *proxy) { p.onResponseHeaders = fn }
}

// withContentInspector attaches a request content inspector strictly before ProviderKey swap.
func withContentInspector(inspector EgressContentInspector) proxyOption {
	return func(p *proxy) { p.contentInspector = inspector }
}

// withResponseInspector attaches a streaming response inspector after ProviderKey scrubbing.
func withResponseInspector(inspector ResponseStreamInspector) proxyOption {
	return func(p *proxy) { p.responseInspector = inspector }
}

// withOpenNetwork passes the destinations the policy does not list (proxy_open.go), for a policy
// that opens the organisation's network (Policy.OpensNetwork).
func withOpenNetwork(open bool) proxyOption {
	return func(p *proxy) { p.open = open }
}

// runtimeBase is where a session's proxy keeps its working directory (its sockets and its
// route; the relay key travels on a pipe FD for host sessions or in Policy.KeyFile under the
// run's directory for container sessions, and is written beside the socket only when a caller
// leaves Policy.KeyFile empty — see relay_key.go and container_linux.go): the engine's own
// runtime directory, which systemd creates for its unit (RuntimeDirectory=olivares,
// $RUNTIME_DIRECTORY) and no age cleaner reaches. Under /tmp, systemd-tmpfiles-clean removes a
// directory a long-lived session still uses. A unit with more than one runtime directory names
// them all; the engine's is the one called olivares. Where no unit runs the engine (its
// container image), it is the root the composition root names (UseRuntimeRoot, in the data
// directory), else $TMPDIR, as before. "" is $TMPDIR (os.MkdirTemp).
func runtimeBase() string {
	for _, dir := range filepath.SplitList(os.Getenv("RUNTIME_DIRECTORY")) {
		if filepath.Base(dir) == "olivares" && filepath.IsAbs(dir) {
			return dir
		}
	}
	if root := runtimeRoot.Load(); root != nil {
		return *root
	}
	return ""
}

// RuntimeBase returns the engine's configured runtime directory for session proxies
// ($RUNTIME_DIRECTORY entry named "olivares", else UseRuntimeRoot), or "" when none is set.
func RuntimeBase() string { return runtimeBase() }

// runtimeRoot is the directory the composition root names for the proxies' working directories
// where the engine has no runtime directory of its own (UseRuntimeRoot).
var runtimeRoot atomic.Pointer[string]

// UseRuntimeRoot names root, which must exist, as the directory every session proxy of this process
// keeps its working directory in when the engine has no runtime directory of its own (its container
// image). A session's process init shows the session its own TMPDIR at /tmp, which hides whatever
// of the host's /tmp the launch does not hand it: the session's network helper, which reaches its
// proxy by the path of that working directory, must find it outside /tmp. The release it returns
// puts back the root it replaced, unless a later call has set another one since.
func UseRuntimeRoot(root string) (release func()) {
	mine := &root
	before := runtimeRoot.Swap(mine)
	return func() { runtimeRoot.CompareAndSwap(mine, before) }
}

// working are the working directories of this process's proxies: a sweep of their root leaves them
// alone. Its lock is held while one is made, so no sweep meets one whose name is not here yet.
var working = struct {
	sync.Mutex
	dirs map[string]bool
}{dirs: map[string]bool{}}

func makeWorkingDir(base string) (string, error) {
	working.Lock()
	defer working.Unlock()
	dir, err := os.MkdirTemp(base, "eg-")
	if err == nil {
		working.dirs[filepath.Clean(dir)] = true
	}
	return dir, err
}

func removeWorkingDir(dir string) {
	_ = os.RemoveAll(dir)
	working.Lock()
	defer working.Unlock()
	delete(working.dirs, filepath.Clean(dir))
}

func workingHere(dir string) bool {
	working.Lock()
	defer working.Unlock()
	return working.dirs[filepath.Clean(dir)]
}

// SweepRuntimeRoot removes the proxies' working directories (eg-*) a previous engine left in the root
// UseRuntimeRoot names, when that root is where this process's proxies go: an engine that ended
// without closing its proxies leaves their sockets and relay keys there, where no age cleaner
// reaches. The engine calls it while it holds the data directory. A session the engine resumed as it
// started may already have its proxy there, and keeps it.
func SweepRuntimeRoot() error {
	root := runtimeRoot.Load()
	if root == nil || runtimeBase() != *root {
		return nil
	}
	entries, err := os.ReadDir(*root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		dir := filepath.Join(*root, e.Name())
		if e.IsDir() && strings.HasPrefix(e.Name(), "eg-") && !workingHere(dir) { // ReadDir's type is the entry's own: a link is no directory
			errs = append(errs, os.RemoveAll(dir))
		}
	}
	return errors.Join(errs...)
}

// RuntimeRoot is the directory a session proxy this process starts now keeps its working directory
// in (runtimeBase, else $TMPDIR). A launch in a network boundary keeps it in its view (sessions'
// privateTemp), since its network helper dials its proxy there by path.
func RuntimeRoot() string {
	if base := runtimeBase(); base != "" {
		return base
	}
	return os.TempDir()
}

func startProxy(ctx context.Context, ds []destination, opts ...proxyOption) (*proxy, error) {
	return startProxyWithResolver(ctx, ds, net.DefaultResolver, opts...)
}

// startPolicyProxy starts the proxy of policy's destinations ds, resolving them with the
// policy's Resolver, else this server's own.
func startPolicyProxy(ctx context.Context, policy Policy, ds []destination, opts ...proxyOption) (*proxy, error) {
	if policy.OnResponseHeaders != nil {
		opts = append(opts, withResponseHeaders(policy.OnResponseHeaders))
	}
	if policy.UseModel != nil {
		opts = append(opts, func(p *proxy) { p.useModel = policy.UseModel })
	}
	if policy.OnTLSError != nil {
		opts = append(opts, func(p *proxy) { p.onTLSError = policy.OnTLSError })
	}
	if policy.ContentInspector != nil {
		opts = append(opts, withContentInspector(policy.ContentInspector))
	}
	if policy.ResponseInspector != nil {
		opts = append(opts, withResponseInspector(policy.ResponseInspector))
	}
	if policy.ListedOnly {
		opts = append(opts, func(p *proxy) { p.unlisted = listedOnlyMessage })
	}
	if policy.ProviderDial != nil {
		opts = append(opts, withProviderDial(policy.ProviderDial))
	} else if len(policy.Relayed) > 0 {
		return nil, errors.New("session egress has no connection to the server that relays its provider")
	}
	opts = append(opts, withListeners(policy.Listeners))
	if policy.Upstream != nil {
		opts = append(opts, withUpstream(policy.Upstream, hostGuardSource(), net.DefaultResolver))
	}
	if policy.Resolver != nil {
		return startProxyWithResolver(ctx, ds, policy.Resolver, opts...)
	}
	return startProxy(ctx, ds, opts...)
}

// HostLookupTimeout bounds the lookup of one name when a session starts. A resolver waits 5 s for an
// answer and then asks again, so the second answer fits: one lost packet does not refuse the session.
const HostLookupTimeout = 12 * time.Second

// Resolve in the engine namespace once. The proxy never follows later DNS
// changes, and private addresses are granted only for the selected host/port.
type pinnedResolver map[string][]net.IP

func (p pinnedResolver) LookupIP(_ context.Context, _ string, host string) ([]net.IP, error) {
	ips := p[strings.ToLower(host)]
	// Smokescreen rechecks each literal failover address against its own IP
	// classifier. Only addresses pinned at launch can enter that path.
	if ip := net.ParseIP(host); len(ips) == 0 && ip != nil {
		for _, pinned := range p {
			for _, candidate := range pinned {
				if candidate.Equal(ip) {
					return []net.IP{ip}, nil
				}
			}
		}
	}
	if len(ips) == 0 {
		return nil, errors.New("session destination has no pinned address")
	}
	return ips, nil
}

func (p pinnedResolver) LookupPort(ctx context.Context, network, service string) (int, error) {
	return net.DefaultResolver.LookupPort(ctx, network, service)
}

func startProxyWithResolver(ctx context.Context, ds []destination, resolver smokescreen.Resolver, opts ...proxyOption) (*proxy, error) {
	return startProxyWithDialer(ctx, ds, resolver, func(ctx context.Context, network, address string, timeout time.Duration) (net.Conn, error) {
		return (&net.Dialer{Timeout: timeout}).DialContext(ctx, network, address)
	}, append([]proxyOption{withOpenDial(dialOffHost(hostGuardSource()))}, opts...)...)
}

// withOpenDial sets how the proxy reaches a destination its policy does not list.
func withOpenDial(dial func(ctx context.Context, network, address string) (net.Conn, error)) proxyOption {
	return func(p *proxy) { p.openDial = dial }
}

func startProxyWithDialer(ctx context.Context, ds []destination, resolver smokescreen.Resolver, dial func(context.Context, string, string, time.Duration) (net.Conn, error), opts ...proxyOption) (*proxy, error) {
	// In air-gap mode the fence decides every address this proxy connects to: the provider the
	// session is bound to and the hosts its policy lists as much as any other.
	direct := dial
	dial = func(ctx context.Context, network, address string, timeout time.Duration) (net.Conn, error) {
		return airgap.GuardDialer(func(ctx context.Context, network, address string) (net.Conn, error) {
			return direct(ctx, network, address, timeout)
		})(ctx, network, address)
	}
	pins := pinnedResolver{}
	var hosts, local []string
	kept := make([]destination, 0, len(ds))
	for _, d := range ds {
		if d.relayed {
			// Its server resolves it and decides on its addresses.
			kept = append(kept, d)
			continue
		}
		ips, ok := pins[d.host]
		if !ok {
			lookup, cancel := context.WithTimeout(ctx, HostLookupTimeout)
			var err error
			ips, err = resolver.LookupIP(lookup, "ip", d.host)
			cancel()
			if (d.granted || d.secretOnly) && (err != nil || len(ips) == 0 || GrantRefused(ips) != "") {
				// Checked on the very addresses pinned here: no second lookup.
				continue
			}
			if err != nil || len(ips) == 0 {
				return nil, fmt.Errorf("session provider DNS resolution failed for %s", d.host)
			}
			// Prefer IPv4 when both are returned, matching local tool defaults.
			sort.SliceStable(ips, func(i, j int) bool { return ips[i].To4() != nil && ips[j].To4() == nil })
			pins[d.host] = ips
		} else if (d.granted || d.secretOnly) && GrantRefused(ips) != "" {
			continue
		}
		if d.secret && GrantRefused(ips) != "" {
			// Another destination of the session that is also a secret's address: it stays
			// what it was, and no secret is added there.
			d.secret = false
		}
		if d.offServer {
			if why := GrantRefused(ips); why != "" {
				return nil, fmt.Errorf("the provider's address %s: %s, and %s", d.host, why, OffServerRule)
			}
		}
		// Nothing the policy names opens a cloud metadata service, whatever its name resolves to. A
		// tunnel is an endpoint of the engine, which may be on this server itself; it never opens the
		// server's own link either.
		for _, ip := range ips {
			if a, ok := netip.AddrFromSlice(ip); ok {
				if why := (networkGuard{}).refuses(a); why == refusedMetadata || why == refusedLinkLocal && d.scheme == schemeTunnel {
					return nil, fmt.Errorf("session egress endpoint %s resolves to %s", d.host, why)
				}
			}
		}
		kept = append(kept, d)
		// A public-only name (a listed host, or a provider of a policy held to a
		// vendor's public hosts) at a reserved address refuses the launch: the allowed
		// addresses are global to the session, so a grant on the organization's network
		// would otherwise admit that name there.
		if d.listed || d.public {
			for _, ip := range ips {
				if coreegress.ReservedAddress(ip) {
					return nil, fmt.Errorf("session egress host %s resolves to a non-public address (%s)", d.host, ip)
				}
			}
		}
		hosts = append(hosts, d.host)
		for _, ip := range ips {
			if !d.public && (ip.IsLoopback() || ip.IsPrivate()) {
				local = append(local, net.JoinHostPort(ip.String(), d.port))
			}
		}
	}
	ds = kept
	base := runtimeBase()
	if base != "" {
		// The root UseRuntimeRoot names is made by the first proxy that needs it: a command that
		// boots the engine and starts none leaves nothing in the data directory.
		if err := os.MkdirAll(base, 0o700); err != nil {
			return nil, err
		}
	}
	dir, err := makeWorkingDir(base)
	if err != nil {
		return nil, err
	}
	p := &proxy{dir: dir, socket: filepath.Join(dir, "proxy.sock"), destinations: ds, unlisted: offlineMessage, connections: make(map[*trackedConn]bool), done: make(chan struct{})}
	p.openDial = func(ctx context.Context, network, address string) (net.Conn, error) {
		return dial(ctx, network, address, openDialTimeout)
	}
	for _, opt := range opts {
		opt(p)
	}
	p.openDial = airgap.GuardDialer(p.openDial)
	if p.key, err = newKey(); err != nil {
		removeWorkingDir(dir)
		return nil, err
	}
	var l net.Listener
	closeRoute := func() {}
	if p.passThrough {
		// The child keeps this server's network, so it reaches its proxy on a loopback
		// port; the credential every request presents is what keeps other processes out.
		tcp, err := netbind.Listen(ctx, "tcp", "127.0.0.1:0", netbind.Policy{Component: "sessions", Purpose: "pass-through session egress proxy"})
		if err != nil {
			removeWorkingDir(dir)
			return nil, fmt.Errorf("session proxy: %w", err)
		}
		l, p.addr, p.socket = tcp, tcp.Addr().String(), ""
	} else {
		unixL, route, err := listenUnix(ctx, p.socket, "private egress proxy")
		if err != nil {
			removeWorkingDir(dir)
			var tooLong *unixsock.TooLong
			if errors.As(err, &tooLong) {
				err = fmt.Errorf("session proxy %w", err)
			}
			return nil, err
		}
		l, closeRoute = unixL, route
	}
	p.closeRoute = closeRoute
	fail := func() { _ = l.Close(); closeRoute(); removeWorkingDir(dir) }
	if !p.passThrough {
		if err := os.Chmod(p.socket, 0o600); err != nil {
			fail()
			return nil, err
		}
	}
	config := smokescreen.NewConfig()
	config.Resolver = pins
	config.Log.SetOutput(io.Discard) // no URLs, headers or credentials in proxy logs
	config.ConnectTimeout = 5 * time.Second
	config.IdleTimeout = 5 * time.Minute
	config.ShuttingDown.Store(false)
	config.ConnTracker = conntrack.NewTracker(config.IdleTimeout, config.MetricsClient, config.Log, config.ShuttingDown, nil)
	config.RoleFromRequest = func(*http.Request) (string, error) { return "session", nil }
	config.EgressACL = &acl.ACL{Rules: map[string]acl.Rule{"session": {Policy: acl.Enforce, DomainGlobs: hosts}}}
	if err := config.SetAllowAddresses(local); err != nil {
		fail()
		return nil, err
	}
	controlAddresses := map[string]bool{}
	for _, d := range ds {
		if d.control {
			controlAddresses[net.JoinHostPort(net.ParseIP(d.host).String(), d.port)] = true
		}
	}
	if p.passThrough {
		p.passTransport = newPassThroughTransport(controlAddresses)
	}
	p.tunnelDial = func(call context.Context, host, port string) (net.Conn, error) {
		// Only addresses pinned at launch, which a listed host has checked against
		// the reserved ranges; never DNS again.
		ips := pins[strings.ToLower(host)]
		if len(ips) == 0 {
			return nil, errors.New("session destination has no pinned address")
		}
		var last error
		for _, ip := range ips {
			attempt, cancel := context.WithTimeout(call, config.ConnectTimeout/time.Duration(len(ips)))
			c, err := dial(attempt, "tcp", net.JoinHostPort(ip.String(), port), config.ConnectTimeout)
			cancel()
			if err == nil {
				return p.track(c)
			}
			last = err
			if call.Err() != nil {
				break
			}
		}
		return nil, last
	}
	config.ProxyDialTimeout = func(call context.Context, network, address string, timeout time.Duration) (net.Conn, error) {
		dialControl := p.controlDial != nil && controlAddresses[address]
		if dialControl {
			c, err := p.controlDial(call, network, address)
			if err != nil {
				return nil, err
			}
			return p.track(c)
		}
		c, err := dial(call, network, address, timeout)
		if err != nil {
			return nil, err
		}
		return p.track(c)
	}
	p.caPEM, p.tlsConfig, err = sessionTLS(ds)
	if err != nil {
		fail()
		return nil, err
	}
	config.PostDecisionRequestHandler = func(r *http.Request) error {
		// Keep the authority check at smokescreen's forwarding boundary too;
		// decrypted requests must never reopen an opaque channel.
		if r.Header.Get("X-Upstream-Https-Proxy") != "" || r.Header.Get("Upgrade") != "" ||
			(r.Method == http.MethodConnect && r.URL.Scheme != "") || !requestAllowed(r, ds) {
			return errors.New(destinationDeniedMessage) //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
		}
		return nil
	}
	upstream := smokescreen.BuildProxy(config)
	// Reuse smokescreen's checked dial for every candidate; never call the raw
	// dialer for an alternate IP or redo DNS after session creation.
	checkedDial := upstream.Tr.DialContext
	upstream.Tr.DialContext = func(call context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		ips := pins[strings.ToLower(host)]
		if len(ips) == 0 {
			return nil, errors.New("session destination has no pinned address")
		}
		var last error
		for _, ip := range ips {
			attempt, cancel := context.WithTimeout(call, config.ConnectTimeout/time.Duration(len(ips)))
			c, err := checkedDial(attempt, network, net.JoinHostPort(ip.String(), port))
			cancel()
			if err == nil {
				return c, nil
			}
			last = err
			if call.Err() != nil {
				break
			}
		}
		return nil, last
	}
	upstream.Logger = log.New(io.Discard, "", 0)
	// goproxy copies an answer's body and drops the copy's error (it only logs it): an
	// answer the endpoint's side broke off mid-stream would reach the session as a whole
	// one. Each body records how its reading ended (upstreamRead), for serve to tell. An answer
	// the proxy reads is opened first (openAnswer).
	upstream.OnResponse().DoFunc(func(resp *http.Response, ctx *goproxy.ProxyCtx) *http.Response {
		if resp != nil && resp.Body != nil && ctx != nil && ctx.Req != nil {
			if ctx.Req.Context().Value(readableAnswerKey{}) != nil {
				openAnswer(resp)
			}
			if read, ok := ctx.Req.Context().Value(upstreamReadKey{}).(*upstreamRead); ok {
				resp.Body = &recordedBody{ReadCloser: resp.Body, read: read}
			}
		}
		return resp
	})
	upstream.Tr.Proxy = nil
	upstream.ConnectDial = nil
	upstream.Tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	p.transport = upstream.Tr
	var serve func(w http.ResponseWriter, r *http.Request, decrypted bool)
	serve = func(w http.ResponseWriter, r *http.Request, decrypted bool) {
		if r.Method != http.MethodConnect {
			// The session's request body goes on to the endpoint while its answer comes back:
			// an endpoint may answer, and the answer stream to the session, before the request
			// has all gone (a model streams while a tool still uploads). Go's HTTP/1 server
			// otherwise stops the body once the answer is flushed, the transport then closes
			// the endpoint's connection mid-answer, and goproxy ends the answer as if whole
			// (GitHub's runner: race-full 47192760209, modules-sessions#a).
			_ = http.NewResponseController(w).EnableFullDuplex()
		}
		// Never honor a client-selected upstream proxy or permit Host/URL
		// disagreement to choose a second destination.
		if r.Header.Get("X-Upstream-Https-Proxy") != "" {
			http.Error(w, destinationDeniedMessage, http.StatusForbidden)
			return
		}
		d, allowed := allowedDestination(r, ds)
		if p.passThrough && d.control {
			// The engine's control endpoints are reached directly (NO_PROXY), never
			// through the pass-through: a request for one here is refused, not carried.
			http.Error(w, destinationDeniedMessage, http.StatusForbidden)
			return
		}
		if !allowed {
			if decrypted {
				http.Error(w, destinationDeniedMessage, http.StatusForbidden)
				return
			}
			// A client that tunnels plaintext http:// traffic to a declared
			// destination via HTTP CONNECT (RFC 9110 §9.3.6, e.g. Node.js undici
			// ProxyAgent) is terminated here and every inner HTTP/1.1 request is
			// inspected through serve(..., true). This keeps path, method, bearer,
			// origin-stamping, held-key swapping, and scrubbing invariants intact
			// without opening a raw TCP tunnel or falling through to serveOpen.
			if target, ok := plainHTTPConnectDestination(r, ds); ok {
				if p.passThrough && target.control {
					http.Error(w, destinationDeniedMessage, http.StatusForbidden)
					return
				}
				if r.Header.Get("Upgrade") != "" {
					http.Error(w, destinationDeniedMessage, http.StatusForbidden)
					return
				}
				p.serveHTTPConnect(w, r, http.HandlerFunc(func(w http.ResponseWriter, inner *http.Request) {
					serve(w, inner, true)
				}))
				return
			}
			if p.passThrough {
				// The session keeps this server's network (passthrough.go): a destination the
				// policy does not declare is carried as is.
				p.servePassThrough(w, r)
				return
			}
			if p.open {
				// The network is the organisation's (proxy_open.go): a destination the policy does
				// not list is passed through, never decrypted, never given the key.
				p.serveOpen(w, r)
				return
			}
			// An offline session (a stopped session's own Git) reaches nothing, and a program held
			// to its listed hosts nothing else.
			http.Error(w, p.unlisted, http.StatusForbidden)
			return
		}
		if r.Header.Get("Upgrade") != "" {
			http.Error(w, destinationDeniedMessage, http.StatusForbidden)
			return
		}
		// The run's stamp reaches the engine's control endpoints only from this proxy:
		// a request that carries one is never forwarded with it, anywhere.
		r.Header.Del(OriginHeader)
		if d.control && p.origin != "" {
			r.Header.Set(OriginHeader, p.origin)
		}
		if r.Method == http.MethodConnect {
			if d.scheme == "ssh" || d.scheme == schemeTunnel {
				p.serveTunnel(w, r)
				return
			}
			p.serveConnect(w, r, http.HandlerFunc(func(w http.ResponseWriter, inner *http.Request) {
				serve(w, inner, true)
			}))
			return
		}
		if d.relayed {
			p.serveRelayed(w, r)
			return
		}
		// A secret that agents use: its stand-in is replaced by the value at the secret's
		// own address after the grant was asked, and refused anywhere else.
		if p.guard != nil && p.serveSecret(w, r, d, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			serveUpstream(upstream, w, r)
		})) {
			return
		}
		// A provider accepts any key; only the session's own is forwarded to it, and
		// a session token is replaced by the key the server holds, there and only
		// there. The decrypted request of a CONNECT tunnel passes through here too.
		if !d.control && p.useModel != nil && !p.modelAllowed(w, r) {
			return
		}
		var respMeta ResponseStreamContext
		if d.keyed && p.contentInspector != nil && !p.inspectContent(w, r, d, &respMeta) {
			return
		}
		respWriter := w
		if !d.control && p.onResponseHeaders != nil {
			respWriter = p.observeResponseHeaders(w, d.host)
		}
		if p.guard != nil && d.keyed {
			if header, token := p.guard.foreign(r); header != "" {
				p.guard.refuse(d.host, header, token)
				http.Error(w, "session credential denied", http.StatusForbidden)
				return
			}
			key, held := p.guard.heldKey()
			if held && strings.EqualFold(r.Method, http.MethodTrace) {
				// A TRACE answer repeats the request (RFC 9110 9.3.8), and this proxy is
				// the party that writes the key into it. Any letter case: a server that
				// folds method names answers "trace" as TRACE.
				http.Error(w, "session request denied: TRACE to the provider is not forwarded", http.StatusForbidden)
				return
			}
			token := p.guard.swap(r)
			if held {
				var respStream ResponseStreamWriter
				respWriter, respStream = p.wrapResponseStream(r, d, respMeta, respWriter)
				// The answer is read for the key in every form the proxy knows it (keyAnswerWriter),
				// so it must arrive whole and as text: a part of it could hold a part of the key,
				// which no form matches.
				r = askReadable(r)
				answer := &keyAnswerWriter{streamingWriter: streamingWriter{respWriter}, scrub: newAnswerScrubber(answerForms(key, token))}
				serveUpstream(upstream, answer, r)
				answer.finish()
				if respStream != nil {
					respStream.Finish()
				}
				return
			}
		} else if p.guard != nil {
			if header := p.guard.carriesToken(r); header != "" {
				p.guard.refuse(d.host, header, true)
				http.Error(w, "session credential denied", http.StatusForbidden)
				return
			}
		}
		if d.secret {
			p.serveSecretDestinationUpstream(upstream, respWriter, r, d)
			return
		}
		var respStream ResponseStreamWriter
		respWriter, respStream = p.wrapResponseStream(r, d, respMeta, respWriter)
		if respStream != nil {
			r = askReadable(r)
		}
		serveUpstream(upstream, streamingWriter{respWriter}, r)
		if respStream != nil {
			respStream.Finish()
		}
	}
	p.server = &http.Server{ReadHeaderTimeout: 5 * time.Second, IdleTimeout: time.Minute, ErrorLog: log.New(io.Discard, "", 0),
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			serve(w, r, false)
		}),
	}
	p.core = p.server.Handler
	var listener net.Listener = trackedListener{l, p}
	if p.passThrough {
		p.server.Handler = p.requireRunPeer(p.core)
		p.server.ConnContext = connAdmission
		listener = plainListener{l, p}
	}
	go func() { defer close(p.done); _ = p.server.Serve(listener) }()
	go func() {
		select {
		case <-ctx.Done():
			p.close()
		case <-p.done:
		}
	}()
	return p, nil
}

// upstreamReadKey carries, in the request a session sent, the record of how reading the
// endpoint's answer to it ended (upstreamRead).
type upstreamReadKey struct{}

// upstreamRead is the first error reading an answer's body met, other than its end.
type upstreamRead struct {
	mu  sync.Mutex
	err error
}

func (u *upstreamRead) failed() error {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.err
}

// recordedBody is an answer's body that records the first error its reading meets.
type recordedBody struct {
	io.ReadCloser
	read *upstreamRead
}

func (b *recordedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		b.read.mu.Lock()
		if b.read.err == nil {
			b.read.err = err
		}
		b.read.mu.Unlock()
	}
	return n, err
}

// serveUpstream carries r to its endpoint and its answer to w. When reading the answer broke
// off before its end, the session's answer is aborted (net/http's ErrAbortHandler: the
// connection closes without the end of the body), so the session sees an answer that was cut,
// never a shorter one that looks whole. A caller that holds the end of the answer back
// (keyAnswerWriter.finish, secretAnswerWriter.finish) never reaches it then. Every answer the
// proxy carries through goproxy goes through here: a provider's, with or without its key, and
// a secret's address's.
func serveUpstream(upstream http.Handler, w http.ResponseWriter, r *http.Request) {
	read := &upstreamRead{}
	upstream.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), upstreamReadKey{}, read)))
	if read.failed() != nil {
		panic(http.ErrAbortHandler)
	}
}

// informational reports a status that comes before the answer: any 1xx but 101, which is an
// answer. The writers that carry an answer to the session drop it. They settle what they read,
// redact and flush at the first status they are given, so that has to be the answer's.
func informational(status int) bool {
	return status >= 100 && status <= 199 && status != http.StatusSwitchingProtocols
}

// goproxy copies HTTP response bodies without flushing; model and MCP event
// streams must reach the client before the upstream closes the response.
type streamingWriter struct{ http.ResponseWriter }

func (w streamingWriter) WriteHeader(status int) {
	if informational(status) {
		return
	}
	w.ResponseWriter.WriteHeader(status)
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}
func (w streamingWriter) Write(b []byte) (int, error) {
	n, err := w.ResponseWriter.Write(b)
	if err == nil {
		err = http.NewResponseController(w.ResponseWriter).Flush()
	}
	return n, err
}

func (p *proxy) observeResponseHeaders(w http.ResponseWriter, host string) http.ResponseWriter {
	if p == nil || p.onResponseHeaders == nil {
		return w
	}
	return &responseHeaderObserver{ResponseWriter: w, host: host, fn: p.onResponseHeaders}
}

type responseHeaderObserver struct {
	http.ResponseWriter
	host     string
	fn       func(host string, headers http.Header)
	observed bool
}

func (o *responseHeaderObserver) Unwrap() http.ResponseWriter { return o.ResponseWriter }

func (o *responseHeaderObserver) observe() {
	if o.observed || o.fn == nil {
		return
	}
	o.observed = true
	o.fn(o.host, o.Header().Clone())
}

func (o *responseHeaderObserver) WriteHeader(status int) {
	o.observe()
	o.ResponseWriter.WriteHeader(status)
}

func (o *responseHeaderObserver) Write(b []byte) (int, error) {
	o.observe()
	return o.ResponseWriter.Write(b)
}

// keyAnswerWriter hands the session the bound endpoint's answer to a request the proxy put
// the key in, with the session's token in place of every form of the key in the body as it
// streams (answerScrubber: as it is, base64 and URL-encoded): an endpoint that echoes the
// request's credential (an error page, a debug route, a gateway on the organization's
// network) gives the session back only the token, which is worth nothing outside this
// proxy. It refuses, with 502 and none of the answer, what it cannot hand on that way: an
// answer whose headers carry any form of the key (a redirect's Location, an echoed header,
// a header's name), and a body it cannot read for the key: one in an encoding the proxy did not
// ask for, or in more than one (askReadable asks for gzip and openAnswer opens it), and a range
// of bytes. The proxy's own 500, the transport's error when it cannot read the endpoint's
// answer, is scrubbed the same way.
type keyAnswerWriter struct {
	streamingWriter
	scrub                *answerScrubber
	wroteHeader, refused bool
}

// errAnswerRefused stops the copy of an answer whose headers carried the key.
var errAnswerRefused = errors.New("session answer refused: it carried the provider key")

func (w *keyAnswerWriter) WriteHeader(status int) {
	if w.wroteHeader || informational(status) {
		return
	}
	w.wroteHeader = true
	header := w.Header()
	message := ""
	for name, values := range header {
		// Go has already rewritten each header name to its canonical letter case, so a key
		// echoed as a name is matched without regard to case.
		if slices.ContainsFunc(w.scrub.forms, func(f answerForm) bool {
			return strings.Contains(strings.ToLower(name), strings.ToLower(string(f.value)))
		}) {
			message = "session answer denied: the provider's answer carried its key\n"
		}
		for _, value := range values {
			if slices.ContainsFunc(w.scrub.forms, func(f answerForm) bool { return strings.Contains(value, string(f.value)) }) {
				message = "session answer denied: the provider's answer carried its key\n"
			}
		}
	}
	// The encoding's name and the range are the endpoint's text and are not repeated.
	if message == "" && len(encodings(header)) > 0 {
		message = "session answer denied: the provider's answer is encoded in a way the server did not ask for, so it cannot be read for its key\n"
	}
	if message == "" && byteRange(status, header) {
		message = "session answer denied: the provider's answer is a range of bytes the server did not ask for, so it cannot be read for its key\n"
	}
	if message == "" {
		// The token and the key differ in length.
		header.Del("Content-Length")
		w.streamingWriter.WriteHeader(status)
		return
	}
	w.refused = true
	clear(header)
	header.Set("Content-Type", "text/plain; charset=utf-8")
	header.Set("X-Content-Type-Options", "nosniff")
	w.streamingWriter.WriteHeader(http.StatusBadGateway)
	_, _ = io.WriteString(w.ResponseWriter, message)
}

func (w *keyAnswerWriter) Write(b []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if w.refused {
		return 0, errAnswerRefused
	}
	if out := w.scrub.next(b); len(out) > 0 {
		if _, err := w.streamingWriter.Write(out); err != nil {
			return 0, err
		}
	}
	return len(b), nil
}

// keyStartKept is the longest start of a form of the key that the end of an answer hands on
// as it is: a few bytes that only happen to begin like the key are text.
const keyStartKept = 3

// finish hands on what the scrubber held back at the end of the body. The body may end, or
// its copy stop, inside the key: what was held then is the key's start, which the session never
// gets (endWithoutStarts), the token's same start goes in its place.
func (w *keyAnswerWriter) finish() {
	if !w.wroteHeader || w.refused {
		return
	}
	if out := w.scrub.endWithoutStarts(keyStartKept); len(out) > 0 {
		_, _ = w.streamingWriter.Write(out)
	}
}

func requestAllowed(r *http.Request, ds []destination) bool {
	_, ok := allowedDestination(r, ds)
	return ok
}

// allowedDestination is the destination the request may reach, if any.
func allowedDestination(r *http.Request, ds []destination) (destination, bool) {
	u := r.URL
	if r.Method == http.MethodConnect {
		u = &url.URL{Scheme: "https", Host: r.Host}
	}
	port := u.Port()
	if port == "" {
		port = "80"
		if u.Scheme == "https" {
			port = "443"
		}
	}
	for _, d := range ds {
		if !strings.EqualFold(u.Hostname(), d.host) || port != d.port {
			continue
		}
		authority := &url.URL{Scheme: u.Scheme, Host: r.Host}
		authorityPort := authority.Port()
		if authorityPort == "" {
			authorityPort = "80"
			if u.Scheme == "https" {
				authorityPort = "443"
			}
		}
		if !strings.EqualFold(authority.Hostname(), d.host) || authorityPort != d.port {
			return destination{}, false
		}
		if !d.control {
			if r.Method == http.MethodConnect {
				return d, d.scheme == "https" || d.scheme == "ssh" || d.scheme == schemeTunnel
			}
			// ssh and a tunnel are tunnels, not HTTP origins, even in an absolute URL.
			return d, d.scheme != "ssh" && d.scheme != schemeTunnel && u.Scheme == d.scheme
		}
		return d, r.Method != http.MethodConnect && u.Scheme == "http" && d.paths[u.EscapedPath()] &&
			(r.Method == "GET" || r.Method == "POST" || r.Method == "DELETE") &&
			strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ")
	}
	return destination{}, false
}

// plainHTTPConnectDestination reports whether a CONNECT request names a declared
// plaintext HTTP destination (an engine control endpoint such as /session/mcp, or a
// declared http:// provider).
func plainHTTPConnectDestination(r *http.Request, ds []destination) (destination, bool) {
	if r.Method != http.MethodConnect {
		return destination{}, false
	}
	host, port, err := net.SplitHostPort(r.Host)
	if err != nil || host == "" || port == "" {
		return destination{}, false
	}
	if r.URL != nil && r.URL.Host != "" && !strings.EqualFold(r.URL.Host, r.Host) {
		return destination{}, false
	}
	for _, d := range ds {
		if d.scheme == "http" && strings.EqualFold(host, d.host) && port == d.port {
			return d, true
		}
	}
	return destination{}, false
}

// serveTunnel carries an admitted CONNECT to a declared ssh host, or to one of the
// policy's Tunnels, as raw bytes. Nothing is decrypted: the host, its port and the
// address pinned at launch are the whole policy.
func (p *proxy) serveTunnel(w http.ResponseWriter, r *http.Request) {
	host, port, err := net.SplitHostPort(r.Host)
	if err != nil {
		http.Error(w, destinationDeniedMessage, http.StatusForbidden)
		return
	}
	upstream, err := p.tunnelDial(r.Context(), host, port)
	if err != nil {
		http.Error(w, "session destination unavailable", http.StatusBadGateway)
		return
	}
	defer upstream.Close()
	client, buffered, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer client.Close()
	if _, err := buffered.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	if err := buffered.Flush(); err != nil {
		return
	}
	done := make(chan struct{})
	go func() { _, _ = io.Copy(upstream, buffered.Reader); _ = upstream.Close(); close(done) }()
	_, _ = io.Copy(client, upstream)
	_ = client.Close()
	_ = upstream.Close()
	<-done
}

func (p *proxy) close() {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	var cs []*trackedConn
	for c := range p.connections {
		cs = append(cs, c)
	}
	p.mu.Unlock()
	_ = p.server.Close()
	p.transport.CloseIdleConnections()
	if p.passTransport != nil {
		p.passTransport.CloseIdleConnections()
	}
	for _, c := range cs {
		_ = c.Close()
	}
	<-p.done // Serve has closed the listener
	p.closeRoute()
	p.guard.forget()
	removeWorkingDir(p.dir)
}

// listenUnix binds a unix socket at socket, through unixsock.Route when its path is over the
// limit; the socket stays where it is, with the mode its caller gives it. done closes the
// route's descriptor: the caller holds it until the listener is closed. The listener unlinks
// only its own path when it closes, never a /proc/self/fd route, whose descriptor may by then
// stand for another directory: such a socket goes with its directory.
func listenUnix(ctx context.Context, socket, purpose string) (*net.UnixListener, func(), error) {
	route, done, err := unixsock.Route(socket)
	if err != nil {
		return nil, nil, err
	}
	raw, err := netbind.Listen(ctx, "unix", route, netbind.Policy{Component: "sessions", Purpose: purpose})
	if err != nil {
		done()
		return nil, nil, err
	}
	l := raw.(*net.UnixListener)
	l.SetUnlinkOnClose(route == socket)
	return l, done, nil
}

// HostBoundaryPresentRemedy is the remedy of a boundary that failed on a host that gives the engine
// unprivileged user and network namespaces and Landlock: the reason before it is the cause.
const HostBoundaryPresentRemedy = "this host gives the engine user and network namespaces and Landlock, so they are not the cause; " +
	"the engine's log says more: sudo journalctl -u olivares"
