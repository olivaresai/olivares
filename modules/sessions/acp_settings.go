// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

// The conversation settings of an ACP CLI: legacy modes/models (Gemini CLI, Cursor CLI)
// and unified ACP configOptions (Antigravity, ACP Registry agents). Each setting is
// accepted only as a value the agent offered; a value it did not offer fails the
// handshake rather than falling back to a default, except that requesting xhigh/max
// effort on a model whose offered thought_level ceiling is high clamps to high.

const (
	acpMethodSetMode         = "session/set_mode"
	acpMethodSetModel        = "session/set_model"
	acpMethodSetConfigOption = "session/set_config_option"
)

type acpConfigChoice struct {
	Value   string            `json:"value"`
	Name    string            `json:"name"`
	Group   string            `json:"group"`
	Options []acpConfigChoice `json:"options"`
}

type acpConfigOption struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Category     string            `json:"category"`
	Type         string            `json:"type"`
	CurrentValue string            `json:"currentValue"`
	Options      []acpConfigChoice `json:"options"`
}

func (o acpConfigOption) choices() []acpConfigChoice {
	var out []acpConfigChoice
	for _, item := range o.Options {
		if len(item.Options) > 0 {
			for _, sub := range item.Options {
				if sub.Value != "" {
					out = append(out, sub)
				}
			}
			continue
		}
		if item.Value != "" {
			out = append(out, item)
		}
	}
	return out
}

func (o acpConfigOption) values() []string {
	choices := o.choices()
	out := make([]string, 0, len(choices))
	for _, c := range choices {
		out = append(out, c.Value)
	}
	return out
}

// acpSessionResult is what session/new, session/resume and session/load answer:
// the conversation id, legacy modes/models and unified ACP configOptions.
type acpSessionResult struct {
	SessionID string `json:"sessionId"`
	Modes     struct {
		CurrentModeID  string `json:"currentModeId"`
		AvailableModes []struct {
			ID string `json:"id"`
		} `json:"availableModes"`
	} `json:"modes"`
	Models struct {
		CurrentModelID  string `json:"currentModelId"`
		AvailableModels []struct {
			ModelID string `json:"modelId"`
			Name    string `json:"name"`
		} `json:"availableModels"`
	} `json:"models"`
	ConfigOptions []acpConfigOption `json:"configOptions"`
}

type acpSetModelParams struct {
	SessionID string `json:"sessionId"`
	ModelID   string `json:"modelId"`
}

type acpSetModeParams struct {
	SessionID string `json:"sessionId"`
	ModeID    string `json:"modeId"`
}

type acpSetConfigOptionParams struct {
	SessionID string `json:"sessionId"`
	ConfigID  string `json:"configId"`
	Value     string `json:"value"`
}

// applyModeAndModel sets the mode, then the model when the launch names one. tool names the
// CLI in a refusal.
func (s *acpSession) applyModeAndModel(ctx context.Context, tool, mode string, offered acpSessionResult) error {
	s.setOfferedModels(offered)
	var modes []string
	for _, m := range offered.Modes.AvailableModes {
		modes = append(modes, m.ID)
	}
	if err := acpRequireOffered(tool, "approval mode", mode, modes); err != nil {
		return err
	}
	if err := s.setting(ctx, acpMethodSetMode, acpSetModeParams{SessionID: s.ConversationID(), ModeID: mode}, "approval mode"); err != nil {
		return err
	}
	model := strings.TrimSpace(s.cfg.Model)
	if model == "" {
		return nil
	}
	var models []string
	for _, m := range offered.Models.AvailableModels {
		models = append(models, m.ModelID)
	}
	if err := acpRequireOffered(tool, "model", model, models); err != nil {
		return err
	}
	return s.setting(ctx, acpMethodSetModel, acpSetModelParams{SessionID: s.ConversationID(), ModelID: model}, "model")
}

func findACPConfigOption(opts []acpConfigOption, match func(acpConfigOption) bool) (acpConfigOption, bool) {
	for _, o := range opts {
		if match(o) {
			return o, true
		}
	}
	return acpConfigOption{}, false
}

func isACPModeOption(o acpConfigOption) bool {
	return o.Category == "mode" || o.ID == "mode"
}

func isACPModelOption(o acpConfigOption) bool {
	return o.Category == "model" || o.ID == "model"
}

