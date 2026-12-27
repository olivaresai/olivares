// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// callerAsks are the two permission questions about the authenticated caller that
// only some launches need: may they run "full" (run administration) and may they
// give vault secrets (tenant administration). The authorizer records every question
// it answers, so each is asked only once the launch's effective terms make its
// answer decide something (askCallerQuestions). A nil ask leaves the answer as the
// params set it, a no for an in-process launch, which has no caller to ask.
type callerAsks struct {
	runUnrestricted, secretEnv func() bool
	// profileAccess asks whether the caller may use a profile: its owner's, and its tool's and
	// its own assignments (provider_profile_access.go). A launch with no caller to ask, a
	// recovery, leaves it nil.
	profileAccess func(ProviderProfile) error
	// modelAccess asks whether the caller may run a model (provider_model_access.go). A launch
	// with no caller to ask leaves it nil.
	modelAccess func(chosen string) error
	// userGroups are the directory groups that bind the caller, for the budgets and the stops
	// that name a group: a token's are its person's (auth.Principal.RestrictingGroupsIn). A
	// launch with no caller to ask leaves it nil.
	userGroups []string
	// standing asks the departments of the caller (department_standards.go). A launch with no
	// caller to ask, or a build with no assignments wired, leaves it nil: no standards.
	standing func() (launchStanding, error)
	// grantedSecrets asks which secrets that agents use a grant gives the caller now
	// (session_secret_grants.go). A launch with no caller to ask, or a build with no grants
	// wired, leaves it nil: none.
	grantedSecrets func(context.Context) ([]GrantedSecret, error)
	// belowEdition asks which secrets the caller was granted and the running edition does
	// not give, for the run to say so (askSecretsBelowEdition). nil says nothing.
	belowEdition func(context.Context) []SecretBelowEdition
	// person is whom these questions are about: the caller, or the launcher a queued launch
	// or the engine's own resume restored. A resume compares it with the run's launcher
	// (launcherGrants). The zero value is nobody in particular.
	person auth.PersonRef
	// grantee is the actor of the account whose grants grantedSecrets asks when that is not
	// person: the launcher of a session another person resumes. The record of a secret's use
	// names it (session_secret_door.go). "" is person's own.
	grantee string
	// attachesSecrets asks, leaving no authorization record, whether the caller gives
	// secrets to a session as an administrator. It tells an administrator's own attach
	// from a binding kept for a grant on them (session_secret_grants.go). nil is no.
	attachesSecrets func() bool
	// secretStepUp asks for the step-up of giving a session a secret as an administrator
	// (session_secret_values.go), once the caller may give one. A launch with no caller to ask
	// leaves it nil.
	secretStepUp func() error
	// workspaceRights asks whether the caller holds, on the registered folder a launch or
	// resume names, the rights its session will exercise there (workspace_api.go): reading
	// alone for a session that runs Read only, which the operating system confines to reading.
	// A launch with no caller to ask leaves it nil.
	workspaceRights func(ref string, readOnly bool) error
	// folderHeld is the same question as the live session keeps it, asked for as long as it
	// runs of who the person is then (session_folder_hold.go), and folderAsOf the changes to
	// folder rights this node had seen when the launch began. A launch with no caller to ask
	// leaves both zero.
	folderHeld func(ctx context.Context, ref string, readOnly bool) error
	folderAsOf uint64
	// networkAccess asks the organization's policy rules whether the caller may start a
	// session with network access (launch_network_policy.go). A launch with no caller to
	// ask, or a build with no policy rules wired, leaves it nil.
	networkAccess func(network bool) error
	// providerReach asks which addresses a provider record's launch probe may reach for
	// the caller (providerReachFor). A launch with no caller to ask leaves it nil, falling
	// back to ProviderReachOf.
	providerReach func(context.Context, ProviderRecord) ProviderReach
}

// refuseModel is the model question for the model a launch or resume will run.
func (a callerAsks) refuseModel(chosen string) error {
	if a.modelAccess == nil {
		return nil
	}
	return a.modelAccess(chosen)
}

// errLaunchFolderUnavailable answers a launch or resume in a folder the caller sees but
// may not work in as its owner: a leaver's «My files» an administrator manages. A folder
// the caller may not see is refused as one never registered (seenFolder). It says which
// input and what to do.
var errLaunchFolderUnavailable = &runErr{http.StatusNotFound,
	"The folder chosen for this session is not one of yours or no longer exists. Choose one of your folders, or My files, and start again."}

// refuseWorkspace is the folder question for the workspace a launch or resume names, for a
// session that runs under preset.
func (a callerAsks) refuseWorkspace(ref, preset string) error {
	if a.workspaceRights == nil || ref == "" {
		return nil
	}
	err := a.workspaceRights(ref, preset == PresetReadOnly)
	var re *runErr
	if errors.As(err, &re) && re.status == http.StatusNotFound {
		return errLaunchFolderUnavailable
	}
	return err
}

