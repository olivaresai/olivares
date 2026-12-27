// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The stored shape of a session template, which every build reads: the template table is
// registered in every edition (schema.go), a run records the template it was launched under,
// and a session started before «Edit files and run commands» had its own reference names the
// catalog's built-in copy of those rules by its id. The catalog itself, its routes and what a
// template imposes on a launch are Olivares AI Engineer (templates.go and
// templateapply.go); a build without them answers through edition_templates_noenterprise.go.

// Template permissions.
const (
	permTemplateRead  auth.Permission = "sessions:template:read"
	permTemplateWrite auth.Permission = "sessions:template:write"
	permTemplateAdmin auth.Permission = "sessions:template:admin"
)

func templatePermissions() []auth.Permission {
	return []auth.Permission{permTemplateRead, permTemplateWrite, permTemplateAdmin}
}

// templateDTO is the API view of a workspace template.
type templateDTO struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Version     int64   `json:"version"`
	Author      string  `json:"author"`
	Owner       string  `json:"owner,omitempty"`
	Builtin     bool    `json:"builtin"`
	ArchivedAt  string  `json:"archived_at,omitempty"`
	Body        tplBody `json:"body"`
	CreatedAt   string  `json:"created_at"`
	UpdatedAt   string  `json:"updated_at"`
	// UsedBy is how many of the tenant's sessions were started under this template
	// (the list's "used by N"). Only the list and the single read state it; the
	// answers to a write omit it rather than claim a count they did not read.
	UsedBy *int `json:"used_by,omitempty"`
	// UsedByMore says the count is "at least": the read stopped at its scan ceiling.
	UsedByMore bool `json:"used_by_more,omitempty"`
}

// tplBody is the JSON body of a workspace template.
type tplBody struct {
	Hooks      *tplHooks    `json:"hooks,omitempty"`
	Settings   *tplSettings `json:"settings,omitempty"`
	Connectors []string     `json:"connectors,omitempty"`
	Policies   *tplPolicies `json:"policies,omitempty"`
	PeersRule  string       `json:"peers_rule,omitempty"`
	Mission    *tplMission  `json:"mission,omitempty"`
}

// givesSecrets says whether a session started from the template is given secrets.
func (b tplBody) givesSecrets() bool { return b.Settings != nil && len(b.Settings.SecretEnv) > 0 }

// Mission template bounds and delivery modes.
const (
	maxMissionPromptBytes    = 16 * 1024 // 16 KiB
	minMissionMaxTurns       = 1
	maxMissionMaxTurns       = 100
	minMissionMaxFiresPerDay = 1
	maxMissionMaxFiresPerDay = 48

	MissionDeliveryNone           = "none"
	MissionDeliveryChannelSummary = "channel_summary"
	MissionDeliveryBridgeThread   = "bridge_thread"
)

// tplMission declares optional proactive-mission defaults and hard ceilings on an template.
type tplMission struct {
	DefaultPrompt     string `json:"default_prompt,omitempty"`
	SuggestedCron     string `json:"suggested_cron,omitempty"`
	SuggestedTimezone string `json:"suggested_timezone,omitempty"`
	OverlapPolicy     string `json:"overlap_policy,omitempty"`
	MaxTurns          int    `json:"max_turns,omitempty"`
	MaxFiresPerDay    int    `json:"max_fires_per_day,omitempty"`
	MaxConcurrentRuns int    `json:"max_concurrent_runs,omitempty"`
	MaxCostMicroUSD   int64  `json:"max_cost_micro_usd,omitempty"`
	DeliveryMode      string `json:"delivery_mode,omitempty"`
	ReadOnlyEnforced  bool   `json:"read_only_enforced,omitempty"`
}

// validateTplMission checks the structural and range invariants of a mission template block.
func validateTplMission(m *tplMission) error {
	if m == nil {
		return nil
	}
	if len(m.DefaultPrompt) > maxMissionPromptBytes {
		return badRequest(fmt.Sprintf("mission.default_prompt exceeds %d bytes", maxMissionPromptBytes))
	}
	if tz := strings.TrimSpace(m.SuggestedTimezone); tz != "" {
		if strings.EqualFold(tz, "local") {
			return badRequest("mission.suggested_timezone must be an explicit IANA timezone, not Local")
		}
		if _, err := time.LoadLocation(tz); err != nil {
			return badRequest("mission.suggested_timezone is not a valid IANA timezone: " + tz)
		}
	}
	if expr := strings.TrimSpace(m.SuggestedCron); expr != "" {
		tz := strings.TrimSpace(m.SuggestedTimezone)
		if tz == "" {
			tz = "UTC"
		}
		if _, _, err := ValidateScheduleCadence(ScheduleKindCron, expr, 0, tz); err != nil {
			return badRequest("mission.suggested_cron: " + err.Error())
		}
	}
	if op := strings.TrimSpace(m.OverlapPolicy); op != "" && op != ScheduleOverlapSkip && op != ScheduleOverlapCancelPrevious {
		return badRequest("mission.overlap_policy must be skip or cancel_previous")
	}
	if m.MaxTurns != 0 && (m.MaxTurns < minMissionMaxTurns || m.MaxTurns > maxMissionMaxTurns) {
		return badRequest(fmt.Sprintf("mission.max_turns must be between %d and %d", minMissionMaxTurns, maxMissionMaxTurns))
	}
	if m.MaxFiresPerDay != 0 && (m.MaxFiresPerDay < minMissionMaxFiresPerDay || m.MaxFiresPerDay > maxMissionMaxFiresPerDay) {
		return badRequest(fmt.Sprintf("mission.max_fires_per_day must be between %d and %d", minMissionMaxFiresPerDay, maxMissionMaxFiresPerDay))
	}
	if m.MaxConcurrentRuns < 0 {
		return badRequest("mission.max_concurrent_runs must not be negative")
	}
	if m.MaxCostMicroUSD < 0 {
		return badRequest("mission.max_cost_micro_usd must not be negative")
	}
	switch strings.TrimSpace(m.DeliveryMode) {
	case "", MissionDeliveryNone, MissionDeliveryChannelSummary, MissionDeliveryBridgeThread:
	default:
		return badRequest("mission.delivery_mode must be none, channel_summary, or bridge_thread")
	}
	return nil
}

