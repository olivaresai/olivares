// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

// Package grok is the Olivares AI connector for **Grok Build**, xAI's coding agent in the
// terminal (`github.com/xai-org/grok-build`), read through its LOCAL configuration.
// It is the GOVERNANCE half of surface parity; the OBSERVATION half goes through the OTLP ingest
// that already exists, because Grok Build emits OTLP over gRPC and over HTTP (verified in its Cargo.toml).
//
// ⛔ IT IS NOT THE xAI API CONNECTOR. `connectors/xai` reads the models API
// (catalog and cost, with `grok-build-0.1` among them as a MODEL). THIS ONE reads the configuration
// of the AGENT. They do not overlap, and confusing them would count an integration that does not exist.
//
// PROVENANCE. Everything this package asserts comes from `docs.x.ai/build/*` read on 2026-08-18,
// with the repository pinned at `xai-org/grok-build @ d71f6e0c1f5acc5469e503e192fe14824e6f8c90`
// (2026-08-17T18:48:25Z) — the only immutable anchor there is: **the release feed is empty**
// and the root `Cargo.toml` is a workspace manifest with no version of its own.
//
// ⛔⛔ THE FINDING THAT SHAPES THIS CONNECTOR, and that decides what the console can promise:
//
//	The sandbox profile is chosen through THREE routes —`grok --sandbox <profile>`, `[sandbox] profile`
//	in `~/.grok/config.toml`, and the `GROK_SANDBOX` variable— and **that an administrator can
//	FORCE one is not documented**.
//
//	Three routes without documented enforcement means the profile is a **user
//	preference, not a control**: either of the other two can lower what the file sets,
//	and the user has all three at hand. That is why this connector emits the profile as
//	OBSERVED and never as enforced, and why the structural finding is ALWAYS emitted — even
//	with the strictest profile set, because what is being said is not «this profile is
//	weak», it is «this profile is not guaranteed».
//
//	Presenting it as enforcement would be the kind of promise the product cannot keep, and
//	the customer would find out the day it matters.
//
// The surface that IS enforcement is another: Grok Build reads Claude Code's `managed-settings.json`
// (permission rules, MCP allowlists and a few telemetry flags), which is
// exactly what `connectors/managedsettings` already generates. This connector reports its
// presence; it does not re-implement it.
//
// It only imports the SDK, never the engine.
package grok

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/olivaresai/olivares/sdk"

	"github.com/olivaresai/olivares/sdk/netbind"
)

// Name is the globally unique identifier of the connector.
const Name = "olivares.grok"

const (
	// MEASURED, not chosen: `grok 1.0.5 (5115b46bc9)` exports to `POST /v1/traces` in
	// `application/x-protobuf` and honors OTEL_EXPORTER_OTLP_ENDPOINT. Codex's path is the
	// LOGS one and does not apply here — it is written with its consequence in otlp.go.
	defaultOTLPAddr = "127.0.0.1:4318"
	defaultOTLPPath = "/v1/traces"
)

const (
	defaultAgentRef   = "grok-build"
	defaultConfigPath = "~/.grok/config.toml"
	// ⛔ THE LAYER THAT RULES, and it is the one this connector was not looking at. Verified on 2026-08-19 in the
	//    public source, commit already pinned: `paths.rs:25-31` returns `/etc/grok` on unix, and
	//    `validation.rs:76-86` reads `requirements.toml` there, marking it `is_system: true`. In
	//    `config_layers.rs` the requirements are the HIGHEST layer —above the `GROK_CONFIG`
	//    overlay, the user's, `managed` and `system_managed`— and its comment says
	//    that requirements and MDM **clamp**, not just merge.
	defaultRequirementsPath = "/etc/grok/requirements.toml"
	// See `hooktrust.go` for why this file is a finding and not a detail.
	defaultDisabledPath = defaultDisabledHooksPath
	subjectConfig       = "grok.config"
	subjectSandbox      = "grok.sandbox"
	subjectManaged      = "grok.managed-settings"
	subjectMCP          = "grok.mcp"
	maxConfigBytes      = 1 << 20 // 1 MiB: a real config is tiny
	descriptorVersion   = "0.1.0"
	findingKindPosture  = "posture"
)

// Source is the Grok Build governance connector.
type Source struct {
	agentRef          string
	configPath        string
	managedPath       string
	requirementsPath  string
	disabledHooksPath string
	now               func() time.Time

	// OTLP receiver. Off by default: binding a port is the operator's decision, not the
	// connector's. See otlp.go for what was MEASURED against `grok 1.0.5` — path, format and attributes.
	otlpEnabled     bool
	otlpAddr        string
	otlpPath        string
	otlpAllowPublic bool
	otlpAuthToken   string
	otlp            *OTLPReceiver
	otlpLis         net.Listener
}

