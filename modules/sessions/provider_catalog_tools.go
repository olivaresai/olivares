// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/cliruntime"
)

// ErrToolModelListUnsupported is explicit: no read-only catalog adapter is
// available for this tool. It does not mean the tool cannot run a session.
var ErrToolModelListUnsupported = errors.New("this tool has no read-only model catalog adapter")

// ReadProfileModels asks the tool in the exact active, local profile's home. It
// sends no user input, starts no provider thread and never borrows host auth.
func (m *Module) ReadProfileModels(ctx context.Context, tenant model.TenantID, ref string) ([]string, error) {
	profile, err := m.GetProfile(ctx, tenant, ref)
	if err != nil {
		return nil, err
	}
	if profile.AuthSource != AuthSourceAccountHome {
		return nil, ErrToolModelListUnsupported
	}
	home, err := m.snapshotForLaunch(tenant, profile, m.ExecutionEnvironmentRef())
	if err != nil {
		return nil, err
	}
	ids, err := m.readToolModels(ctx, home)
	if err != nil {
		return nil, err
	}
	after, err := m.GetProfile(ctx, tenant, ref)
	if err != nil {
		return nil, err
	}
	if after.Version != profile.Version || after.State != ProfileActive {
		return nil, ErrProviderRecordChanged
	}
	return ids, nil
}

// ReadOwnToolLoginModels uses the tenant's product login without creating a
// profile just to list models. The resolver and New session use this same home.
func (m *Module) ReadOwnToolLoginModels(ctx context.Context, tenant model.TenantID, driver string) ([]string, error) {
	home, err := m.OwnToolModelHome(tenant, driver)
	if err != nil {
		return nil, err
	}
	return m.readToolModels(ctx, home)
}

// OwnToolModelHome validates the product login's paths before discovery inspects
// login metadata or launches a child. Parent symlinks cannot borrow another home.
func (m *Module) OwnToolModelHome(tenant model.TenantID, driver string) (ProviderHomeSnapshot, error) {
	userHome, configHome, ok := m.OwnToolLoginHomes(tenant, driver)
	if !ok {
		return ProviderHomeSnapshot{}, ErrToolModelListUnsupported
	}
	if err := revalidateHome("user_home", userHome); err != nil {
		return ProviderHomeSnapshot{}, err
	}
	if err := revalidateHome("config_home", configHome); err != nil {
		return ProviderHomeSnapshot{}, err
	}
	if usesServerUserLogin(driver, AuthSourceAccountHome, configHome, userHome) {
		return ProviderHomeSnapshot{}, errors.New("the server user login cannot be used")
	}
	return ProviderHomeSnapshot{Driver: driver, UserHome: userHome, ConfigHome: configHome, AuthSource: AuthSourceAccountHome}, nil
}

func (m *Module) readToolModels(ctx context.Context, home ProviderHomeSnapshot) ([]string, error) {
	models, err := m.readToolModelCatalog(ctx, home)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(models))
	for _, md := range models {
		ids = append(ids, md.ID)
	}
	return ids, nil
}

