// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"fmt"
	"net/http"
	"runtime"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/core/driverfacts"
)

// The one generic ACP driver. Every agent of the official ACP Registry that has sessions
// (a driverfacts row with Registry and Session) runs through it: the wire, the turn, the
// permission request and the record are the shared ACP session's (acp_session.go,
// acp_conversation.go, acp_permission.go, acp_settings.go), and what differs between
// agents is the row's data, never code here.
//
// LAUNCH. The child is the registry's command with the registry's arguments and
// environment for this platform (core/driverfacts acp_registry.json), as an owned stdio
// child. Nothing else is put on its argv.
//
// AUTHENTICATION. A session runs on the login the profile's home holds, written by the
// agent's own sign-in. No authenticate is sent: the agent reads its home, and only its own
// answer that it is not signed in (-32000) makes readiness required. A provider record
// cannot be bound until the row declares a binding.
//
// MODE. Every launch selects the row's AskMode, in which the agent asks before each tool
// and the session's live policy answers: an agent's own default can approve without asking.
// The read-only preset selects ReadOnlyMode when the agent has one; otherwise it runs
// AskMode with the folder read-only to the operating system.
//
// FACTS. A registry agent's permission request was measured on one agent only (Mistral
// Vibe 3.1.1, which names just the tool call's id): a request the policy has no command
// or path to review is refused without asking, and the facts of the tool_call update
// that named the call are joined to a request that names nothing else.
//
// MODEL AND EFFORT. Carried over ACP configOptions only when the row declares
// CarriesModel / CarriesEffort (as LaunchTerms reports); otherwise a launch starts
// without them, as a Codex or Grok launch does.

const (
	providerDriverAntigravity   = "antigravity"
	providerDriverGitHubCopilot = "github-copilot"
	providerDriverQwen          = "qwen-code"
	providerDriverKimi          = "kimi-code"
	providerDriverVibe          = "mistral-vibe"
)

type acpDriver struct {
	facts driverfacts.Facts
	build driverfacts.RegistryBuild
}

// registryPlatform is the registry's word for this host's architecture.
func registryPlatform(arch string) string {
	switch arch {
	case "amd64":
		return "linux-x86_64"
	case "arm64":
		return "linux-aarch64"
	}
	return ""
}

// NewACPDriver returns the generic ACP driver for a registry agent with sessions. A row
// without its registry build for this platform, or without the ask mode, has no driver.
func NewACPDriver(key string) (ProviderDriver, error) {
	facts, ok := driverfacts.Lookup(key)
	if !ok || facts.Registry == "" || !facts.Session {
		return nil, fmt.Errorf("sessions: %q is not an ACP Registry agent with sessions", key)
	}
	if strings.TrimSpace(facts.ACP.AskMode) == "" {
		return nil, fmt.Errorf("sessions: %s declares no ask mode for the generic ACP driver", facts.Name)
	}
	entry, ok := driverfacts.Registry(facts.Registry)
	if !ok {
		return nil, fmt.Errorf("sessions: the registry snapshot has no %s", facts.Registry)
	}
	build, ok := entry.Linux[registryPlatform(runtime.GOARCH)]
	if !ok {
		return nil, fmt.Errorf("sessions: the ACP Registry has no %s build of %s", runtime.GOARCH, facts.Name)
	}
	return acpDriver{facts: facts, build: build}, nil
}

// ACPDriverKeys are the rows the generic ACP driver serves, in the table's order.
func ACPDriverKeys() []string {
	var keys []string
	for _, f := range driverfacts.All() {
		if f.Registry != "" && f.Session {
			keys = append(keys, f.Key)
		}
	}
	return keys
}

// acpGenericDriver reports whether driver is served by the generic ACP driver.
func acpGenericDriver(driver string) bool {
	f, ok := driverfacts.Lookup(driver)
	return ok && f.Registry != "" && f.Session
}

// acpGenericName is the tool's name when the generic ACP driver serves it, else "".
func acpGenericName(driver string) string {
	if f, ok := driverfacts.Lookup(driver); ok && f.Registry != "" && f.Session {
		return f.Name
	}
	return ""
}