// Compile-time proof that Source satisfies the contract.
var _ sdk.SourceConnector = (*Source)(nil)

// New returns a Source with the default configuration.
func New() *Source {
	return &Source{agentRef: defaultAgentRef, configPath: defaultConfigPath, requirementsPath: defaultRequirementsPath, disabledHooksPath: defaultDisabledPath}
}

func (s *Source) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// Descriptor returns the component's stable self-description.
func (s *Source) Descriptor() sdk.Descriptor {
	return sdk.Descriptor{
		Name:        Name,
		Version:     descriptorVersion,
		APIVersion:  sdk.APIVersion,
		Type:        sdk.TypeSource,
		Title:       "Grok Build (governance)",
		Description: "Governs the xAI Grok Build agent from its local configuration (read-only): observed sandbox profile and presence of the managed-settings.json file honored by the agent.",
		ConfigFields: []sdk.ConfigField{
			{Key: "agent_ref", Type: sdk.FieldString, Default: defaultAgentRef, Description: "Stable source reference for this Grok Build installation."},
			{Key: "disabled_hooks_path", Type: sdk.FieldString, Default: defaultDisabledHooksPath, Description: "Path to the disabled-hooks file. It is the only path through which a governed hook stops running without warning, and no administrator layer constrains it."},
			{Key: "requirements_path", Type: sdk.FieldString, Default: defaultRequirementsPath, Description: "Path to the system requirements.toml, the layer that CONSTRAINS the agent configuration. Empty uses the default path."},
			{Key: "config_path", Type: sdk.FieldString, Default: defaultConfigPath, Description: "Path to the user's config.toml. `~` expands relative to HOME."},
			{Key: "otlp_http", Type: sdk.FieldBool, Default: "false", Description: "Starts the Grok Build OTLP/HTTP trace receiver. Disabled by default: binding a port is an operator decision."},
			{Key: "otlp_http_addr", Type: sdk.FieldString, Default: defaultOTLPAddr, Description: "Address of the OTLP/HTTP receiver. Set this value in the agent's OTEL_EXPORTER_OTLP_ENDPOINT."},
			{Key: "otlp_path", Type: sdk.FieldString, Default: defaultOTLPPath, Description: "Receiver path. The default was MEASURED in grok 1.0.5: /v1/traces (Codex uses a different logs path)."},
			{Key: "otlp_allow_public_bind", Type: sdk.FieldBool, Default: "false", Description: "Allows binding outside loopback. Requires auth_token; exposing the receiver is an explicit decision."},
			{Key: "auth_token", Type: sdk.FieldString, Secret: true, Description: "Optional Bearer token required on inbound OTLP/HTTP trace requests; required when binding off loopback."},
			{Key: "managed_settings_path", Type: sdk.FieldString, Description: "Path to the Claude Code managed-settings.json honored by Grok Build. If unset, no claim is made about that surface."},
		},
	}
}

// Open resolves the configuration. A configuration error is returned here, not in Gather.
func (s *Source) Open(_ context.Context, cfg sdk.Config) error {
	if v := strings.TrimSpace(cfg.Get("agent_ref")); v != "" {
		s.agentRef = v
	}
	if v := strings.TrimSpace(cfg.Get("config_path")); v != "" {
		s.configPath = v
	}
	s.managedPath = strings.TrimSpace(cfg.Get("managed_settings_path"))
	if v := strings.TrimSpace(cfg.Get("requirements_path")); v != "" {
		s.requirementsPath = v
	}
	if s.requirementsPath == "" {
		s.requirementsPath = defaultRequirementsPath
	}
	if v := strings.TrimSpace(cfg.Get("disabled_hooks_path")); v != "" {
		s.disabledHooksPath = v
	}
	if s.disabledHooksPath == "" {
		s.disabledHooksPath = defaultDisabledPath
	}
	if s.agentRef == "" {
		return errors.New("grok: agent_ref must not be empty")
	}
	// ⛔ THE RECEIVER IS BOUND HERE, not in Gather: an occupied port has to fail where the SDK
	//    expects the error and not halfway through a collection. Same criterion as `codex` and `claude`.
	s.otlpEnabled = cfg.GetBool("otlp_http", false)
	s.otlpAddr = strings.TrimSpace(cfg.Get("otlp_http_addr"))
	if s.otlpAddr == "" {
		s.otlpAddr = defaultOTLPAddr
	}
	s.otlpPath = strings.TrimSpace(cfg.Get("otlp_path"))
	if s.otlpPath == "" {
		s.otlpPath = defaultOTLPPath
	}
	s.otlpAllowPublic = cfg.GetBool("otlp_allow_public_bind", false)
	s.otlpAuthToken = strings.TrimSpace(cfg.Get("auth_token"))
	if s.otlpEnabled {
		if err := ValidateOTLPBind(s.otlpAddr, s.otlpAuthToken); err != nil {
			return fmt.Errorf("grok: bind OTLP/HTTP %s: %w", s.otlpAddr, err)
		}
		lis, err := netbind.Listen(context.Background(), "tcp", s.otlpAddr, netbind.Policy{
			Component:   Name,
			Purpose:     "OTLP/HTTP trace receiver",
			AllowPublic: s.otlpAllowPublic,
			OptIn:       "otlp_allow_public_bind",
		})
		if err != nil {
			return fmt.Errorf("grok: bind OTLP/HTTP %s: %w", s.otlpAddr, err)
		}
		s.otlpLis = lis
		s.otlp = NewOTLPReceiver(s.otlpPath, 0, s.now)
		s.otlp.SetAuthToken(s.otlpAuthToken)
		s.otlp.Serve(lis)
	}
	return nil
}