func (m *Module) readToolModelCatalog(ctx context.Context, home ProviderHomeSnapshot) (models []CatalogModel, err error) {
	switch home.Driver {
	case providerDriverCodex, providerDriverClaude, providerDriverGrok, providerDriverOpenCode:
	case providerDriverAntigravity:
		return readAntigravityStaticCatalog(home.ConfigHome)
	default:
		return nil, ErrToolModelListUnsupported
	}
	if m.rt.Runner == nil {
		return nil, errors.New("tool model catalog runtime is unavailable")
	}
	env := toSessionEnv(cliruntime.HomeEnv(home.Driver, home.UserHome, home.ConfigHome))
	if home.Driver == providerDriverOpenCode {
		// cliruntime knows only its own kinds: OpenCode's account config home and
		// its no-update switch come from its driver, as for its sign-in and sessions.
		env = append(env, EnvVar{Name: m.configHomeEnvForDriver(home.Driver), Value: home.ConfigHome},
			EnvVar{Name: envOpenCodeDisableAutoUpdate, Value: "1"})
	}
	// Only in this server's turn, whose end waits for the tool as for a start's (leaderGate).
	asked := ctx
	ctx, left, err := m.rt.leads.enter(ctx, "")
	if errors.Is(err, store.ErrNotLeader) {
		return nil, errToolReadNotLeader
	}
	if err != nil {
		return nil, err
	}
	turn, release := ctx, left
	defer func() {
		// A process that did not end in time keeps the home and the place in the turn until it has.
		var unended *unendedToolRead
		if errors.As(err, &unended) {
			go func() {
				_, _ = unended.proc.Wait()
				release()
			}()
		}
		over := asked.Err() == nil && turn.Err() != nil || errors.Is(err, store.ErrNotLeader)
		if err != nil && over && !errors.As(err, new(*startReadEndedErr)) {
			models, err = nil, errToolReadNotLeader
		}
		if unended == nil {
			release()
		}
	}()
	// The list (and Claude Code's sign-in read before it) runs the tool in the account home and
	// opens its state (OpenCode its database): never while a session's start initializes that
	// home (start_admission.go). The tool's 15 seconds count from when the read holds the home.
	held, err := m.holdToolHome(ctx, home.Driver, LaunchSpec{Env: env}, m.rt.starts.readWait)
	if err != nil {
		return nil, err
	}
	release = func() { held.release(); left() }
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var program string
	var args []string
	openCodeLater := false
	switch home.Driver {
	case providerDriverCodex:
		program = m.driverProgram(NewCodexDriver())
		args = NewCodexDriver().LaunchArgs(DriverLaunch{})
	case providerDriverClaude:
		program = m.claudeProgram()
		if err := m.requireClaudeCatalogLogin(ctx, home, program); err != nil {
			return nil, err
		}
		// SDK initialize only, without user messages. Disable configured hooks,
		// plugins and MCP: reading a model list must not execute user automation.
		args = cliruntime.ClaudeArgs(cliruntime.LaunchRequest{PermissionMode: "dontAsk", ToolSurfaceDeclared: true})
		args = append(args, "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`, "--setting-sources", "", "--no-session-persistence", "--settings", `{"disableAllHooks":true}`)
	case providerDriverGrok:
		program = m.driverProgram(NewGrokDriver())
		args = []string{"models"}
	case providerDriverOpenCode:
		// The tool's own list. `models` loads configured plugins; `--pure`
		// ("run without external plugins", v1.18.34) does not, so reading the list
		// runs no user automation. OpenCode 2 has no --pure: readOpenCodeWithoutPlugins.
		program = m.driverProgram(NewOpenCodeDriver())
		args = []string{"models", "--pure"}
		path, identity := toolProgramIdentity(program)
		if openCodeLater = openCode2(m.launchRelease(ctx, home.Driver, path, identity, nil)); openCodeLater {
			args = []string{"models", "--standalone"}
		}
	}
	// The tool's own binary runs in the person's account home: an engine that requires
	// confinement refuses the read on a host that cannot confine, as it refuses a session, and an
	// installer's bytes never run unconfined.
	facts, _ := driverfacts.Lookup(home.Driver)
	policy := m.sessionConfinement("", &home, PresetNone)
	spec := LaunchSpec{Program: program, Args: args, Dir: home.UserHome,
		Env:       env,
		Isolation: IsolationNative, WaitDelay: time.Second,
		Confinement:            policy,
		ConfinementJudgedHomes: judgedHomeDirs(policy, &home),
		ConfinementRequired:    m.rt.confineRequired || facts.Installer == driverfacts.InstallPackage || facts.Installer == driverfacts.InstallOriginTarball,
		// A session writes this home: what it left in the tool's configuration reaches no more
		// from here than from the session.
		NetworkPolicy: toolReadNetwork(ctx, "a tool's model list"),
	}
	if openCodeLater {
		remove, err := m.readOpenCodeWithoutPlugins(&spec, home.ConfigHome)
		if err != nil {
			return nil, errors.New("the tool model catalog could not be started")
		}
		defer remove()
	}
	proc, err := m.launch(ctx, m.rt.Runner, spec)
	if proc != nil {
		defer func() {
			if stopErr := stopToolRead(proc, "the model catalog process could not be stopped"); stopErr != nil {
				models, err = nil, stopErr
			}
		}()
	}
	if err != nil {
		var launchErr *runErr
		if errors.As(err, &launchErr) || errors.Is(err, store.ErrNotLeader) {
			return nil, err
		}
		return nil, errors.New("the tool model catalog could not be started")
	}
	if home.Driver == providerDriverCodex {
		return readCodexModelCatalog(ctx, proc)
	}
	if home.Driver == providerDriverGrok {
		return readStdoutModelCatalog(ctx, proc, parseGrokModelCatalog)
	}
	if home.Driver == providerDriverOpenCode {
		return readStdoutModelCatalog(ctx, proc, parseOpenCodeModelCatalog)
	}
	return readClaudeModelCatalog(ctx, proc)
}

// errToolReadNotLeader is the answer of a read that this server may not start, or that the end of
// its turn cut off: nothing is wrong with the tool or its sign-in. It is store.ErrNotLeader, as for
// a start, in words for who asked for the list.
var errToolReadNotLeader error = &toolReadNotLeaderErr{&runErr{http.StatusServiceUnavailable,
	"this server does not lead, and the tools run on the server that does; try again in a few seconds"}}

// toolReadNotLeaderErr answers with the code of store.ErrNotLeader on every other route.
type toolReadNotLeaderErr struct{ *runErr }

func (e *toolReadNotLeaderErr) Unwrap() []error {
	return []error{store.ErrNotLeader, &codedRunErr{e.runErr, "not_leader"}}
}

// unendedToolRead is a read whose process had not ended when it answered.
type unendedToolRead struct {
	error
	proc Process
}

// stopToolRead ends the process of a read. When it does not end in time the answer is an
// unendedToolRead, with which the read keeps what the process uses (readToolModelCatalog).
func stopToolRead(proc Process, failed string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	switch err := proc.Stop(ctx); {
	case err == nil:
		return nil
	case childWasReaped(err):
		return errors.New(failed)
	default:
		return &unendedToolRead{errors.New(failed), proc}
	}
}

// readStdoutModelCatalog reads a native models command's whole standard output,
// bounded, and parses it once the command ended successfully.
func readStdoutModelCatalog(ctx context.Context, proc Process, parse func(string) ([]CatalogModel, error)) ([]CatalogModel, error) {
	var data []byte
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case frame, ok := <-proc.Output():
			if !ok {
				code, err := proc.Wait()
				if err != nil || code != 0 {
					return nil, errors.New("the tool model catalog command failed")
				}
				return parse(string(data))
			}
			if frame.Stream != streamStdout {
				continue
			}
			if len(data)+len(frame.Data)+1 > 1<<20 {
				return nil, errors.New("tool model list exceeded its response bound")
			}
			data = append(data, frame.Data...)
			data = append(data, '\n')
		}
	}
}