func isACPEffortOption(o acpConfigOption) bool {
	return o.Category == "thought_level" || o.ID == "thought_level" || o.ID == "thinking_level" || o.ID == "effort"
}

// resolveACPModelOptionValue maps a launch model onto an offered configOption
// value: exact value match first, or a unique runtime-wrapped option (such as
// Qwen Code's "$runtime|openai|<model>(openai)") whose display name equals want.
func resolveACPModelOptionValue(want string, opt acpConfigOption) (string, bool) {
	var runtimeMatch string
	runtimeMatches := 0
	for _, c := range opt.choices() {
		if c.Value == want {
			return c.Value, true
		}
		if strings.HasPrefix(c.Value, "$runtime|") && c.Name == want {
			runtimeMatch = c.Value
			runtimeMatches++
		}
	}
	if runtimeMatches == 1 {
		return runtimeMatch, true
	}
	return "", false
}

// resolveACPEffortValue maps Olivares' effort term (including "max" <-> "xhigh")
// onto the offered ACP thought_level values, clamping xhigh/max down to high when
// the selected model caps reasoning effort at high.
func resolveACPEffortValue(want string, offered []string) (string, bool) {
	if slices.Contains(offered, want) {
		return want, true
	}
	if want == "max" && slices.Contains(offered, "xhigh") {
		return "xhigh", true
	}
	if want == "xhigh" && slices.Contains(offered, "max") {
		return "max", true
	}
	if (want == "max" || want == "xhigh") && slices.Contains(offered, "high") {
		return "high", true
	}
	return "", false
}

// applyACPSettings applies approval mode, and model / reasoning effort when the row
// carries them, over unified ACP configOptions or legacy set_mode / set_model methods,
// re-reading updated configOptions after a model switch so per-model effort ceilings take effect.
func (s *acpSession) applyACPSettings(ctx context.Context, tool, mode string, carryModel, carryEffort bool, offered acpSessionResult) error {
	s.setOfferedModels(offered)
	s.setConfigOptions(offered.ConfigOptions)
	s.publishSessionCatalog(offered)
	opts := s.currentConfigOptions()

	if mode != "" {
		var legacyModes []string
		for _, m := range offered.Modes.AvailableModes {
			legacyModes = append(legacyModes, m.ID)
		}
		switch modeOpt, hasModeOpt := findACPConfigOption(opts, isACPModeOption); {
		case len(legacyModes) > 0:
			if err := acpRequireOffered(tool, "approval mode", mode, legacyModes); err != nil {
				return err
			}
			if err := s.setting(ctx, acpMethodSetMode, acpSetModeParams{SessionID: s.ConversationID(), ModeID: mode}, "approval mode"); err != nil {
				return err
			}
		case hasModeOpt:
			if err := acpRequireOffered(tool, "approval mode", mode, modeOpt.values()); err != nil {
				return err
			}
			updated, err := s.setConfigOption(ctx, modeOpt.ID, mode, "approval mode")
			if err != nil {
				return err
			}
			if len(updated) > 0 {
				opts = updated
			}
		case mode != "default":
			return acpRequireOffered(tool, "approval mode", mode, nil)
		}
	}

	if model := strings.TrimSpace(s.cfg.Model); carryModel && model != "" {
		if modelOpt, hasModelOpt := findACPConfigOption(opts, isACPModelOption); hasModelOpt {
			resolved, ok := resolveACPModelOptionValue(model, modelOpt)
			if !ok {
				return acpRequireOffered(tool, "model", model, modelOpt.values())
			}
			updated, err := s.setConfigOption(ctx, modelOpt.ID, resolved, "model")
			if err != nil {
				return err
			}
			if len(updated) > 0 {
				opts = updated
			} else if latest := s.currentConfigOptions(); len(latest) > 0 {
				opts = latest
			}
		} else {
			var models []string
			for _, m := range offered.Models.AvailableModels {
				models = append(models, m.ModelID)
			}
			if err := acpRequireOffered(tool, "model", model, models); err != nil {
				return err
			}
			if err := s.setting(ctx, acpMethodSetModel, acpSetModelParams{SessionID: s.ConversationID(), ModelID: model}, "model"); err != nil {
				return err
			}
			if latest := s.currentConfigOptions(); len(latest) > 0 {
				opts = latest
			}
		}
	}

	if effort := strings.TrimSpace(s.cfg.Effort); carryEffort && effort != "" {
		effortOpt, hasEffortOpt := findACPConfigOption(opts, isACPEffortOption)
		if !hasEffortOpt {
			return acpRequireOffered(tool, "effort", effort, nil)
		}
		values := effortOpt.values()
		resolved, ok := resolveACPEffortValue(effort, values)
		if !ok {
			return acpRequireOffered(tool, "effort", effort, values)
		}
		if _, err := s.setConfigOption(ctx, effortOpt.ID, resolved, "effort"); err != nil {
			return err
		}
	}
	return nil
}