func (d acpDriver) Key() string            { return d.facts.Key }
func (d acpDriver) ConfigHomeEnv() string  { return d.facts.ConfigHomeEnv }
func (d acpDriver) DefaultProgram() string { return d.facts.Program }

// LaunchArgs are the registry's arguments, the only operate form.
func (d acpDriver) LaunchArgs(DriverLaunch) []string { return slices.Clone(d.build.Args) }

// LaunchEnv is the registry's environment for the command (Muse Code's
// MUSE_EXPERIMENTAL_ACP=on, for one), plus non-secret file-storage and non-interactive
// hygiene variables when the row declares ForceFileStorageEnv, and the row's NoRelaunchEnv
// set to "true". None of it is a credential.
func (d acpDriver) LaunchEnv(DriverLaunch) []EnvVar {
	names := make([]string, 0, len(d.build.Env))
	for name := range d.build.Env {
		names = append(names, name)
	}
	slices.Sort(names)
	env := make([]EnvVar, 0, len(names)+4)
	for _, name := range names {
		env = append(env, EnvVar{Name: name, Value: d.build.Env[name]})
	}
	if d.facts.ACP.ForceFileStorageEnv != "" {
		env = append(env,
			EnvVar{Name: d.facts.ACP.ForceFileStorageEnv, Value: "1"},
			EnvVar{Name: "NO_OPEN_BROWSER", Value: "1"},
			EnvVar{Name: "PYTHONUNBUFFERED", Value: "1"},
			EnvVar{Name: "PYTHONWARNINGS", Value: "ignore"},
		)
	}
	if d.facts.ACP.NoRelaunchEnv != "" {
		env = append(env, EnvVar{Name: d.facts.ACP.NoRelaunchEnv, Value: "true"})
	}
	return env
}

func (d acpDriver) TransportProfile() DriverTransportProfile {
	return DriverTransportProfile{Protocol: protocolACP, IO: ioBidirectional, Input: inputText}
}

// LaunchTerms reports which launch choices reach the child on the wire: model and effort
// when the row carries them over ACP configOptions, and the permission preset only where
// the row gives the read-only preset a mode of its own (every other preset selects the ask
// mode, because the session's live policy, not the agent, answers each tool; a row with no
// read-only mode hands the agent the same mode for every preset, so its preset is not
// carried and the folder is read-only to the system).
func (d acpDriver) LaunchTerms() DriverLaunchTerms {
	modelTerm := TermNotCarried
	if d.facts.ACP.CarriesModel {
		modelTerm = TermCarried
	}
	effortTerm := TermNotCarried
	if d.facts.ACP.CarriesEffort {
		effortTerm = TermCarried
	}
	permTerm := TermNotCarried
	if d.facts.ACP.ReadOnlyMode != "" && d.facts.ACP.ReadOnlyMode != d.facts.ACP.AskMode {
		permTerm = TermCarried
	}
	discovery := ModelDiscoveryNone
	for _, b := range d.facts.Bindings {
		if b.Kind == ProviderKindAnthropic || b.Kind == ProviderKindOpenAI || b.Kind == ProviderKindXAI || b.Kind == ProviderKindGemini {
			discovery = ModelDiscoveryBoundCredentialProbe
			break
		}
	}
	return DriverLaunchTerms{
		Model:          modelTerm,
		Effort:         effortTerm,
		PermissionMode: permTerm,
		ModelDiscovery: discovery,
	}
}

func (d acpDriver) OpenSession(cfg DriverSessionConfig) DriverSession {
	s := &acpGenericSession{acpSession: newACPSession(cfg, d.facts.Key), facts: d.facts}
	s.conn.onRequest = s.onServerRequest
	s.conn.onNotify = s.onNotification
	return s
}

type acpGenericSession struct {
	acpSession
	facts driverfacts.Facts
	caps  acpAgentCapabilities
}

