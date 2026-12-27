// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
	"github.com/olivaresai/olivares/modules/sessions/hookpep"
)

const sessionHookTokenPrefix = hookpep.SessionTokenPrefix

// The hook PEP asks its authenticator for the session plane by type assertion; this keeps a
// signature drift a compile error instead of a PEP that quietly stops masking session secrets.
var _ hookpep.SessionCredentials = (*sessionHookCredentials)(nil)

// freshStopEpoch rides the context of one Mint. The issuer read the stop history
// for this mint and put the answer in the scope, so the validator does not list the
// history a second time for the same launch. A stop engaged between the read and the
// publish leaves a bearer whose epoch is stale: its first use reads the history,
// finds the stop and refuses. A later use of a bearer carries no such value, so it
// always reads the history.
type freshStopEpoch struct {
	tenant   model.TenantID
	agentRef string
	epoch    string
}

type freshStopEpochKey struct{}

// sessionHookCredentials only adapts the shared credential service to the launch
// gate and legacy hook authenticator. It owns no separate identity or token map.
type sessionHookCredentials struct {
	*auth.SessionCredentials
	authr     *auth.Authenticator
	store     store.Store
	stopEpoch func(context.Context, model.TenantID, string) (string, error)
	boundURL  atomic.Value // string, set only after the engine owns the listener
	// scheduled is the runs a schedule-launch credential was minted for in this process:
	// their end withdraws it (releaseScheduleLaunch).
	scheduledMu sync.Mutex
	scheduled   map[scheduledRunKey]struct{}
}

type scheduledRunKey struct {
	tenant model.TenantID
	run    string
}

func newSessionHookCredentials(a *auth.Authenticator, st store.Store, m *sessions.Module, stops ...killSwitchGuard) *sessionHookCredentials {
	var stopEpoch func(context.Context, model.TenantID, string) (string, error)
	if len(stops) > 0 {
		if history, ok := stops[0].(interface {
			SessionStopEpoch(context.Context, model.TenantID, string) (string, error)
		}); ok {
			// The stop epoch is the engine's fence on its own credentials, read with the
			// engine's authority wherever it is asked: the launch of a person confined to a
			// department carries a Scope that cannot see the kill switches.
			stopEpoch = func(ctx context.Context, tenant model.TenantID, agent string) (string, error) {
				return history.SessionStopEpoch(api.DetachRequestContext(ctx), tenant, agent)
			}
		}
	}
	validate := func(ctx context.Context, scope auth.SessionScope) error {
		fresh, justRead := ctx.Value(freshStopEpochKey{}).(freshStopEpoch)
		if stopEpoch != nil {
			if !justRead || fresh != (freshStopEpoch{scope.TenantID, scope.AgentRef, scope.StopEpoch}) {
				epoch, err := stopEpoch(ctx, scope.TenantID, scope.AgentRef)
				if err != nil || epoch != scope.StopEpoch {
					return auth.ErrUnauthenticated
				}
			}
		} else if len(stops) > 0 && stops[0] != nil {
			state, err := stops[0].KillSwitchState(api.DetachRequestContext(ctx), scope.TenantID)
			if err != nil {
				return err
			}
			if _, stopped := state.Stopped(scope.AgentRef); stopped {
				return auth.ErrUnauthenticated
			}
		}
		if m == nil {
			return auth.ErrUnauthenticated
		}
		// A scoped stop (person, group, provider, node: A9 row 9.2) refuses the
		// session's next call at once; the sweep then reclaims its process.
		if len(stops) > 0 && stops[0] != nil {
			if dims, live := m.LiveStopDims(scope.TenantID, scope.RunRef); live && scopedStopSubject(dims) {
				state, err := stops[0].KillSwitchState(api.DetachRequestContext(ctx), scope.TenantID)
				if err != nil {
					return err
				}
				if _, _, stopped := state.StoppedSubject(sessionStopSubject(dims)); stopped {
					return auth.ErrUnauthenticated
				}
			}
		}
		lease, active, err := m.ActiveClaim(ctx, scope.TenantID, scope.SessionRef)
		if err != nil || !active || lease.Fence != scope.Fence || lease.Holder != scope.Holder {
			return auth.ErrUnauthenticated
		}
		return nil
	}
	var credentials *sessionHookCredentials
	credentials = &sessionHookCredentials{SessionCredentials: auth.NewSessionCredentials(a, validate, func(ctx context.Context, scope auth.SessionScope, user string) error {
		if m == nil {
			return auth.ErrUnauthenticated
		}
		// Retiring the owned process must outlive a canceled hook/approval request.
		stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		_, _, err := credentials.CheckOwnerAccess(stopCtx, scope.TenantID, scope.RunRef)
		if errors.Is(err, auth.ErrSessionAccessEnded) {
			return m.StopForAccessEnded(stopCtx, scope, user)
		}
		if errors.Is(err, auth.ErrSessionCredentialExpired) {
			return m.StopForCredentialExpiry(stopCtx, scope)
		}
		if err != nil {
			return err
		}
		return m.StopForAccessChange(stopCtx, scope, user)
	}), authr: a, store: st, stopEpoch: stopEpoch}
	if m != nil {
		m.SetSessionAccessCheck(credentials.CheckOwnerAccess)
		m.SetLaunchCredentialRelease(credentials.releaseScheduleLaunch)
	}
	return credentials
}