// Gather emits the observations. It is read-only and touches nothing of the agent.
func (s *Source) Gather(ctx context.Context, sink sdk.Sink) error {
	cfg, cfgState, err := s.readConfig()
	if err != nil {
		return err
	}
	req, reqState, _ := s.readRequirements()
	if f, ok := s.hallazgoOTLP(); ok {
		if eerr := sink.Emit(ctx, f); eerr != nil {
			return eerr
		}
	}
	disabled, disabledState := s.disabledHooks()
	for _, f := range s.findings(cfg, cfgState, req, reqState, disabled, disabledState) {
		if eerr := sink.Emit(ctx, f); eerr != nil {
			return eerr
		}
	}
	return nil
}

// Close releases the receiver if it was started. Without this, a bound port outlives the connector and the
// next start fails for the wrong reason.
func (s *Source) Close(ctx context.Context) error {
	if s.otlp != nil {
		return s.otlp.Close(ctx)
	}
	if s.otlpLis != nil {
		return s.otlpLis.Close()
	}
	return nil
}

// grokConfig is the subset of `~/.grok/config.toml` that this connector reads. Only what is verified is
// modeled; a field that is not in the documentation is not invented here.
type grokConfig struct {
	Sandbox struct {
		Profile string `toml:"profile"`
	} `toml:"sandbox"`
	// MCPServers is the discovery table `[mcp_servers.<name>]`. It is read as a map to
	// the `toml.Primitive`-equivalent —an empty `map[string]struct{}`— because what governs is
	// WHICH SERVERS are declared, not how they are configured inside: their fields include
	// commands and credentials, and this connector neither looks at nor transports them.
	MCPServers map[string]struct{} `toml:"mcp_servers"`
}

// configState distinguishes the THREE situations that a boolean would collapse: not configured,
// present and readable, present and unreadable. The third is not «not configured» — it is a file
// that the agent will indeed try to read and we have not been able to.
type configState int

const (
	configAbsent configState = iota
	configRead
	configUnreadable
)

// readConfig reads the user's config.toml.
func (s *Source) readConfig() (grokConfig, configState, error) {
	return s.readTOML(s.configPath)
}

// readRequirements reads the system requirements.toml. It is the SAME reader on purpose: the
// requirements file is TOML and is merged over the configuration, so `[sandbox] profile`
// appears with the same shape. Two readers would diverge, and the first symptom would be an enforced
// profile that the connector does not see.
func (s *Source) readRequirements() (grokConfig, configState, error) {
	return s.readTOML(s.requirementsPath)
}

func (s *Source) readTOML(p string) (grokConfig, configState, error) {
	var cfg grokConfig
	resolved, err := expandHome(p)
	if err != nil {
		return cfg, configUnreadable, nil // failing to resolve HOME is not an engine failure
	}
	info, err := os.Stat(resolved)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return cfg, configAbsent, nil
	case err != nil:
		return cfg, configUnreadable, nil
	case info.Size() > maxConfigBytes:
		return cfg, configUnreadable, nil
	}
	raw, err := os.ReadFile(resolved) //nolint:gosec // configuration path declared by the operator
	if err != nil {
		return cfg, configUnreadable, nil
	}
	if err := toml.Unmarshal(raw, &cfg); err != nil {
		return cfg, configUnreadable, nil
	}
	cfg.Sandbox.Profile = strings.TrimSpace(cfg.Sandbox.Profile)
	return cfg, configRead, nil
}

// expandHome resolves a leading `~/`. It does not use a shell expansion: the path comes from the
// operator's configuration and must not go through any interpreter.
func expandHome(p string) (string, error) {
	if !strings.HasPrefix(p, "~/") {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, strings.TrimPrefix(p, "~/")), nil
}