func (s *acpSession) setConfigOption(ctx context.Context, configID, value, what string) ([]acpConfigOption, error) {
	raw, err := s.settingRaw(ctx, acpMethodSetConfigOption, acpSetConfigOptionParams{
		SessionID: s.ConversationID(), ConfigID: configID, Value: value,
	}, what)
	if err != nil {
		return nil, err
	}
	var resp struct {
		ConfigOptions []acpConfigOption `json:"configOptions"`
	}
	if json.Unmarshal(raw, &resp) == nil && len(resp.ConfigOptions) > 0 {
		s.setConfigOptions(resp.ConfigOptions)
		return resp.ConfigOptions, nil
	}
	return nil, nil
}

func (s *acpSession) setOfferedModels(offered acpSessionResult) {
	var models []string
	for _, m := range offered.Models.AvailableModels {
		if m.ModelID != "" {
			models = append(models, m.ModelID)
		}
	}
	if len(models) == 0 {
		return
	}
	s.mu.Lock()
	s.offeredModels = models
	s.mu.Unlock()
}

func (s *acpSession) currentOfferedModels() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.offeredModels)
}

func (s *acpSession) setConfigOptions(opts []acpConfigOption) {
	if len(opts) == 0 {
		return
	}
	cloned := make([]acpConfigOption, len(opts))
	copy(cloned, opts)
	s.mu.Lock()
	s.configOptions = cloned
	s.mu.Unlock()
}

func (s *acpSession) currentConfigOptions() []acpConfigOption {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]acpConfigOption, len(s.configOptions))
	copy(out, s.configOptions)
	return out
}

// observeConfigOptions records live config_option_update notifications under s.mu.
func (s *acpSession) observeConfigOptions(raw json.RawMessage) {
	var update struct {
		Kind          string            `json:"sessionUpdate"`
		ConfigOptions []acpConfigOption `json:"configOptions"`
	}
	if json.Unmarshal(raw, &update) != nil || update.Kind != "config_option_update" || len(update.ConfigOptions) == 0 {
		return
	}
	cloned := make([]acpConfigOption, len(update.ConfigOptions))
	copy(cloned, update.ConfigOptions)
	s.configOptions = cloned
}

// publishSessionCatalog notifies OnSessionModels when an ACP session advertises models.
func (s *acpSession) publishSessionCatalog(offered acpSessionResult) {
	if s.cfg.OnSessionModels == nil {
		return
	}
	models := catalogModelsFromACPSession(s.driver, offered)
	if len(models) > 0 {
		s.cfg.OnSessionModels(models)
	}
}

func catalogModelsFromACPSession(driver string, offered acpSessionResult) []CatalogModel {
	var effortLevels []string
	var defaultEffort string
	if effortOpt, ok := findACPConfigOption(offered.ConfigOptions, isACPEffortOption); ok {
		effortLevels = effortOpt.values()
		defaultEffort = effortOpt.CurrentValue
	}
	var out []CatalogModel
	if modelOpt, ok := findACPConfigOption(offered.ConfigOptions, isACPModelOption); ok {
		for _, choice := range modelOpt.choices() {
			if !validToolCatalogModelID(choice.Value) {
				continue
			}
			isDef := choice.Value == modelOpt.CurrentValue
			md := CatalogModel{
				ID:            choice.Value,
				DisplayName:   strings.TrimSpace(choice.Name),
				IsDefault:     &isDef,
				EffortLevels:  slices.Clone(effortLevels),
				DefaultEffort: defaultEffort,
			}
			if driver == "antigravity" {
				md = enrichAntigravityCatalogModel(md)
			}
			if validateCatalogModel(md) == nil {
				out = append(out, md)
			}
		}
		return out
	}
	for _, m := range offered.Models.AvailableModels {
		if !validToolCatalogModelID(m.ModelID) {
			continue
		}
		isDef := m.ModelID == offered.Models.CurrentModelID
		md := CatalogModel{
			ID:            m.ModelID,
			DisplayName:   strings.TrimSpace(m.Name),
			IsDefault:     &isDef,
			EffortLevels:  slices.Clone(effortLevels),
			DefaultEffort: defaultEffort,
		}
		if driver == "antigravity" {
			md = enrichAntigravityCatalogModel(md)
		}
		if validateCatalogModel(md) == nil {
			out = append(out, md)
		}
	}
	return out
}