// Grok's native models command also prints its reference list when signed out.
// Only a confirmed account-home login can advertise that list as available.
func parseGrokModelCatalog(data string) ([]CatalogModel, error) {
	signed, listed := false, false
	ids := []CatalogModel{}
	for _, line := range strings.Split(data, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if !signed {
			const prefix = "You are logged in with "
			host := strings.TrimSuffix(strings.TrimPrefix(line, prefix), ".")
			if !strings.HasPrefix(line, prefix) || !strings.HasSuffix(line, ".") || !validToolCatalogModelID(host) {
				return nil, errors.New("the tool account is not signed in")
			}
			signed = true
			continue
		}
		if !listed {
			if line == "Available models:" {
				listed = true
				continue
			}
			if strings.HasPrefix(line, "Default model: ") && validToolCatalogModelID(strings.TrimPrefix(line, "Default model: ")) {
				continue
			}
			return nil, errors.New("invalid tool model list")
		}
		var id string
		switch {
		case strings.HasPrefix(line, "* ") && strings.HasSuffix(line, " (default)"):
			id = strings.TrimSuffix(strings.TrimPrefix(line, "* "), " (default)")
		case strings.HasPrefix(line, "- "):
			id = strings.TrimPrefix(line, "- ")
		default:
			return nil, errors.New("invalid tool model list")
		}
		if !validToolCatalogModelID(id) || len(ids) == 1000 {
			return nil, errors.New("invalid tool model list")
		}
		isDefault := strings.HasPrefix(line, "* ")
		ids = append(ids, CatalogModel{ID: id, IsDefault: &isDefault})
	}
	if !signed || !listed {
		return nil, errors.New("invalid tool model list")
	}
	return ids, nil
}

