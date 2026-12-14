// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/olivaresai/olivares/core/egress"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secret"
	"github.com/olivaresai/olivares/core/store"
)

var (
	ErrMCPGatewayInvalid     = errors.New("invalid MCP gateway configuration")
	ErrMCPGatewayFileOwned   = errors.New("MCP gateway configuration is owned by the operator file")
	ErrMCPGatewayUnavailable = errors.New("MCP gateway configuration unavailable")
	// ErrMCPGatewayNameTaken is a conflict: a tenant has one server per name, so
	// a second one is refused and never replaces or joins the first.
	ErrMCPGatewayNameTaken = errors.New("MCP server name is already in use")
)

const mcpGatewayRosterName = "mcp-gateway"
const mcpGatewayRosterKind = "olivares.mcp-gateway"
const mcpGatewayRosterKey = "gateway_json"

// MCPGatewayConfig uses the existing auth-partition configuration repository's
// business-tenant scope. It is NOT an observation source: the runtime reconciler
// reads only GlobalSourceScope, and generic console source CRUD authors only that
// global scope. Module repositories cannot reach the auth partition.
type MCPGatewayConfig struct {
	SessionTools bool               `json:"session_tools"`
	Servers      []MCPGatewayServer `json:"servers"`
}

type MCPGatewayTrust struct {
	Resource string          `json:"resource"`
	Issuer   string          `json:"issuer"`
	JWKSURL  string          `json:"jwks_url,omitempty"`
	JWKS     json.RawMessage `json:"jwks,omitempty"`
}

type MCPGatewayToolPolicy struct {
	Name          string `json:"name"`
	RequiredScope string `json:"required_scope"`
	Destructive   bool   `json:"destructive"`
}

type MCPGatewayTool struct {
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint"`
	ReadOnly    bool   `json:"read_only,omitempty"`
}

type MCPGatewayProbe struct {
	State    string           `json:"state"`
	TestedAt string           `json:"tested_at,omitempty"`
	Tools    []MCPGatewayTool `json:"tools"`
	// Reason says why an "unreachable" test failed, so the console can name the next step:
	// Remote connection class, or process_start/process_exit for local servers.
	// Detail is the redacted last stderr line or OS error for a local failure.
	Reason     string `json:"reason,omitempty"`
	Detail     string `json:"detail,omitempty"`
	HTTPStatus int    `json:"http_status,omitempty"`
}

// Input contains references and public trust anchors only. Discovery is an
// observation; AllowedTools is a separate administrator-authored policy.
// EgressHosts confines a command server's network to these HTTPS hosts (host or
// host:port); empty keeps the network of the launch the command runs next to.
type MCPGatewayServerInput struct {
	Name          string            `json:"name"`
	Transport     string            `json:"transport"`
	URL           string            `json:"url"`
	Command       string            `json:"command,omitempty"`
	Args          []string          `json:"args,omitempty"`
	Env           map[string]string `json:"env,omitempty"`
	EnvSecretRefs map[string]string `json:"env_secret_refs,omitempty"`
	CredentialRef string            `json:"credential_ref,omitempty"`
	EgressCIDRs   []string          `json:"egress_cidrs"`
	EgressHosts   []string          `json:"egress_hosts,omitempty"`
	// Targets names who the server reaches: nodes of the skills assignment tree (a
	// session sees it when one of them is a target of its run), a person (the
	// sessions that person started) or a group (the sessions its members started).
	// A write that omits the field keeps the stored targets.
	Targets []MCPGatewayTarget `json:"targets,omitempty"`
	// Reach is said, never implied: its one value, "everyone", makes the server reach
	// every session of the tenant. With neither a reach nor a target the server
	// reaches no session, and a reach together with targets is refused. A write
	// that omits the field keeps the stored reach, unless it names targets: that
	// list, even empty, is then the whole reach.
	Reach string `json:"reach,omitempty"`
	// Pin runs a local server from one tool installed through a catalog
	// declaration; the engine fills its command and executable digest from the
	// verified install, and a launch whose executable differs refuses to start.
	// A write that omits it keeps the stored pin unless it changes the command.
	Pin          *MCPGatewayPin         `json:"pin,omitempty"`
	Trust        MCPGatewayTrust        `json:"trust"`
	AllowedTools []MCPGatewayToolPolicy `json:"allowed_tools"`
	Enabled      bool                   `json:"enabled"`
}

// MCPReachEveryone is the one value of a server's reach: every session of the tenant.
const MCPReachEveryone = "everyone"

// MCPTargetUser and MCPTargetGroup are the target kinds that name people: an account,
// and a group of accounts whose membership is asked each time a session lists or
// calls. The other kinds name the run, not who started it.
const (
	MCPTargetUser  = "user"
	MCPTargetGroup = "group"
)