type tplHooks struct {
	PreTool     []tplHookEntry `json:"pre_tool,omitempty"`
	PostTool    []tplHookEntry `json:"post_tool,omitempty"`
	PreSession  []tplHookEntry `json:"pre_session,omitempty"`
	PostSession []tplHookEntry `json:"post_session,omitempty"`
}

type tplHookEntry struct {
	Command   string `json:"command"`
	TimeoutMs int    `json:"timeout_ms,omitempty"`
}

type tplSettings struct {
	AIAttribution      string `json:"ai_attribution,omitempty"`
	PermissionMode     string `json:"permission_mode,omitempty"`
	Effort             string `json:"effort,omitempty"`
	Model              string `json:"model,omitempty"`
	CustomInstructions string `json:"custom_instructions,omitempty"`
	// SecretEnv names vault secrets (env/…) a session launched from this template
	// receives as environment variables. Names only; the launcher still needs tenant
	// administration to use them (session_secret_values.go).
	SecretEnv []SecretEnvRef `json:"secret_env,omitempty"`
}

type tplPolicies struct {
	RequireReadOnlyFolders    bool     `json:"require_read_only_folders,omitempty"`
	SessionsDisabled          bool     `json:"sessions_disabled,omitempty"`
	DLPMode                   string   `json:"dlp_mode,omitempty"`
	MaxSessionDurationMinutes int      `json:"max_session_duration_minutes,omitempty"`
	AllowedTools              []string `json:"allowed_tools,omitempty"`
	RecordIO                  *bool    `json:"record_io,omitempty"`
	// RequireTruncateProtection refuses a read-only session on kernels that cannot
	// block existing-file truncation. Omitted, the run continues with a kernel warning.
	RequireTruncateProtection bool `json:"require_truncate_protection,omitempty"`
}

func toTemplateDTO(rec model.Record) templateDTO {
	dto := templateDTO{
		ID:          rec.String(model.ColID),
		Name:        rec.String(colTplName),
		Description: rec.String(colTplDescription),
		Version:     rec.Int(model.ColVersion),
		Author:      rec.String(colTplAuthor),
		Owner:       templateOwner(rec),
		Builtin:     rec.Bool(colTplBuiltin),
		ArchivedAt:  rec.String(colTplArchivedAt),
		CreatedAt:   rec.String(model.ColCreatedAt),
		UpdatedAt:   rec.String(model.ColUpdatedAt),
	}
	raw := rec.String(colTplBody)
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &dto.Body)
	}
	return dto
}

type mergeConflict struct {
	Field    string `json:"field"`
	OldValue any    `json:"old_value"`
	NewValue any    `json:"new_value"`
}

// readTemplate reads one template by id within the tenant, archived or not.
func (m *Module) readTemplate(ctx context.Context, tenant model.TenantID, id string) (templateDTO, error) {
	tid := model.ID(strings.TrimSpace(id))
	if tid.IsZero() {
		return templateDTO{}, badRequest("invalid template_id")
	}
	var dto templateDTO
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		repo, rerr := sc.Ext(templateKind)
		if rerr != nil {
			return rerr
		}
		rec, rerr := repo.Get(ctx, tid)
		if rerr != nil {
			return rerr
		}
		dto = toTemplateDTO(rec)
		return nil
	})
	return dto, err
}

// loadTemplate reads one template by id within the tenant, refusing an ARCHIVED one.
// An archived template is hidden from the catalog and must not keep governing launches
// through a reference somebody kept — the operator retired it.
func (m *Module) loadTemplate(ctx context.Context, tenant model.TenantID, id string) (templateDTO, error) {
	dto, err := m.readTemplate(ctx, tenant, id)
	if err != nil {
		return templateDTO{}, err
	}
	if dto.ArchivedAt != "" {
		return templateDTO{}, &runErr{http.StatusUnprocessableEntity, "template " + dto.Name + " is archived and cannot govern a launch"}
	}
	return dto, nil
}

// checkTemplateWorkspace checks the workspace snapshot actually used by the launch.
func (p CreateRunParams) checkTemplateWorkspace(ws *resolvedWorkspace) error {
	if p.requireReadOnlyFolders && (ws == nil || len(ws.readOnlyFolders) == 0) {
		return badRequest("this template requires a scratch workspace with the course folder attached through read_only_folders")
	}
	return nil
}