// parseOpenCodeModelCatalog reads `opencode models`: one provider/model per line, as a
// session's model option takes it. Any other line makes the whole list unreadable.
func parseOpenCodeModelCatalog(data string) ([]CatalogModel, error) {
	models := []CatalogModel{}
	for _, line := range strings.Split(data, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		provider, name, ok := strings.Cut(line, "/")
		if !ok || provider == "" || name == "" || !validToolCatalogModelID(line) || len(models) == 1000 {
			return nil, errors.New("invalid tool model list")
		}
		models = append(models, CatalogModel{ID: line})
	}
	return models, nil
}

func validToolCatalogModelID(id string) bool {
	return id != "" && len(id) <= 200 && strings.IndexFunc(id, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) < 0
}

func readCodexModelCatalog(ctx context.Context, proc Process) ([]CatalogModel, error) {
	ctx, cancel := context.WithCancel(ctx)
	conn := newRPCConn(proc.Send, false)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-ctx.Done():
				conn.close(ctx.Err())
				return
			case frame, ok := <-proc.Output():
				if !ok {
					conn.close(errors.New("model catalog output ended"))
					return
				}
				if frame.Stream == streamStdout {
					conn.deliver(frame.Data)
				}
			}
		}
	}()
	defer func() { cancel(); conn.close(errors.New("model catalog closed")); <-done }()
	if _, err := conn.call(ctx, codexMethodInitialize, codexInitializeParams{ClientInfo: codexClientInfo{Name: "olivares-models", Version: "1"}, Capabilities: codexInitializeCapabilities{}}, 10*time.Second); err != nil {
		return nil, err
	}
	if err := conn.notify(ctx, codexMethodInitialized, nil); err != nil {
		return nil, err
	}
	raw, err := conn.call(ctx, codexMethodAccountRead, codexAccountReadParams{}, 10*time.Second)
	if err != nil {
		return nil, err
	}
	var account codexAccountReadResponse
	if json.Unmarshal(raw, &account) != nil || len(account.Account) == 0 || string(account.Account) == "null" {
		return nil, errors.New("the tool account is not signed in")
	}
	out := []CatalogModel{}
	cursor := ""
	for page := 0; page < 10; page++ {
		params := map[string]any{"includeHidden": false, "limit": 100}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, err = conn.call(ctx, "model/list", params, 10*time.Second)
		if err != nil {
			return nil, err
		}
		var result struct {
			Data []struct {
				Model                     string `json:"model"`
				Hidden                    bool   `json:"hidden"`
				DisplayName               string `json:"displayName"`
				IsDefault                 *bool  `json:"isDefault"`
				Upgrade                   any    `json:"upgrade"`
				AvailabilityNux           any    `json:"availabilityNux"`
				DefaultReasoningEffort    string `json:"defaultReasoningEffort"`
				SupportedReasoningEfforts []struct {
					ReasoningEffort string `json:"reasoningEffort"`
				} `json:"supportedReasoningEfforts"`
				ServiceTiers []struct {
					ID string `json:"id"`
				} `json:"serviceTiers"`
			} `json:"data"`
			NextCursor *string `json:"nextCursor"`
		}
		if len(raw) > 1<<20 || json.Unmarshal(raw, &result) != nil || result.Data == nil {
			return nil, errors.New("invalid tool model list")
		}
		for _, md := range result.Data {
			if !validToolCatalogModelID(md.Model) {
				return nil, errors.New("invalid tool model list")
			}
			if !md.Hidden {
				// Codex sends no isNew or isLegacy. It names a newer model in
				// `upgrade` for an older one and announces a model it wants
				// users to try in `availabilityNux`; those are the tool's markers.
				isLegacy, isNew := md.Upgrade != nil && md.Upgrade != "", md.AvailabilityNux != nil
				entry := CatalogModel{ID: md.Model, DisplayName: md.DisplayName, IsDefault: md.IsDefault, IsNew: &isNew, IsLegacy: &isLegacy, DefaultEffort: md.DefaultReasoningEffort}
				for _, effort := range md.SupportedReasoningEfforts {
					entry.EffortLevels = append(entry.EffortLevels, effort.ReasoningEffort)
				}
				for _, tier := range md.ServiceTiers {
					entry.ServiceTiers = append(entry.ServiceTiers, tier.ID)
				}
				if err := validateCatalogModel(entry); err != nil {
					return nil, err
				}
				out = append(out, entry)
			}
		}
		if len(out) > 1000 {
			return nil, errors.New("the tool model catalog exceeded its model bound")
		}
		if result.NextCursor == nil || *result.NextCursor == "" {
			return out, nil
		}
		if *result.NextCursor == cursor {
			return nil, errors.New("the tool model cursor did not advance")
		}
		cursor = *result.NextCursor
	}
	return nil, errors.New("the tool model catalog exceeded its page bound")
}