func (e *engine) hookCredentials() *sessionHookCredentials {
	if e.sessionHooks == nil {
		e.sessionHooks = newSessionHookCredentials(e.authr, e.store, e.sessionsMod, e.killSwitch)
	}
	return e.sessionHooks
}

func (c *sessionHookCredentials) provisioner() *sessionPEPProvisioner {
	return &sessionPEPProvisioner{endpoint: c.endpoint, mintLaunch: c.mint}
}

func (c *sessionHookCredentials) endpoint() string {
	endpoint, _ := c.boundURL.Load().(string)
	return endpoint
}

// bindEndpoint uses the socket the engine actually acquired, never a configured
// port that another process may own. A launch before binding refuses explicitly.
func (c *sessionHookCredentials) bindEndpoint(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || port == "" || port == "0" {
		return errors.New("session hook listener has no bound address")
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		addr = net.JoinHostPort("127.0.0.1", port)
	}
	scheme := "https"
	if hostIsLoopback(addr) {
		scheme = "http"
	}
	c.boundURL.Store(scheme + "://" + addr + "/")
	return nil
}

func (c *sessionHookCredentials) mint(ctx context.Context, tenant model.TenantID, intent sessions.LaunchIntent) (string, error) {
	if intent.Schedule != nil {
		return c.mintScheduled(ctx, tenant, intent)
	}
	if intent.OwnerSchedule != nil {
		return c.mintOwnerScheduled(ctx, tenant, intent)
	}
	return c.mintForPrincipalContext(ctx, intent.LauncherPrincipal, tenant, intent)
}

// mintScheduled mints the session credential of a scheduled run, which no person
// launched: the launch gate verified the run's approval before provisioning, and the
// session runs as its work item's owner agent on that agent's own credential, never the
// approver's or the schedule owner's. A scheduled launch that carries a person's
// credential is refused rather than given two launchers.
func (c *sessionHookCredentials) mintScheduled(ctx context.Context, tenant model.TenantID, intent sessions.LaunchIntent) (string, error) {
	if _, held := intent.LauncherPrincipal.Ref(); held || intent.AgentRef == "" || c.authr == nil {
		return "", auth.ErrUnauthenticated
	}
	system, err := auth.NewSystemOperator("sessions.scheduled-launch", "an approved scheduled run launches as its owner agent")
	if err != nil {
		return "", err
	}
	agent, err := c.authr.IssueAgentLaunchCredential(ctx, system, auth.AgentLaunchSpec{
		Tenant: tenant, AgentRef: intent.AgentRef, RunRef: intent.RunRef,
		ScheduleRef: intent.Schedule.ScheduleRef, ApprovalRef: intent.Schedule.ApprovalRef,
	})
	if err != nil {
		return "", err
	}
	return c.mintScoped(ctx, agent, tenant, intent)
}

// mintOwnerScheduled mints the session credential of a recurring session schedule's start.
// The owner who pressed run-now launches on their own credential, as any start of theirs.
// A start the schedule worker made has no credential behind it: the launch gate already
// passed every check of a start for the owner as their account is now, and the issuer
// mints the owner's schedule-launch credential for this one run, rebuilt from their account
// at each use, at base assurance, refused for any other run, and ended with their rights.
// A start that names a schedule of someone else, or carries an orchestration provenance
// too, is refused.
func (c *sessionHookCredentials) mintOwnerScheduled(ctx context.Context, tenant model.TenantID, intent sessions.LaunchIntent) (string, error) {
	owner, launcher := intent.OwnerSchedule.OwnerUserID, intent.LauncherPrincipal
	if owner.IsZero() || launcher.UserID != owner || intent.Schedule != nil || c.authr == nil {
		return "", auth.ErrUnauthenticated
	}
	if _, held := launcher.Ref(); held {
		return c.mintForPrincipalContext(ctx, launcher, tenant, intent)
	}
	if intent.Actor != "user:"+owner.String() {
		return "", auth.ErrUnauthenticated
	}
	system, err := auth.NewSystemOperator("sessions.schedule-worker", "a recurring session schedule starts its session for its owner")
	if err != nil {
		return "", err
	}
	p, err := c.authr.IssueScheduleLaunchCredential(ctx, system, auth.ScheduleLaunchSpec{
		Tenant: tenant, OwnerUserID: owner, RunRef: intent.RunRef,
		ScheduleRef: intent.OwnerSchedule.ScheduleRef, ScheduleName: intent.OwnerSchedule.ScheduleName,
		Node: intent.OwnerSchedule.Node,
	})
	if err != nil {
		return "", err
	}
	c.scheduledMu.Lock()
	if c.scheduled == nil {
		c.scheduled = map[scheduledRunKey]struct{}{}
	}
	c.scheduled[scheduledRunKey{tenant, intent.RunRef}] = struct{}{}
	c.scheduledMu.Unlock()
	token, err := c.mintScoped(ctx, p, tenant, intent)
	if err != nil {
		// A start refused after the issue leaves no credential behind.
		if rerr := c.releaseScheduleLaunch(context.WithoutCancel(ctx), tenant, intent.RunRef); rerr != nil {
			err = errors.Join(err, rerr)
		}
		return "", err
	}
	return token, nil
}