func enrichAntigravityCatalogModel(md CatalogModel) CatalogModel {
	for _, static := range antigravityStaticModels() {
		if static.ID == md.ID {
			if md.DisplayName == "" {
				md.DisplayName = static.DisplayName
			}
			if len(static.EffortLevels) > 0 {
				md.EffortLevels = slices.Clone(static.EffortLevels)
			}
			if md.DefaultEffort == "" {
				md.DefaultEffort = static.DefaultEffort
			}
			break
		}
	}
	return md
}

func antigravityStaticModels() []CatalogModel {
	t := true
	return []CatalogModel{
		{ID: "gemini-4-neon", DisplayName: "Gemini 4 Neon", IsDefault: &t, DefaultEffort: "high", EffortLevels: []string{"low", "medium", "high", "xhigh"}},
		{ID: "gemini-4-carbon", DisplayName: "Gemini 4 Carbon", DefaultEffort: "high", EffortLevels: []string{"low", "medium", "high"}},
		{ID: "gemini-4-hydrogen", DisplayName: "Gemini 4 Hydrogen", DefaultEffort: "high", EffortLevels: []string{"low", "medium", "high", "xhigh"}},
		{ID: "gemini-4-argon", DisplayName: "Gemini 4 Argon", DefaultEffort: "high", EffortLevels: []string{"low", "medium", "high"}},
		{ID: "gemini-pro-orchestrator-neon", DisplayName: "Gemini Pro Orchestrator Neon", DefaultEffort: "high", EffortLevels: []string{"low", "medium", "high", "xhigh"}},
		{ID: "gemini-pro-orchestrator", DisplayName: "Gemini Pro Orchestrator", DefaultEffort: "high", EffortLevels: []string{"low", "medium", "high", "xhigh"}},
		{ID: "gemini-pro-orchestrator-argon", DisplayName: "Gemini Pro Orchestrator Argon", DefaultEffort: "high", EffortLevels: []string{"low", "medium", "high", "xhigh"}},
		{ID: "gemini-3.8-flash", DisplayName: "Gemini 3.8 Flash", DefaultEffort: "high", EffortLevels: []string{"low", "medium", "high"}},
	}
}

func (s *acpSession) setting(ctx context.Context, method string, params any, what string) error {
	_, err := s.settingRaw(ctx, method, params, what)
	return err
}

// providerSettingTimeoutErr preserves a post-send RPC timeout (504 gateway timeout or
// context.DeadlineExceeded) as an uncertain live switch error so callers never mistake an
// unanswered setting command for a clean provider refusal (422).
func providerSettingTimeoutErr(method string, err error) error {
	var re *runErr
	if errors.As(err, &re) && re.status == http.StatusGatewayTimeout {
		return &uncertainLiveSwitchErr{cause: err}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &uncertainLiveSwitchErr{cause: &runErr{
			http.StatusGatewayTimeout,
			"the provider did not answer " + method + " before the deadline; live tool state is unknown",
		}}
	}
	return nil
}

func (s *acpSession) settingRaw(ctx context.Context, method string, params any, what string) (json.RawMessage, error) {
	raw, err := s.conn.call(ctx, method, params, s.cfg.CallTimeout)
	if err != nil {
		if auth := s.recognizeAuthRequired(err); auth != nil {
			return nil, auth
		}
		if timeoutErr := providerSettingTimeoutErr(method, err); timeoutErr != nil {
			s.warn("sessions: the provider did not answer a setting request in time", "run_ref", s.cfg.RunRef, "method", method,
				"cause", errorCause(err, "timeout"))
			return nil, timeoutErr
		}
		s.warn("sessions: the provider rejected a setting", "run_ref", s.cfg.RunRef, "method", method,
			"cause", errorCause(err, "unavailable"))
		return nil, &runErr{
			http.StatusUnprocessableEntity,
			"the provider rejected the requested " + what + "; refusing the handshake rather than keeping a default",
		}
	}
	if err := acpRequireResultObject(raw); err != nil {
		return nil, err
	}
	return raw, nil
}