func readClaudeModelCatalog(ctx context.Context, proc Process) ([]CatalogModel, error) {
	requestID := model.NewID().String()
	request, _ := json.Marshal(map[string]any{"type": "control_request", "request_id": requestID, "request": map[string]any{"subtype": "initialize"}})
	if err := proc.Send(ctx, request); err != nil {
		return nil, err
	}
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case frame, ok := <-proc.Output():
			if !ok {
				return nil, errors.New("tool model output ended")
			}
			if frame.Stream != streamStdout {
				continue
			}
			var response struct {
				Type     string `json:"type"`
				Response struct {
					RequestID string `json:"request_id"`
					Subtype   string `json:"subtype"`
					Response  struct {
						Models []struct {
							Value                 string   `json:"value"`
							DisplayName           string   `json:"displayName"`
							SupportedEffortLevels []string `json:"supportedEffortLevels"`
							SupportsFastMode      *bool    `json:"supportsFastMode"`
						} `json:"models"`
					} `json:"response"`
				} `json:"response"`
			}
			if len(frame.Data) > 1<<20 {
				return nil, errors.New("tool model list exceeded its response bound")
			}
			if json.Unmarshal(frame.Data, &response) != nil || response.Type != "control_response" || response.Response.RequestID != requestID {
				continue
			}
			if response.Response.Subtype != "success" {
				return nil, errors.New("tool model initialization failed")
			}
			if response.Response.Response.Models == nil {
				return nil, ErrToolModelListUnsupported
			}
			out := []CatalogModel{}
			for _, md := range response.Response.Response.Models {
				if !validToolCatalogModelID(md.Value) || len(out) == 1000 {
					return nil, errors.New("invalid tool model list")
				}
				// Claude Code reports no new, legacy or default-effort marker; they
				// stay absent and the console must not guess them.
				entry := CatalogModel{ID: md.Value, DisplayName: md.DisplayName, EffortLevels: md.SupportedEffortLevels, SupportsFastMode: md.SupportsFastMode}
				// The SDK offers its native default as value="default" and has no
				// separate default marker.
				if md.Value == "default" {
					value := true
					entry.IsDefault = &value
				}
				if err := validateCatalogModel(entry); err != nil {
					return nil, err
				}
				out = append(out, entry)
			}
			return out, nil
		}
	}
}