// releaseScheduleLaunch withdraws the schedule-launch credential of a run that ended (or
// whose start was refused), so it does not outlive the run. A run that has none is left as is.
func (c *sessionHookCredentials) releaseScheduleLaunch(ctx context.Context, tenant model.TenantID, run string) error {
	key := scheduledRunKey{tenant, run}
	c.scheduledMu.Lock()
	_, minted := c.scheduled[key]
	c.scheduledMu.Unlock()
	if !minted || c.authr == nil {
		return nil
	}
	if err := c.authr.RevokeScheduleLaunchCredentials(ctx, tenant, run); err != nil {
		return err
	}
	c.scheduledMu.Lock()
	delete(c.scheduled, key)
	c.scheduledMu.Unlock()
	return nil
}

func (c *sessionHookCredentials) mintForPrincipal(p auth.Principal, tenant model.TenantID, intent sessions.LaunchIntent) (string, error) {
	return c.mintForPrincipalContext(context.Background(), p, tenant, intent)
}

func (c *sessionHookCredentials) mintForPrincipalContext(ctx context.Context, p auth.Principal, tenant model.TenantID, intent sessions.LaunchIntent) (string, error) {
	if p.Actor() != intent.Actor {
		return "", auth.ErrUnauthenticated
	}
	return c.mintScoped(ctx, p, tenant, intent)
}

// mintScoped mints p's session credential, narrowed to the launch's canonical session.
func (c *sessionHookCredentials) mintScoped(ctx context.Context, p auth.Principal, tenant model.TenantID, intent sessions.LaunchIntent) (string, error) {
	// The canonical session, not the caller's hint, supplies the authz workspace.
	var workspace model.ID
	err := c.store.View(ctx, tenant, func(sc store.Scope) error {
		sid, err := sessions.ReadSessionIdentityInScope(ctx, sc, intent.ClaimSID)
		if err != nil {
			return err
		}
		workspace = sid.WorkspaceID
		if workspace.IsZero() {
			defaultWorkspace, err := sc.DefaultWorkspace(ctx)
			if err != nil {
				return err
			}
			workspace = defaultWorkspace.ID
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	var epoch string
	if c.stopEpoch != nil {
		epoch, err = c.stopEpoch(ctx, tenant, intent.AgentRef)
		if err != nil {
			return "", err
		}
		ctx = context.WithValue(ctx, freshStopEpochKey{}, freshStopEpoch{tenant, intent.AgentRef, epoch})
	}
	return c.Mint(ctx, p, auth.SessionScope{TenantID: tenant, WorkspaceID: workspace, FolderRef: firstNonEmptyStr(intent.WorkspaceRef, intent.RunRef), FolderPath: intent.FolderPath, HostFolderPath: intent.HostFolderPath, SessionRef: intent.ClaimSID, RunRef: intent.RunRef, AgentRef: intent.AgentRef, Holder: intent.Holder, Fence: intent.Fence, StopEpoch: epoch, Preset: intent.Preset(), AllowedTools: intent.AllowedTools,
		SecretEnv: strings.Join(redactedSecretNames(intent), ",")})
}

// redactedSecretNames names every secret the run's redactor withholds: the vault
// secrets given as environment, the package registry tokens, the repository
// read credential and the managed credentials. The hook and the approval apply that
// redactor to a tool input only when this is not empty.
func redactedSecretNames(intent sessions.LaunchIntent) []string {
	names := secretEnvNames(slices.Concat(intent.SecretEnv, intent.RegistrySecrets))
	if intent.GitRead != "" {
		names = append(names, "git_read<-"+intent.GitRead)
	}
	for _, name := range intent.Credentials {
		names = append(names, "credential<-"+name)
	}
	return names
}

func (c *sessionHookCredentials) Authenticate(ctx context.Context, token string) (auth.Principal, error) {
	if strings.HasPrefix(token, sessionHookTokenPrefix) {
		return c.SessionCredentials.Authenticate(ctx, token)
	}
	p, err := c.authr.Authenticate(ctx, token)
	if err == nil {
		err = auth.RequireOwnPassword(p)
	}
	if err != nil {
		return auth.Principal{}, err
	}
	return p, nil
}

// ResolvesStopHistory reports whether resolving this credential already checks the live stop history.
func (c *sessionHookCredentials) ResolvesStopHistory() bool { return c.stopEpoch != nil }

// scopedStopSubject reports whether a session has a dimension a scoped stop can name.
func scopedStopSubject(d sessions.StopDims) bool {
	return d.OwnerRef != "" || len(d.GroupRefs) > 0 || len(d.ProviderRefs) > 0 || d.NodeRef != ""
}