// MCPGatewayTarget names a stored node of the skills assignment tree, in the
// skills module's own shape (workspace, folder, template, agent_group, agent
// or session), or a person or a group of people (user, group), by its stored
// identifier.
type MCPGatewayTarget struct {
	Kind string `json:"target_kind"`
	ID   string `json:"target_id"`
}

// MCPGatewayPin is a catalog-declared tool at an exact version and the SHA-256
// of its installed executable (olivares tool install --from).
type MCPGatewayPin struct {
	Program string `json:"program"`
	Version string `json:"version"`
	SHA256  string `json:"sha256,omitempty"`
}

var mcpPinProgram = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
var mcpPinVersion = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+-]{0,63}$`)

var mcpTargetKinds = map[string]bool{"workspace": true, "folder": true, "template": true, "agent_group": true, "agent": true, "session": true, MCPTargetUser: true, MCPTargetGroup: true}

type MCPGatewayServer struct {
	MCPGatewayServerInput
	ID    string          `json:"id"`
	Probe MCPGatewayProbe `json:"probe"`
	// ReachFromUpgrade marks a server the upgrade to 1.0 found without a target: it
	// keeps reaching every session, as it did, and nobody has chosen that yet. The
	// first write that states a reach or names targets removes the mark.
	ReachFromUpgrade bool `json:"reach_from_upgrade,omitempty"`
	// Response-only catalog hints, never tool authority. A snapshot supplies a
	// non-nil pointer even for an empty proposal; stored configuration omits it.
	ProposedAllow *[]string `json:"proposed_allow,omitempty"`
}

// MCPGatewayTargetKind describes a new target choice, never stored configuration.
type MCPGatewayTargetKind struct {
	Kind    string `json:"kind"`
	Offered bool   `json:"offered"`
	Edition string `json:"edition,omitempty"`
}

// MCPGatewayTargetKinds returns, sorted, the kinds accepted by the write validator: every
// kind a server's target may name, which the offboarding walk accounts for when a person
// leaves (cmd/olivares offboarding_walk_test.go).
func MCPGatewayTargetKinds() []string {
	return slices.Sorted(maps.Keys(mcpTargetKinds))
}

type MCPGatewaySnapshot struct {
	TargetKinds []MCPGatewayTargetKind `json:"target_kinds,omitempty"`
	MCPGatewayConfig
	Version         int64             `json:"version"`
	Source          string            `json:"source"`
	ReadOnly        bool              `json:"read_only"`
	SessionEndpoint string            `json:"session_endpoint"`
	Governance      map[string]string `json:"governance"`
}

type MCPGatewayStore struct{ st store.Store }

func NewMCPGatewayStore(st store.Store) *MCPGatewayStore { return &MCPGatewayStore{st: st} }

func mcpGatewayTenant(tenant model.TenantID) error {
	parsed, err := model.ParseTenantID(tenant.String())
	if err != nil || parsed.IsZero() || parsed == model.SystemTenantID || parsed != tenant {
		return ErrMCPGatewayInvalid
	}
	return nil
}

func (s *MCPGatewayStore) load(ctx context.Context, tenant model.TenantID) (model.SourceDef, MCPGatewayConfig, error) {
	if err := mcpGatewayTenant(tenant); err != nil {
		return model.SourceDef{}, MCPGatewayConfig{}, err
	}
	row, found, err := NewSourceStore(s.st).Get(ctx, tenant, mcpGatewayRosterName)
	if err != nil {
		return row, MCPGatewayConfig{}, err
	}
	if !found {
		return row, MCPGatewayConfig{Servers: []MCPGatewayServer{}, SessionTools: true}, nil
	}
	cfg, err := decodeMCPGatewayRoster(row, tenant)
	return row, cfg, err
}

// decodeMCPGatewayRoster reads tenant's stored roster row, refusing any row this file did not
// write (ErrMCPGatewayUnavailable): a roster that does not read reaches no session.
func decodeMCPGatewayRoster(row model.SourceDef, tenant model.TenantID) (MCPGatewayConfig, error) {
	cfg := MCPGatewayConfig{Servers: []MCPGatewayServer{}}
	if row.Scope != tenant || row.Tenant != tenant.String() || row.Kind != mcpGatewayRosterKind || row.Enabled || row.Plugin != nil || len(row.Config) != 1 {
		return cfg, ErrMCPGatewayUnavailable
	}
	raw := row.Config[mcpGatewayRosterKey]
	if len(raw) == 0 || len(raw) > 256<<10 {
		return cfg, ErrMCPGatewayUnavailable
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return cfg, ErrMCPGatewayUnavailable
	}
	if dec.Decode(new(any)) != io.EOF {
		return cfg, ErrMCPGatewayUnavailable
	}
	if len(cfg.Servers) > 32 {
		return cfg, ErrMCPGatewayUnavailable
	}
	ids := map[string]bool{}
	for i, server := range cfg.Servers {
		cfg.Servers[i].ProposedAllow = nil
		id, err := model.ParseID(server.ID)
		if err != nil || id.IsZero() || id.String() != server.ID || ids[server.ID] || validateMCPGatewayServer(server.MCPGatewayServerInput) != nil {
			return cfg, ErrMCPGatewayUnavailable
		}
		if server.Enabled && (server.Probe.State != "ok" || !mcpGatewayTrustComplete(server.Trust)) {
			return cfg, ErrMCPGatewayUnavailable
		}
		if !validMCPGatewayProbe(server.Probe, true) {
			return cfg, ErrMCPGatewayUnavailable
		}
		ids[server.ID] = true
	}
	if cfg.Servers == nil {
		cfg.Servers = []MCPGatewayServer{}
	}
	return cfg, nil
}

func (s *MCPGatewayStore) Get(ctx context.Context, tenant model.TenantID) (MCPGatewaySnapshot, error) {
	row, cfg, err := s.load(ctx, tenant)
	return mcpGatewaySnapshot(cfg, row.Version), err
}

func mcpGatewaySnapshot(cfg MCPGatewayConfig, version int64) MCPGatewaySnapshot {
	// Keep the derived proposal out of the persisted roster. Only the current
	// successful catalog contributes names; its declarations prove no safety.
	cfg.Servers = slices.Clone(cfg.Servers)
	for i, server := range cfg.Servers {
		proposal := []string{}
		if server.Probe.State == "ok" {
			for _, tool := range server.Probe.Tools {
				if tool.ReadOnly {
					proposal = append(proposal, tool.Name)
				}
			}
		}
		cfg.Servers[i].ProposedAllow = &proposal
	}
	return MCPGatewaySnapshot{MCPGatewayConfig: cfg, Version: version, Source: "store", SessionEndpoint: "/session/mcp"}
}

// mutate reads the CAS version and publishes config plus semantic audit atomically.
// Repository.Update checks the same version at the SQL write, so a competing
// writer after this read cannot overwrite the winner.
func (s *MCPGatewayStore) mutate(ctx context.Context, actor Principal, tenant model.TenantID, version int64, action, id string, change func(*MCPGatewayConfig) error, extra ...map[string]any) (MCPGatewaySnapshot, error) {
	row, cfg, err := s.load(ctx, tenant)
	if err != nil {
		return MCPGatewaySnapshot{}, err
	}
	if version < 0 || row.Version != version {
		return MCPGatewaySnapshot{}, store.ErrConflict
	}
	if err := change(&cfg); err != nil {
		return MCPGatewaySnapshot{}, err
	}
	raw, err := json.Marshal(cfg)
	if err != nil || len(raw) > 256<<10 {
		return MCPGatewaySnapshot{}, ErrMCPGatewayInvalid
	}
	if row.ID.IsZero() {
		row = model.SourceDef{Name: mcpGatewayRosterName, Scope: tenant, Tenant: tenant.String(), Kind: mcpGatewayRosterKind}
	}
	row.Config = map[string]string{mcpGatewayRosterKey: string(raw)}
	err = s.st.AuthMutate(ctx, func(as store.AuthScope) error {
		var err error
		if row.ID.IsZero() {
			row, err = as.Sources().Create(ctx, row)
		} else {
			row, err = as.Sources().Update(ctx, row)
		}
		if err != nil {
			return err
		}
		meta := map[string]any{"tenant_id": tenant.String(), "server_id": id, "version": row.Version}
		for _, more := range extra {
			maps.Copy(meta, more)
		}
		event, err := as.Audit().Append(ctx, model.AuditDraft{Actor: actor.Actor(), ActorKind: actor.ActorKind(), Action: action,
			TargetKind: "core.source_def", TargetID: row.ID, Meta: meta})
		if err == nil && event.Seq == 0 {
			return ErrMCPGatewayUnavailable
		}
		return err
	})
	if err != nil {
		return MCPGatewaySnapshot{}, err
	}
	return mcpGatewaySnapshot(cfg, row.Version), nil
}

func (s *MCPGatewayStore) PutServer(ctx context.Context, actor Principal, tenant model.TenantID, version int64, id string, in MCPGatewayServerInput) (MCPGatewaySnapshot, error) {
	in = in.WithDefaults()
	if err := refuseNamedCredentials(in); err != nil {
		return MCPGatewaySnapshot{}, err
	}
	if err := validateMCPGatewayServer(in); err != nil {
		return MCPGatewaySnapshot{}, err
	}
	if in.EgressCIDRs == nil {
		in.EgressCIDRs = []string{}
	}
	create := id == ""
	if create {
		id = model.NewID().String()
		if in.Enabled {
			return MCPGatewaySnapshot{}, ClientErrorf(ErrMCPGatewayInvalid, "new servers must be disabled")
		}
	}
	action := "mcp_gateway.server.update"
	if create {
		action = "mcp_gateway.server.create"
	}
	// An assignment change is a change of who can use the server, a pin change
	// of what code it runs: the ledger names the new targets and reach, the
	// previous ones and the new pin.
	assignment := map[string]any{}
	return s.mutate(ctx, actor, tenant, version, action, id, func(cfg *MCPGatewayConfig) error {
		// Only a new or renamed server can take a held name: a roster that already
		// holds two servers of one name keeps both editable, so either can be turned off.
		renamed := create
		for _, old := range cfg.Servers {
			if old.ID == id {
				renamed = !strings.EqualFold(old.Name, in.Name)
			}
		}
		for _, held := range cfg.Servers {
			if renamed && held.ID != id && strings.EqualFold(held.Name, in.Name) {
				return ClientErrorf(ErrMCPGatewayNameTaken, "%q is held by server %s", in.Name, held.ID)
			}
		}
		if create && len(in.Targets) > 0 {
			assignment["targets"] = in.Targets
		}
		if create && in.Reach != "" {
			assignment["reach"], assignment["reach_before"] = in.Reach, ""
		}
		if create && in.Pin != nil {
			assignment["pin"] = in.Pin
		}
		if create {
			if err := keepRedacted(&in, MCPGatewayServerInput{}); err != nil {
				return err
			}
			if len(cfg.Servers) >= 32 {
				return ClientErrorf(ErrMCPGatewayInvalid, "at most 32 servers")
			}
			if in.AllowedTools == nil {
				in.AllowedTools = []MCPGatewayToolPolicy{}
			}
			cfg.Servers = append(cfg.Servers, MCPGatewayServer{MCPGatewayServerInput: in, ID: id, Probe: MCPGatewayProbe{State: "never_tested", Tools: []MCPGatewayTool{}}})
			return nil
		}
		for i := range cfg.Servers {
			old := cfg.Servers[i]
			if old.ID != id {
				continue
			}
			if err := keepRedacted(&in, old.MCPGatewayServerInput); err != nil {
				return err
			}
			// Clients that do not know assignments (an older console form) keep
			// them; only an explicit list, even empty, changes them.
			// A new command is the administrator's own choice of code: it does not
			// inherit the pin of the old one, and so it unpins the server.
			if in.Pin == nil && in.Command == old.Command {
				in.Pin = old.Pin
				if err := validateMCPGatewayServer(in); err != nil {
					return err
				}
			}
			if (old.Pin == nil) != (in.Pin == nil) || old.Pin != nil && *old.Pin != *in.Pin {
				assignment["pin"] = in.Pin
			}
			// A reach is kept only by a write that says nothing about who the
			// server reaches. A write that names targets states the whole reach,
			// so a client that knows no reach still narrows a server that reached
			// everyone; and the administrator's own statement, of a reach or of
			// targets, ends the upgrade's mark.
			said := in.Reach != "" || in.Targets != nil
			if !said {
				in.Reach = old.Reach
			}
			if in.Targets == nil {
				in.Targets = old.Targets
			} else if !slices.Equal(old.Targets, in.Targets) {
				assignment["targets"], assignment["targets_before"] = slices.Clone(in.Targets), slices.Clone(old.Targets)
			}
			if len(in.Targets) == 0 {
				in.Targets = nil
			}
			if err := validateMCPReach(in); err != nil {
				return err
			}
			if in.Reach != old.Reach {
				assignment["reach"], assignment["reach_before"] = in.Reach, old.Reach
			}
			old.ReachFromUpgrade = old.ReachFromUpgrade && !said
			// Changing destination, credentials or address grants withdraws the
			// connection observation. A new destination cannot inherit approval.
			changed := old.Transport != in.Transport || old.URL != in.URL || old.Command != in.Command ||
				!slices.Equal(old.Args, in.Args) || !maps.Equal(old.Env, in.Env) ||
				!maps.Equal(old.EnvSecretRefs, in.EnvSecretRefs) || old.CredentialRef != in.CredentialRef || !slices.Equal(old.EgressCIDRs, in.EgressCIDRs) ||
				!slices.Equal(old.EgressHosts, in.EgressHosts) || (old.Pin == nil) != (in.Pin == nil) || old.Pin != nil && *old.Pin != *in.Pin
			if changed {
				old.Probe = MCPGatewayProbe{State: "never_tested", Tools: []MCPGatewayTool{}}
			}
			if in.Enabled {
				if old.Probe.State != "ok" || !mcpGatewayTrustComplete(in.Trust) {
					return ClientErrorf(ErrMCPGatewayInvalid, "enable requires a current successful test and complete trust if supplied")
				}
				// Server hints never authorize effects. Omitted policies make every
				// tested tool Ask; only an explicit administrator list may Allow.
				// An explicit empty list still grants none.
				if in.AllowedTools == nil {
					for _, tool := range old.Probe.Tools {
						in.AllowedTools = append(in.AllowedTools, MCPGatewayToolPolicy{Name: tool.Name, RequiredScope: "tools:call", Destructive: true})
					}
				}
				observed := map[string]bool{}
				for _, tool := range old.Probe.Tools {
					observed[tool.Name] = true
				}
				for _, tool := range in.AllowedTools {
					if !observed[tool.Name] {
						return ClientErrorf(ErrMCPGatewayInvalid, "allowed tool was not observed")
					}
				}
			}
			if in.AllowedTools == nil {
				in.AllowedTools = []MCPGatewayToolPolicy{}
			}
			old.MCPGatewayServerInput = in
			cfg.Servers[i] = old
			return nil
		}
		return store.ErrNotFound
	}, assignment)
}

func (s *MCPGatewayStore) DeleteServer(ctx context.Context, actor Principal, tenant model.TenantID, version int64, id string) (MCPGatewaySnapshot, error) {
	return s.mutate(ctx, actor, tenant, version, "mcp_gateway.server.delete", id, func(cfg *MCPGatewayConfig) error {
		for i, row := range cfg.Servers {
			if row.ID == id {
				cfg.Servers = append(cfg.Servers[:i], cfg.Servers[i+1:]...)
				return nil
			}
		}
		return store.ErrNotFound
	})
}

func (s *MCPGatewayStore) SetSessionTools(ctx context.Context, actor Principal, tenant model.TenantID, version int64, enabled bool) (MCPGatewaySnapshot, error) {
	return s.mutate(ctx, actor, tenant, version, "mcp_gateway.session_tools.update", "", func(cfg *MCPGatewayConfig) error { cfg.SessionTools = enabled; return nil })
}

func (s *MCPGatewayStore) SaveProbe(ctx context.Context, actor Principal, tenant model.TenantID, version int64, id string, probe MCPGatewayProbe) (MCPGatewaySnapshot, error) {
	if probe.Tools == nil {
		probe.Tools = []MCPGatewayTool{}
	}
	if !validMCPGatewayProbe(probe, false) {
		return MCPGatewaySnapshot{}, ErrMCPGatewayInvalid
	}
	return s.mutate(ctx, actor, tenant, version, "mcp_gateway.server.test", id, func(cfg *MCPGatewayConfig) error {
		for i := range cfg.Servers {
			if cfg.Servers[i].ID == id {
				cfg.Servers[i].Probe = probe
				if probe.State != "ok" {
					cfg.Servers[i].Enabled = false
				}
				return nil
			}
		}
		return store.ErrNotFound
	})
}

var mcpProbeReasons = map[string]bool{"dns": true, "tls": true, "timeout": true, "connection_refused": true, "http_status": true, "process_start": true, "process_exit": true}

var mcpProbeStates = map[string]bool{"ok": true, "refused": true, "unreachable": true, "invalid_response": true, "egress_denied": true, "redirect_refused": true, "credential_unavailable": true}
var mcpToolName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)
var mcpScope = regexp.MustCompile(`^[A-Za-z0-9_:.-]{1,128}$`)
var mcpEnvName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

// BlockedMCPEnvName reports whether name is a runner-owned, dynamic-linker,
// interpreter, toolchain, shell, proxy/CA, credential-locator, XDG, or engine
// internal environment variable that a local stdio MCP server must never set
// via env or env_secret_refs (and that must be stripped on launch for stored rows).
func BlockedMCPEnvName(name string) bool {
	upper := strings.ToUpper(name)
	switch upper {
	case "HOME", "TMPDIR", "TMP", "TEMP", "PATH",
		"ENV", "BASH_ENV", "ZDOTDIR", "CDPATH", "IFS", "PROMPT_COMMAND", "SHELLOPTS", "BASHOPTS", "PS4",
		"SSH_AUTH_SOCK", "SSH_ASKPASS", "SSH_ASKPASS_REQUIRE", "PGSERVICEFILE", "PGPASSFILE",
		"GLIBC_TUNABLES", "GCONV_PATH", "LOCPATH", "NLSPATH", "HOSTALIASES", "RES_OPTIONS", "LOCALDOMAIN",
		"MALLOC_TRACE", "GETCONF_DIR", "RESOLV_HOST_CONF",
		"CURL_HOME", "NETRC",
		"OPENSSL_CONF", "OPENSSL_MODULES", "OPENSSL_ENGINES", "SSLKEYLOGFILE", "SSL_CERT_FILE", "SSL_CERT_DIR",
		"NODE_EXTRA_CA_CERTS", "REQUESTS_CA_BUNDLE", "CURL_CA_BUNDLE", "AWS_CA_BUNDLE",
		"NODE_TLS_REJECT_UNAUTHORIZED",
		"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY",
		"NODE_OPTIONS", "NODE_PATH", "NODE_REPL_EXTERNAL_MODULE", "NODE_COMPILE_CACHE", "NVM_DIR", "PNPM_HOME",
		"PERLLIB", "GEMRC",
		"JAVA_TOOL_OPTIONS", "_JAVA_OPTIONS", "JDK_JAVA_OPTIONS", "JAVA_OPTS", "JAVA_HOME", "JDK_HOME", "JRE_HOME", "JAVACMD", "CLASSPATH",
		"M2_HOME", "MVNW_REPOURL", "ANT_OPTS", "ANT_ARGS", "SBT_OPTS",
		"PHPRC", "PHP_INI_SCAN_DIR", "COMPOSER", "JSR_URL",
		"CC", "CXX", "AR", "ARFLAGS", "RANLIB", "LD", "FC", "GCCGO",
		"CFLAGS", "CXXFLAGS", "CPPFLAGS", "LDFLAGS",
		"PKG_CONFIG", "PKG_CONFIG_PATH", "PKG_CONFIG_LIBDIR", "PKG_CONFIG_SYSROOT_DIR",
		"GOPATH", "GOBIN", "GOROOT", "GOENV", "GOFLAGS", "GOCACHE", "GOMODCACHE",
		"GOTOOLCHAIN", "GOWORK", "GOCACHEPROG", "GOAUTH", "GOPACKAGESDRIVER",
		"GOPROXY", "GONOPROXY", "GOPRIVATE", "GOSUMDB", "GONOSUMDB", "GONOSUMCHECK", "GOINSECURE", "GOVCS",
		"RUSTC", "RUSTC_WRAPPER", "RUSTC_WORKSPACE_WRAPPER", "RUSTDOC", "RUSTFMT", "RUSTFLAGS", "RUSTDOCFLAGS",
		"EDITOR", "VISUAL", "PAGER", "LESSOPEN", "LESSCLOSE", "BROWSER",
		"GIT_SSH_COMMAND", "GIT_SSH", "GIT_SSH_VARIANT", "GIT_ASKPASS", "GIT_EXEC_PATH",
		"GIT_PROXY_COMMAND", "GIT_EXTERNAL_DIFF", "GIT_PAGER", "GIT_EDITOR", "GIT_SEQUENCE_EDITOR",
		"GIT_TEMPLATE_DIR", "GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE",
		"GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES",
		"GIT_SSL_CAINFO", "GIT_SSL_CAPATH", "GIT_SSL_NO_VERIFY", "GIT_ALLOW_PROTOCOL", "GIT_PROXY_SSL_CAINFO":
		return true
	}
	for _, prefix := range []string{
		"LD_", "DYLD_",
		"PYTHON", "PYENV_",
		"PERL5", "PERL_",
		"RUBY", "GEM_",
		"LUA_PATH", "LUA_CPATH", "LUA_INIT",
		"DENO_",
		"MAVEN_", "GRADLE_",
		"CARGO_", "RUSTUP_",
		"NPM_CONFIG_", "PNPM_CONFIG_", "YARN_", "PIP_",
		"COREPACK_", "CGO_", "BUN_", "UV_", "COMPOSER_", "PHP_PEAR_",
		"DOTNET_", "COMPLUS_", "CORECLR_", "COR_", "ORG_GRADLE_PROJECT_", "BUNDLE_",
		"GIT_CONFIG",
		"XDG_", "OLIVARES_",
	} {
		if strings.HasPrefix(upper, prefix) {
			return true
		}
	}
	return false
}

// The runner supplies a private child home, scratch directory and tool path. The
// roster must not redirect package caches, PATH, toolchain roots, linkers,
// interpreters, XDG dirs or credential locators.
func mcpRunnerEnvName(name string) bool {
	return BlockedMCPEnvName(name)
}

// WithDefaults selects the transport from the provided command or URL. It does
// not enable a server or grant tools.
func (in MCPGatewayServerInput) WithDefaults() MCPGatewayServerInput {
	if in.Transport == "" {
		in.Transport = "streamable_http"
		if in.Command != "" || in.Pin != nil {
			in.Transport = "stdio"
		}
	}
	return in
}

func mcpGatewayTrustComplete(trust MCPGatewayTrust) bool {
	if trust.Resource == "" && trust.Issuer == "" && trust.JWKSURL == "" && len(trust.JWKS) == 0 {
		return true // exact-session authentication does not need external OAuth trust
	}
	return trust.Resource != "" && trust.Issuer != "" && (trust.JWKSURL != "" || len(trust.JWKS) != 0)
}

func validateMCPGatewayServer(in MCPGatewayServerInput) error {
	bad := func(message string) error { return ClientErrorf(ErrMCPGatewayInvalid, "%s", message) }
	if strings.TrimSpace(in.Name) != in.Name || len(in.Name) == 0 || len(in.Name) > 128 || strings.ContainsAny(in.Name, "\r\n\x00") {
		return bad("provide a bounded server name")
	}
	switch in.Transport {
	case "streamable_http":
		if !mcpPublicURL(in.URL) || in.Command != "" || len(in.Args)+len(in.Env)+len(in.EnvSecretRefs)+len(in.EgressHosts) != 0 {
			return bad("provide an HTTPS URL without credentials, query or fragment")
		}
	case "stdio":
		if in.URL != "" || in.CredentialRef != "" || len(in.EgressCIDRs) != 0 || strings.TrimSpace(in.Command) != in.Command || in.Command == "" || len(in.Command) > 4096 || strings.ContainsAny(in.Command, "\r\n\x00") || secret.ContainsInlineCredential(in.Command) {
			return bad("provide a command without inline credentials; stdio secrets belong in env_secret_refs")
		}
		if len(in.Args) > 128 || len(in.Env)+len(in.EnvSecretRefs) > 64 {
			return bad("at most 128 arguments and 64 environment entries")
		}
		for _, arg := range in.Args {
			if len(arg) > 4096 || strings.ContainsAny(arg, "\r\n\x00") || secret.ContainsInlineCredential(arg) || strings.HasPrefix(arg, "store:") {
				return bad("arguments must be bounded public values; use env_secret_refs for secrets")
			}
		}
		for name, value := range in.Env {
			if !mcpEnvName.MatchString(name) || mcpRunnerEnvName(name) || strings.HasPrefix(name, "OLIVARES_") || secret.IsCredentialBearingConfigKey(name) || len(value) > 8192 || strings.ContainsRune(value, '\x00') || secret.ContainsInlineCredential(value) {
				return bad("env must contain bounded public values; use env_secret_refs for secrets")
			}
		}
		for name, value := range in.EnvSecretRefs {
			ref, ok := secret.ParseReference(value)
			_, duplicate := in.Env[name]
			if !mcpEnvName.MatchString(name) || mcpRunnerEnvName(name) || strings.HasPrefix(name, "OLIVARES_") || duplicate || !ok || ref.Scheme != secret.SchemeStore || ValidateSecretName(ref.Locator) != "" || !strings.HasPrefix(ref.Locator, "mcp/") || value != "store:"+ref.Locator {
				return bad("env_secret_refs must map unique environment names to tenant store:mcp/ references")
			}
		}
	default:
		return bad("transport must be stdio or streamable_http")
	}
	if in.CredentialRef != "" {
		ref, ok := secret.ParseReference(in.CredentialRef)
		if !ok || ref.Scheme != secret.SchemeStore || ValidateSecretName(ref.Locator) != "" || !strings.HasPrefix(ref.Locator, "mcp/") || in.CredentialRef != "store:"+ref.Locator {
			return bad("credential_ref must be a tenant-scoped store reference")
		}
	}
	if len(in.EgressCIDRs) > 16 {
		return bad("at most 16 explicit address grants")
	}
	if len(in.EgressHosts) > 16 {
		return bad("at most 16 egress hosts")
	}
	hosts := map[string]bool{}
	for _, host := range in.EgressHosts {
		if !mcpEgressHost(host) || hosts[host] {
			return bad("egress hosts must be unique lowercase HTTPS hosts, host or host:port")
		}
		hosts[host] = true
	}
	for _, cidr := range in.EgressCIDRs {
		_, network, err := net.ParseCIDR(cidr)
		if err != nil || network.String() != cidr {
			return bad("address grants must be canonical CIDRs")
		}
	}
	if pin := in.Pin; pin != nil && (in.Transport != "stdio" || !mcpPinProgram.MatchString(pin.Program) || !mcpPinVersion.MatchString(pin.Version) || strings.Contains(pin.Version, "..") || len(pin.SHA256) != 64 || strings.Trim(pin.SHA256, "0123456789abcdef") != "") {
		return bad("pin a local server to an installed catalog tool: program, version and its executable sha256")
	}
	if len(in.Targets) > 32 {
		return bad("at most 32 targets")
	}
	targets := map[MCPGatewayTarget]bool{}
	for _, target := range in.Targets {
		id, err := model.ParseID(target.ID)
		if !mcpTargetKinds[target.Kind] || err != nil || id.IsZero() || id.String() != target.ID || targets[target] {
			return bad("targets must be unique workspace, folder, template, agent_group, agent, session, user or group identifiers")
		}
		targets[target] = true
	}
	if err := validateMCPReach(in); err != nil {
		return err
	}
	if len(in.AllowedTools) > 128 {
		return bad("at most 128 tool policies")
	}
	names := map[string]bool{}
	for _, p := range in.AllowedTools {
		if !mcpToolName.MatchString(p.Name) || !mcpScope.MatchString(p.RequiredScope) || names[p.Name] {
			return bad("each tool needs a unique name and explicit required scope")
		}
		names[p.Name] = true
	}
	for _, value := range []string{in.Trust.Resource, in.Trust.Issuer, in.Trust.JWKSURL} {
		if value != "" && !mcpPublicURL(value) {
			return bad("trust URLs must be HTTPS without credentials, query or fragment")
		}
	}
	if in.Trust.JWKSURL != "" && len(in.Trust.JWKS) > 0 {
		return bad("provide exactly one public JWKS or JWKS URL")
	}
	if len(in.Trust.JWKS) > 0 {
		var object map[string]any
		if len(in.Trust.JWKS) > 32<<10 || json.Unmarshal(in.Trust.JWKS, &object) != nil || !mcpPublicJWKS(object) {
			return bad("JWKS must contain only bounded public keys")
		}
	}
	return nil
}

// validateMCPReach holds the two rules of a reach: its one value, and never beside
// targets. PutServer asks it again once the stored targets are known, so a reach
// cannot be laid over targets a write did not send.
func validateMCPReach(in MCPGatewayServerInput) error {
	if in.Reach != "" && in.Reach != MCPReachEveryone {
		return ClientErrorf(ErrMCPGatewayInvalid, "reach is %q or omitted", MCPReachEveryone)
	}
	if in.Reach == MCPReachEveryone && len(in.Targets) > 0 {
		return ClientErrorf(ErrMCPGatewayInvalid, "a server reaches every session or its targets, not both; send reach %q with an empty targets list, or the targets without a reach", MCPReachEveryone)
	}
	return nil
}

func mcpPublicURL(raw string) bool {
	u, err := url.Parse(raw)
	_, destinationErr := egress.ParseDestination(raw)
	return destinationErr == nil && strings.TrimSpace(raw) == raw && err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && !secret.ContainsInlineCredential(raw) && len(raw) <= 2048
}

// mcpEgressHost accepts the authority of an HTTPS URL in canonical form only,
// so the stored grant is exactly what the egress proxy admits. The proxy admits
// public addresses only; a loopback, private or local name is refused here.
func mcpEgressHost(host string) bool {
	u, err := url.Parse("https://" + host)
	if err != nil || u.Host != host || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(host, "*%\\") || strings.HasSuffix(host, ":") {
		return false
	}
	destination, err := egress.ParseDestination(u.String())
	if err != nil || destination.Host != u.Hostname() || destination.Host == "localhost" || strings.HasSuffix(destination.Host, ".localhost") ||
		(destination.IP != nil && egress.ReservedAddress(destination.IP)) {
		return false
	}
	return u.Port() == "" || u.Port() == strconv.Itoa(destination.Port) && u.Port() != "443"
}

func mcpPublicJWKS(object map[string]any) bool {
	if len(object) != 1 {
		return false
	}
	keys, ok := object["keys"].([]any)
	if !ok || len(keys) == 0 || len(keys) > 16 {
		return false
	}
	allowed := map[string]bool{"kty": true, "crv": true, "x": true, "y": true, "n": true, "e": true, "kid": true, "use": true, "alg": true, "key_ops": true, "x5c": true, "x5t": true, "x5t#S256": true}
	for _, item := range keys {
		key, ok := item.(map[string]any)
		if !ok {
			return false
		}
		for name := range key {
			if !allowed[name] {
				return false
			}
		}
		switch key["kty"] {
		case "OKP", "EC", "RSA":
		default:
			return false
		}
	}
	return true
}

func validMCPGatewayProbe(probe MCPGatewayProbe, allowNever bool) bool {
	if !mcpProbeStates[probe.State] && (!allowNever || probe.State != "never_tested") {
		return false
	}
	if len(probe.Tools) > 128 || (probe.State != "ok" && len(probe.Tools) != 0) {
		return false
	}
	if probe.Reason != "" && (probe.State != "unreachable" || !mcpProbeReasons[probe.Reason]) {
		return false
	}
	if len(probe.Detail) > 512 || !utf8.ValidString(probe.Detail) || strings.ContainsFunc(probe.Detail, unicode.IsControl) ||
		(probe.Detail != "" && (probe.State != "unreachable" || probe.Reason == "")) {
		return false
	}
	if (probe.Reason == "http_status") != (probe.HTTPStatus != 0) || (probe.HTTPStatus != 0 && (probe.HTTPStatus < 400 || probe.HTTPStatus > 599)) {
		return false
	}
	names := map[string]bool{}
	for _, tool := range probe.Tools {
		if !mcpToolName.MatchString(tool.Name) || names[tool.Name] || len(tool.Fingerprint) != 64 || strings.Trim(tool.Fingerprint, "0123456789abcdef") != "" {
			return false
		}
		names[tool.Name] = true
	}
	return true
}