func (m *Module) requireClaudeCatalogLogin(ctx context.Context, home ProviderHomeSnapshot, program string) (err error) {
	policy := m.sessionConfinement("", &home, PresetNone)
	spec := LaunchSpec{Program: program, Args: []string{"auth", "status", "--json"}, Dir: home.UserHome,
		Env: toSessionEnv(cliruntime.HomeEnv(home.Driver, home.UserHome, home.ConfigHome)), Isolation: IsolationNative, WaitDelay: time.Second,
		Confinement: policy, ConfinementJudgedHomes: judgedHomeDirs(policy, &home), ConfinementRequired: m.rt.confineRequired,
		NetworkPolicy: toolReadNetwork(ctx, "a tool's sign-in check")}
	proc, err := m.launch(ctx, m.rt.Runner, spec)
	if proc != nil {
		defer func() {
			if stopErr := stopToolRead(proc, "the tool status process could not be stopped"); stopErr != nil {
				err = stopErr
			}
		}()
	}
	if err != nil {
		// A host that cannot confine the tool says so and names what it lacks.
		var refused *runErr
		if errors.As(err, &refused) || errors.Is(err, store.ErrNotLeader) {
			return err
		}
		return errors.New("tool sign-in status could not be read")
	}
	var data []byte
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case frame, ok := <-proc.Output():
			if !ok {
				code, err := proc.Wait()
				if err != nil || code != 0 {
					return errors.New("tool sign-in status could not be read")
				}
				var status struct {
					LoggedIn bool `json:"loggedIn"`
				}
				if json.Unmarshal(data, &status) != nil || !status.LoggedIn {
					return errors.New("the tool account is not signed in")
				}
				return nil
			}
			if frame.Stream == streamStdout {
				data = append(data, frame.Data...)
			}
			if len(data) > 1<<20 {
				return errors.New("tool status exceeded its response bound")
			}
		}
	}
}

// readAntigravityStaticCatalog returns Antigravity's Gemini 4 model and thought_level
// catalog without spawning agy_acp_server.par (which unpacks ~50 MB per invocation).
// Active ACP sessions refresh the cache in memory through OnSessionModels.
func readAntigravityStaticCatalog(configHome string) ([]CatalogModel, error) {
	if configHome == "" {
		return nil, errors.New("the tool account is not signed in")
	}
	root, err := os.OpenRoot(configHome)
	if err != nil {
		return nil, errors.New("the tool account is not signed in")
	}
	defer root.Close()
	if rawToken, err := readSmallRegularFile(root, filepath.Join("antigravity-acp", "acp_token.json")); err == nil {
		var tok map[string]json.RawMessage
		if json.Unmarshal(rawToken, &tok) == nil && len(tok) > 0 {
			return antigravityStaticModels(), nil
		}
	}
	if rawSettings, err := readSmallRegularFile(root, filepath.Join("antigravity-acp", "settings.json")); err == nil {
		var cfg struct {
			Auth struct {
				Type string `json:"type"`
			} `json:"auth"`
			GCP struct {
				Project  string `json:"project"`
				Location string `json:"location"`
			} `json:"gcp"`
		}
		if json.Unmarshal(rawSettings, &cfg) == nil &&
			strings.TrimSpace(cfg.Auth.Type) == "agent-platform" &&
			strings.TrimSpace(cfg.GCP.Project) != "" &&
			strings.TrimSpace(cfg.GCP.Location) != "" {
			if _, locErr := driverfacts.VertexEndpointForLocation(cfg.GCP.Location); locErr == nil {
				return antigravityStaticModels(), nil
			}
		}
	}
	return nil, errors.New("the tool account is not signed in")
}