func acpRequireOffered(tool, what, want string, offered []string) error {
	for _, v := range offered {
		if v == want {
			return nil
		}
	}
	if len(offered) == 0 {
		return &runErr{
			http.StatusUnprocessableEntity,
			tool + " offered no " + what + " to choose from; refusing the handshake rather than substituting a default",
		}
	}
	return &requestNotOffered{&runErr{
		http.StatusUnprocessableEntity,
		tool + " does not offer the " + what + " " + strconv.Quote(clipName(want)) + "; it offers: " +
			acpOfferedList(offered) + " (the session did not start rather than use a default)",
	}}
}

// newConversation opens a conversation with session/new and applies the launch settings.
func (s *acpSession) newConversation(ctx context.Context, honor func(context.Context, acpSessionResult) error) (DriverHandshake, error) {
	raw, err := s.conn.call(ctx, acpMethodSessionNew, acpNewSessionParams{
		Cwd: s.workDir(), MCPServers: s.cfg.sessionMCP,
	}, s.cfg.CallTimeout)
	if err != nil {
		return DriverHandshake{}, s.conversationErr(err)
	}
	if err := acpRequireResultObject(raw); err != nil {
		return DriverHandshake{}, err
	}
	var resp acpSessionResult
	if err := json.Unmarshal(raw, &resp); err != nil {
		return DriverHandshake{}, &runErr{http.StatusBadGateway, "the provider's conversation response could not be read"}
	}
	id := strings.TrimSpace(resp.SessionID)
	if id == "" {
		return DriverHandshake{}, &runErr{http.StatusBadGateway, "the provider's conversation response carried no session id"}
	}
	s.mu.Lock()
	s.sessionID = id
	s.mu.Unlock()
	if err := honor(ctx, resp); err != nil {
		return DriverHandshake{}, err
	}
	return DriverHandshake{ConversationID: id, AuthState: s.AuthState()}, nil
}

// resumeConversation continues the stored conversation with session/load. A
// conversation the CLI cannot load is a refusal, never a different conversation.
func (s *acpSession) resumeConversation(ctx context.Context, resume string, loadable bool, honor func(context.Context, acpSessionResult) error) (DriverHandshake, error) {
	s.mu.Lock()
	s.beginReplay(resume)
	s.mu.Unlock()
	if !loadable {
		s.answerReplay() // nothing was asked, so nothing can replay
		return DriverHandshake{}, &runErr{
			http.StatusConflict,
			"the provider does not advertise session load; refusing to start a different conversation",
		}
	}
	return s.completeResume(ctx, acpMethodSessionLoad, resume, honor)
}

// resumeACPConversation continues the stored conversation with session/resume when
// advertised in agentCapabilities.sessionCapabilities, falling back to session/load
// when loadSession is advertised.
func (s *acpSession) resumeACPConversation(ctx context.Context, resume string, caps acpAgentCapabilities, honor func(context.Context, acpSessionResult) error) (DriverHandshake, error) {
	s.mu.Lock()
	s.beginReplay(resume)
	s.mu.Unlock()
	method := ""
	switch {
	case acpCapabilityPresent(caps.SessionCapabilities.Resume):
		method = acpMethodSessionResume
	case caps.LoadSession:
		method = acpMethodSessionLoad
	default:
		s.answerReplay()
		return DriverHandshake{}, &runErr{
			http.StatusConflict,
			"the provider does not advertise session resume or load; refusing to start a different conversation",
		}
	}
	return s.completeResume(ctx, method, resume, honor)
}

func (s *acpSession) completeResume(ctx context.Context, method, resume string, honor func(context.Context, acpSessionResult) error) (DriverHandshake, error) {
	raw, err := s.resumeCall(ctx, method, resume)
	if err != nil {
		return DriverHandshake{}, err
	}
	var resp acpSessionResult
	if err := json.Unmarshal(raw, &resp); err != nil {
		return DriverHandshake{}, &runErr{http.StatusBadGateway, "the provider's conversation response could not be read"}
	}
	if id := strings.TrimSpace(resp.SessionID); id != "" && id != resume {
		return DriverHandshake{}, &runErr{
			http.StatusConflict,
			"the provider resumed a different conversation than the one stored for this session; refusing it",
		}
	}
	s.mu.Lock()
	s.sessionID = resume
	s.mu.Unlock()
	if err := honor(ctx, resp); err != nil {
		return DriverHandshake{}, err
	}
	return DriverHandshake{ConversationID: resume, AuthState: s.AuthState()}, nil
}