// askCallerQuestions settles MayRunUnrestricted and MayUseSecretEnv for the terms
// as they are now, after the template and the profile policy have been applied:
// "full" and "auto" ask the first (refuseUnrestrictedFor), secret_env, git_read, credentials
// and env_allow ask the second (refuseSecretEnvFor, refuseGitReadFor, refuseCredentialsFor,
// refuseEnvAllowFor). Any other launch asks neither.
func (p *CreateRunParams) askCallerQuestions() {
	if p.asks.runUnrestricted != nil && needsRunAdministration(p.PermissionMode) {
		p.MayRunUnrestricted = p.asks.runUnrestricted()
	}
	if p.asks.secretEnv != nil && (len(p.SecretEnv) > 0 || p.GitRead != "" || len(p.Credentials) > 0 || len(p.EnvAllow) > 0) {
		p.MayUseSecretEnv = p.asks.secretEnv()
	}
}

// prepareLaunchTerms applies the current template before the profile's session
// policy on create, work launches, queued launches and resume. Template terms are
// approval-bound; a profile mode only defaults a launch that names neither a mode
// nor a template. Both sources must be applied before the governance gates.
//
// Resume supplies the policy from its revalidated stored profile. A new launch
// resolves its selected profile here, before any claim, credential or persistence.
func (m *Module) prepareLaunchTerms(ctx context.Context, tenant model.TenantID, p *CreateRunParams, resumePolicy sessionPolicy) (templateDTO, []mergeConflict, error) {
	// The department's default template governs a launch that names none, so it is named
	// before the template is applied. Its standards are not read when nobody asks.
	var standing *launchStanding
	if !p.resuming {
		var err error
		if standing, err = p.standingOfLaunch(); err != nil {
			return templateDTO{}, nil, m.errStandardsUnreadable(err)
		}
	}
	defaulted, err := m.applyDepartmentDefaultTemplate(ctx, tenant, p, standing)
	if err != nil {
		return templateDTO{}, nil, err
	}
	// Edit files and run commands carries the engine's own rules, not a stored template:
	// they apply without the template catalog (permission_edits_and_commands.go).
	var tpl templateDTO
	var conflicts []mergeConflict
	if strings.TrimSpace(p.TemplateID) == EditsAndCommandsRef {
		err = applyEditsAndCommands(p)
		tpl = templateDTO{ID: EditsAndCommandsRef, Name: EditsAndCommandsTemplate, Builtin: true}
	} else {
		tpl, conflicts, err = m.applyLaunchTemplate(ctx, tenant, p)
	}
	if err != nil {
		if defaulted {
			err = m.errDefaultTemplate(standing, err)
		}
		return templateDTO{}, nil, err
	}
	if p.resuming {
		if p.ProviderHome != nil {
			// A resume runs under the profile it was launched under: a withdrawn assignment
			// stops it too. (A new launch is asked in resolveLaunchProfileInto, and reads the
			// profile the same way: with the engine's authority where its assignment decides.)
			read := ctx
			if p.asks.profileAccess != nil {
				read = launchConfig(ctx)
			}
			prof, err := m.GetProfile(read, tenant, p.ProviderHome.ProfileID)
			if err != nil {
				return templateDTO{}, nil, err
			}
			p.profileOwner = prof.OwnerRef
			if p.asks.profileAccess != nil {
				if err := p.asks.profileAccess(prof); err != nil {
					return templateDTO{}, nil, err
				}
				p.admittedProfile = prof.ID
			}
			if err := applySessionPolicy(p, p.ProviderHome.Driver, resumePolicy); err != nil {
				return templateDTO{}, nil, err
			}
		}
	} else {
		// Default only after the template merge: an empty mode is distinguishable
		// from a chosen mode, and must not produce a spurious merge conflict.
		if err := validateCreate(p); err != nil {
			return templateDTO{}, nil, err
		}
		if err := m.refuseUnsupportedIsolation(ctx, p.Isolation); err != nil {
			return templateDTO{}, nil, err
		}
		if err := m.resolveLaunchProfileInto(ctx, tenant, p); err != nil {
			return templateDTO{}, nil, m.attributedToDefault(defaulted, standing, err)
		}
	}
	if err := m.refuseRemoteInputs(*p); err != nil {
		return templateDTO{}, nil, err
	}
	if err := m.validateLaunchSpeed(ctx, tenant, p); err != nil {
		return templateDTO{}, nil, err
	}
	// The department's instructions go ahead of the launch's own, once the profile has said
	// which tool this is. A resume and a queued launch read them again, as they do the template.
	if err := m.applyDepartmentInstructions(ctx, tenant, p, standing); err != nil {
		return templateDTO{}, nil, err
	}
	// Every launch, a resume and a queued one too, hands Claude Code the exact id.
	resolveClaudeModelAlias(p)
	// A resume runs its stored model, so a withdrawn assignment stops it here. A new launch is
	// asked once the provider's default model is filled (createRun).
	if p.resuming {
		if err := p.asks.refuseModel(p.Model); err != nil {
			return templateDTO{}, nil, err
		}
	}
	if p.TimeoutSeconds > 0 && p.runDeadline.IsZero() {
		p.runDeadline = m.now().Add(time.Duration(p.TimeoutSeconds * float64(time.Second)))
	}
	if !p.runDeadline.IsZero() {
		remaining := p.runDeadline.Sub(m.now())
		if remaining <= 0 {
			return templateDTO{}, nil, conflictErr("run timeout reached")
		}
		if p.MaxDuration <= 0 || remaining < p.MaxDuration {
			p.MaxDuration = remaining
		}
	}
	if p.CostCapMicroUSD > 0 && p.costSpent >= p.CostCapMicroUSD {
		return templateDTO{}, nil, conflictErr("run cost cap reached")
	}
	return tpl, conflicts, nil
}