func (s *acpGenericSession) Handshake(ctx context.Context) (DriverHandshake, error) {
	name := s.facts.Name
	if s.cfg.BoundProvider.Kind != "" {
		if len(s.facts.Bindings) == 0 {
			return DriverHandshake{}, &runErr{http.StatusConflict, name + " runs on its own login; a provider record cannot be bound to it yet"}
		}
		if !s.facts.CanBind(s.cfg.BoundProvider.Kind, "") {
			return DriverHandshake{}, &runErr{http.StatusConflict, name + " cannot run on this bound provider credential"}
		}
	}
	init, err := s.initialize(ctx)
	if err != nil {
		return DriverHandshake{}, err
	}
	if err := acpRequireSessionMCP(name, s.cfg.sessionMCP, init.AgentCapabilities.MCP.HTTP); err != nil {
		return DriverHandshake{}, err
	}
	s.mu.Lock()
	s.caps = init.AgentCapabilities
	s.mu.Unlock()
	if s.cfg.AuthSource == AuthSourceManagedInjection && s.cfg.BoundProvider.Kind != "" && s.facts.ACP.KeyAuthMethod != "" {
		offered := false
		for _, m := range init.AuthMethods {
			offered = offered || m.ID == s.facts.ACP.KeyAuthMethod
		}
		if !offered && s.facts.Key == providerDriverAntigravity {
			return DriverHandshake{}, &runErr{http.StatusUnprocessableEntity, name + " did not offer API-key authentication; the session did not start"}
		}
		if offered {
			raw, err := s.conn.call(ctx, "authenticate", map[string]string{"methodId": s.facts.ACP.KeyAuthMethod}, s.cfg.CallTimeout)
			if err != nil {
				return DriverHandshake{}, s.conversationErr(err)
			}
			if err := acpRequireResultObject(raw); err != nil {
				return DriverHandshake{}, err
			}
		}
	}
	// Readiness starts unknown: only the agent's own answer that no login exists moves it.
	s.setAuthState(AuthStateUnknown)
	if resume := strings.TrimSpace(s.cfg.ResumeConversationID); resume != "" {
		s.mu.Lock()
		caps := s.caps
		s.mu.Unlock()
		return s.resumeACPConversation(ctx, resume, caps, s.honorSettings)
	}
	return s.newConversation(ctx, s.honorSettings)
}

// honorSettings selects the preset's mode, plus model and effort when the row carries them
// (LaunchTerms).
func (s *acpGenericSession) honorSettings(ctx context.Context, offered acpSessionResult) error {
	if err := s.applyACPSettings(ctx, s.facts.Name, acpModeFor(s.facts.ACP, s.cfg.Preset), s.facts.ACP.CarriesModel, s.facts.ACP.CarriesEffort, offered); err != nil {
		return err
	}
	return s.switchOff(ctx)
}

func (s *acpGenericSession) LiveSettingsCapabilities() LiveSettingsCapabilities {
	return LiveSettingsCapabilities{
		Model:  s.facts.ACP.CarriesModel,
		Effort: s.facts.ACP.CarriesEffort,
	}
}

func (s *acpGenericSession) ApplyLiveSettings(ctx context.Context, req LiveSettingsRequest) error {
	return s.applyLiveACPSettings(ctx, s.facts.Name, s.facts.ACP.CarriesModel, s.facts.ACP.CarriesEffort, req)
}

// switchOff sets each of the row's OffOptions the agent offers to "off": a switch that would
// approve without asking is never left to the agent's own settings.
func (s *acpGenericSession) switchOff(ctx context.Context) error {
	for _, id := range s.facts.ACP.OffOptions {
		opt, ok := findACPConfigOption(s.currentConfigOptions(), func(o acpConfigOption) bool { return o.ID == id })
		if !ok {
			continue
		}
		if err := acpRequireOffered(s.facts.Name, id, "off", opt.values()); err != nil {
			return err
		}
		if _, err := s.setConfigOption(ctx, id, "off", id); err != nil {
			return err
		}
	}
	return nil
}

// acpModeFor is the mode a launch preset runs: ReadOnlyMode for read-only when the agent
// has one, AskMode for everything else.
func acpModeFor(agent driverfacts.ACPAgent, preset string) string {
	if preset == PresetReadOnly && agent.ReadOnlyMode != "" {
		return agent.ReadOnlyMode
	}
	return agent.AskMode
}

func (s *acpGenericSession) Shutdown(ctx context.Context) {
	s.mu.Lock()
	canClose := s.driver == providerDriverAntigravity && acpCapabilityPresent(s.caps.SessionCapabilities.Close)
	s.mu.Unlock()
	s.shutdown(ctx, canClose)
}