// applyLiveACPSettings hot-switches model and/or reasoning effort on an already-bound ACP
// session using unified configOptions (session/set_config_option) or legacy session/set_model,
// re-reading updated configOptions after a model change so per-model effort ceilings apply.
// If effort fails after model already applied on the wire, it attempts to roll back the model;
// if rollback also fails, it returns *partialLiveSwitchErr so callers keep row/audit honest.
func (s *acpSession) applyLiveACPSettings(ctx context.Context, tool string, carryModel, carryEffort bool, req LiveSettingsRequest) error {
	sid := s.ConversationID()
	if sid == "" {
		return conflictErr("the provider conversation is not bound yet")
	}
	model := strings.TrimSpace(req.Model)
	effort := strings.TrimSpace(req.Effort)
	if model != "" && !carryModel {
		return &runErr{http.StatusUnprocessableEntity, tool + " does not support live model switching"}
	}
	if effort != "" && !carryEffort {
		return &runErr{http.StatusUnprocessableEntity, tool + " does not support live effort switching"}
	}
	opts := s.currentConfigOptions()
	offeredModels := s.currentOfferedModels()

	s.mu.Lock()
	prevCfgModel := s.cfg.Model
	s.mu.Unlock()
	var (
		modelApplied     bool
		prevWireModel    string
		prevUsedConfigID string
	)

	if model != "" {
		if modelOpt, hasModelOpt := findACPConfigOption(opts, isACPModelOption); hasModelOpt {
			resolved, ok := resolveACPModelOptionValue(model, modelOpt)
			if !ok {
				return acpRequireOffered(tool, "model", model, modelOpt.values())
			}
			prevWireModel = strings.TrimSpace(modelOpt.CurrentValue)
			prevUsedConfigID = modelOpt.ID
			updated, err := s.setConfigOption(ctx, modelOpt.ID, resolved, "model")
			if err != nil {
				return err
			}
			modelApplied = true
			if len(updated) > 0 {
				opts = updated
			} else if latest := s.currentConfigOptions(); len(latest) > 0 {
				opts = latest
			}
		} else {
			if len(offeredModels) > 0 {
				if err := acpRequireOffered(tool, "model", model, offeredModels); err != nil {
					return err
				}
			}
			prevWireModel = strings.TrimSpace(prevCfgModel)
			if err := s.setting(ctx, acpMethodSetModel, acpSetModelParams{SessionID: sid, ModelID: model}, "model"); err != nil {
				return err
			}
			modelApplied = true
			if latest := s.currentConfigOptions(); len(latest) > 0 {
				opts = latest
			}
		}
		s.mu.Lock()
		s.cfg.Model = model
		s.mu.Unlock()
	}

	if effort != "" {
		var effortErr error
		effortOpt, hasEffortOpt := findACPConfigOption(opts, isACPEffortOption)
		if !hasEffortOpt {
			effortErr = acpRequireOffered(tool, "effort", effort, nil)
		} else {
			values := effortOpt.values()
			resolved, ok := resolveACPEffortValue(effort, values)
			if !ok {
				effortErr = acpRequireOffered(tool, "effort", effort, values)
			} else if _, err := s.setConfigOption(ctx, effortOpt.ID, resolved, "effort"); err != nil {
				effortErr = err
			}
		}
		if effortErr != nil {
			if modelApplied {
				rolledBack := false
				if prevWireModel != "" {
					if prevUsedConfigID != "" {
						if _, rerr := s.setConfigOption(ctx, prevUsedConfigID, prevWireModel, "model"); rerr == nil {
							rolledBack = true
						}
					} else if rerr := s.setting(ctx, acpMethodSetModel, acpSetModelParams{SessionID: sid, ModelID: prevWireModel}, "model"); rerr == nil {
						rolledBack = true
					}
				}
				if rolledBack {
					s.mu.Lock()
					s.cfg.Model = prevCfgModel
					s.mu.Unlock()
					return effortErr
				}
				return &partialLiveSwitchErr{appliedModel: model, cause: effortErr}
			}
			return effortErr
		}
		s.mu.Lock()
		s.cfg.Effort = effort
		s.mu.Unlock()
	}
	return nil
}
