// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bufio"
	"context"
	"errors"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
	"github.com/olivaresai/olivares/core/store"
)

const (
	// defaultBootResumeConcurrency caps how many stopped sessions launch concurrently on
	// engine boot so a restart never spawns a thundering herd of ~180 MiB tool processes.
	defaultBootResumeConcurrency = 4
	// defaultBootResumeMaxFallback is the conservative cap used when host memory cannot be
	// read from /proc/meminfo.
	defaultBootResumeMaxFallback = 12
	// bootResumeHeadroomMiB reserves RAM for the OS and the Olivares engine itself before
	// sizing how many sessions may auto-resume on boot.
	bootResumeHeadroomMiB = 1024
	// bootResumePerSessionMiB is the conservative RAM budget per resumed AI tool process.
	bootResumePerSessionMiB = 256
	// bootResumeHibernatedDetail records why an overflow idle session was transitioned to
	// hibernated on boot instead of OOM-looping the host.
	bootResumeHibernatedDetail = "deferred automatic resume on boot to stay within host memory budget; send a message or resume to wake"
)

// WithMaxBootResumes overrides the maximum number of sessions automatically resumed on
// engine start before overflow idle sessions are transitioned to hibernated.
// Values <= 0 use the host available memory budget derived from /proc/meminfo.
func WithMaxBootResumes(limit int) Option {
	return func(m *Module) {
		m.rt.maxBootResumes = limit
	}
}

// WithBootResumeConcurrency overrides how many sessions may resume in parallel on engine
// start. Values <= 0 use defaultBootResumeConcurrency.
func WithBootResumeConcurrency(n int) Option {
	return func(m *Module) {
		m.rt.bootResumeConcurrency = n
	}
}

func (m *Module) bootResumeConcurrency() int {
	if m.rt.bootResumeConcurrency > 0 {
		return m.rt.bootResumeConcurrency
	}
	return defaultBootResumeConcurrency
}

// bootResumeBudget returns how many sessions may auto-resume globally on engine boot
// without risking an OOM loop on a memory-constrained host (e.g. 4 GiB RAM with 22+ sessions).
func (m *Module) bootResumeBudget() int {
	if m.rt.maxBootResumes > 0 {
		return m.rt.maxBootResumes
	}
	memMiB, ok := readHostMemAvailableMiB("/proc/meminfo")
	if !ok {
		return defaultBootResumeMaxFallback
	}
	avail := memMiB - bootResumeHeadroomMiB
	if avail <= 0 {
		return 2
	}
	budget := avail / bootResumePerSessionMiB
	if budget < 2 {
		return 2
	}
	return budget
}

// readHostMemAvailableMiB reads MemAvailable from /proc/meminfo, falling back to MemTotal
// when MemAvailable is absent.
func readHostMemAvailableMiB(path string) (int, bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	var totalKB int
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "MemAvailable:"):
			if kb, ok := parseMeminfoKiB(line); ok {
				return kb / 1024, true
			}
		case strings.HasPrefix(line, "MemTotal:"):
			if kb, ok := parseMeminfoKiB(line); ok {
				totalKB = kb
			}
		}
	}
	if totalKB > 0 {
		return totalKB / 1024, true
	}
	return 0, false
}

func parseMeminfoKiB(line string) (int, bool) {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return 0, false
	}
	kb, err := strconv.Atoi(fields[1])
	if err != nil || kb <= 0 {
		return 0, false
	}
	return kb, true
}

// engineResumeDetail is the run ledger's line for a resume the engine made by itself.
const engineResumeDetail = "resumed automatically after the engine stopped"

// stopReadAgainDetail is that line for a run the engine had ended because it could not read the
// emergency stop (stopUnreadReason).
const stopReadAgainDetail = "resumed automatically: the emergency stop can be read again and none covers the session"

// updateReaskDetail is the run ledger's line for a start or a resume the engine asked again by
// itself because the engine an update replaced could not finish it (launchesFailedByTheUpdate).
const updateReaskDetail = "started again after the update: the engine the update replaced could not start it"

// updateReaskKey marks, on the context of the engine's own resume, a launch asked again after an
// update (engineResumeNote).
type updateReaskKey struct{}

// WithUpdateWindow is the span in which an engine that an update outlived still ran while the new
// binary was at its path: from the moment the update put that file there to this engine's start.
// The composition root gives it only when this start follows an update (the binary the previous
// start recorded is not this one). Every start or resume that ended failed in it, before its
// program ran, is asked again by this engine as after a restart (launchesFailedByTheUpdate): the
// person does nothing. Zero values give no window.
func WithUpdateWindow(from, to time.Time) Option {
	return func(m *Module) {
		if !from.IsZero() && to.After(from) {
			m.rt.updateFrom, m.rt.updateTo = from, to
		}
	}
}

// engineResumeWorkerKey names the one background pass in approvalWorkers, so a
// second recovery while it runs (a leader promotion) starts no duplicate and
// Stop cancels and waits for it like the approval waiters.
const engineResumeWorkerKey = "engine-stopped-runs"

// engineResumeKey carries, on the context of the engine's own resume, the launcher
// restored for that run. Only the recovery pass below sets it.
type engineResumeKey struct{}

func withEngineResume(ctx context.Context, launcher auth.Principal) context.Context {
	return context.WithValue(ctx, engineResumeKey{}, launcher)
}

func engineResumeFrom(ctx context.Context) (auth.Principal, bool) {
	launcher, ok := ctx.Value(engineResumeKey{}).(auth.Principal)
	return launcher, ok
}

// engineResumeNote is the ledger detail of a resume made by the engine's own recovery, of a run
// whose reason was previousReason.
func engineResumeNote(ctx context.Context, previousReason string) string {
	if _, ok := ctx.Value(limitResumeKey{}).(limitResumeAttempt); ok {
		return "resumed by schedule after usage reset"
	}
	if updateReask, _ := ctx.Value(updateReaskKey{}).(bool); updateReask {
		return updateReaskDetail
	}
	if _, ok := engineResumeFrom(ctx); ok {
		if strings.HasPrefix(previousReason, stopUnreadReason) {
			return stopReadAgainDetail
		}
		return engineResumeDetail
	}
	return ""
}

// resumeEngineStoppedRuns runs again, in the background, every run that the engine's
// own stop ended (stopAllRuns marks it with engineStoppedReason, and terminateForKillSwitch
// with stopUnreadReason when it could not read the emergency stop) or that a crashed
// engine left behind (engineDiedReason). A run stopped by a person, by the idle policy
// or by its own exit carries another reason and stays stopped. Each run resumes as its
// launcher, restored the way a queued launch restores its own: the credential the run
// was launched with is revalidated now (Dependencies.QueuedLaunchAuthorization), so a
// login that was revoked, expired or rotated, or a launcher no longer allowed to write
// the run, leaves it stopped. The same gates as a person's resume then apply: a run they
// refuse (full permissions or vault secrets without the launcher's administration, a
// retired profile, a launch gate) stays stopped, says why in the log, and is tried again
// at the next start; one that an emergency stop covers stays stopped until a person resumes
// it (stopCoversReason); a launch that began and failed does not return. A run that can never
// resume by itself (no kept credential, an agent's, a login that ended) is counted in one
// line per tenant, not logged one by one at every start. A pass that is given only asks for those runs
// (liveKey) and for no other. It reports whether the pass began:
// it does not while another one runs or the engine stops.
func (m *Module) resumeEngineStoppedRuns(tenants []model.TenantID, only map[string]bool) bool {
	m.rt.mu.Lock()
	if m.rt.approvalWorkersStopped {
		m.rt.mu.Unlock()
		return false
	}
	if m.rt.approvalWorkers == nil {
		m.rt.approvalWorkers = map[string]context.CancelFunc{}
	}
	if _, running := m.rt.approvalWorkers[engineResumeWorkerKey]; running {
		m.rt.mu.Unlock()
		return false
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.rt.approvalWorkers[engineResumeWorkerKey] = cancel
	m.rt.approvalWG.Add(1)
	m.rt.mu.Unlock()
	go func() {
		defer func() {
			cancel()
			m.rt.mu.Lock()
			delete(m.rt.approvalWorkers, engineResumeWorkerKey)
			m.rt.mu.Unlock()
			m.rt.approvalWG.Done()
		}()
		m.resumeStoppedRuns(ctx, tenants, only)
	}()
	return true
}

type bootResumeCandidate struct {
	tenant     model.TenantID
	row        model.Record
	isReasked  bool
	hasCutTurn bool
	priority   int
}

func (m *Module) resumeTenantsEngineStoppedRuns(ctx context.Context, tenants []model.TenantID) {
	m.resumeStoppedRuns(ctx, tenants, nil)
}

func (m *Module) resumeStoppedRuns(ctx context.Context, tenants []model.TenantID, only map[string]bool) {
	waitingByTenant := make(map[model.TenantID]*atomic.Int64, len(tenants))
	var candidates []bootResumeCandidate

	for _, tenant := range tenants {
		if ctx.Err() != nil {
			return
		}
		waiting := &atomic.Int64{}
		waitingByTenant[tenant] = waiting

		// A run a person stopped is never resumed, but a process a crashed engine left behind
		// for it, not yet confirmed ended, is ended at every start (endUnconfirmedStops).
		m.endUnconfirmedStops(ctx, tenant)
		// What was read is resumed even when a listing failed: the others are tried again at the next start.
		rows, err := m.engineStoppedRuns(ctx, tenant)
		if err != nil && ctx.Err() == nil {
			m.warnf("sessions: cannot list all the runs the engine stopped; those not read stay stopped until the next start or a person resumes them",
				"tenant", tenant.String(), "err", redactErr(err))
		}
		// The launches the engine an update outlived could not finish in its last seconds are asked
		// again, as the runs it stopped are.
		failed, err := m.launchesFailedByTheUpdate(ctx, tenant)
		if err != nil && ctx.Err() == nil {
			m.warnf("sessions: cannot list all the launches that failed while the update replaced the engine; those not read stay failed until a person resumes them",
				"tenant", tenant.String(), "err", redactErr(err))
		}
		reasked := map[string]bool{}
		for _, row := range failed {
			reasked[row.String(colRunRef)] = true
		}
		rows = append(rows, failed...)
		for _, row := range rows {
			if ctx.Err() != nil {
				return
			}
			// Explicitly skip any hibernated session (defense-in-depth alongside query filters).
			if isHibernatedRecord(row) || only != nil && !only[liveKey(tenant, row.String(colRunRef))] {
				continue
			}
			// A person's own wait for an approval goes on by itself (recoverResumeWaits).
			if _, _, _, waits := keptResumeWait(row); waits && m.rt.QueuedLaunchAuthorization != nil {
				if _, reads := m.rt.LaunchGate.(LaunchApprovalReader); reads {
					continue
				}
			}
			// Filter out runs that cannot auto-resume BEFORE consuming any boot budget slot.
			runRef := row.String(colRunRef)
			_, hasCred := resumeCredentialOf(row)
			if m.rt.QueuedLaunchAuthorization == nil || !hasCred || row.String(colRunAgentRef) != "" {
				m.forgetUnreadStop(m.unreadStopOf(tenant, runRef)) // asking again changes nothing
			}
			switch {
			case m.rt.QueuedLaunchAuthorization == nil:
				waiting.Add(1)
				m.debugf("sessions: a run the engine stopped stays stopped: this engine has no way to restore its launcher",
					"tenant", tenant.String(), "run_ref", runRef)
				continue
			case !hasCred:
				waiting.Add(1)
				m.debugf("sessions: a run the engine stopped stays stopped: it records no launcher credential to resume it with",
					"tenant", tenant.String(), "run_ref", runRef)
				continue
			case row.String(colRunAgentRef) != "":
				waiting.Add(1)
				m.debugf("sessions: a run the engine stopped stays stopped: an agent drives it, and only its driver resumes it",
					"tenant", tenant.String(), "run_ref", runRef)
				continue
			}

			// Prioritize sessions with an active cut turn or restart-cut approval, then
			// update-reasked launches, then those with a message in their queue, then most
			// recently active.
			p := 0
			cut, _, cerr := m.cutTurnAndRecentContinuations(ctx, tenant, runRef)
			hasCutTurn := cerr == nil && cut
			switch {
			case hasCutTurn:
				p = 4
			case strings.Contains(row.String(colReason), approvalCutDetail):
				p = 3
			case reasked[runRef]:
				p = 2
			case m.hasQueuedMessages(ctx, tenant, runRef):
				p = 1
			}
			candidates = append(candidates, bootResumeCandidate{
				tenant:     tenant,
				row:        row,
				isReasked:  reasked[runRef],
				hasCutTurn: hasCutTurn,
				priority:   p,
			})
		}
	}

	if len(candidates) > 0 {
		sort.SliceStable(candidates, func(i, j int) bool {
			if candidates[i].priority != candidates[j].priority {
				return candidates[i].priority > candidates[j].priority
			}
			return candidates[i].row.String(colLastActivityAt) > candidates[j].row.String(colLastActivityAt)
		})

		// Enforce ONE global host memory budget across all tenants so N tenants never
		// multiply boot RAM usage by N.
		budget := m.bootResumeBudget()
		if budget > 0 && len(candidates) > budget {
			overflow := candidates[budget:]
			candidates = candidates[:budget]
			deferredByTenant := map[model.TenantID]int{}
			resumingByTenant := map[model.TenantID]int{}
			for _, cand := range candidates {
				resumingByTenant[cand.tenant]++
			}
			for _, cand := range overflow {
				if ctx.Err() != nil {
					return
				}
				if m.hibernateBootOverflowRun(ctx, cand.tenant, cand.row, cand.hasCutTurn, cand.isReasked) {
					deferredByTenant[cand.tenant]++
				}
			}
			for tenant, deferred := range deferredByTenant {
				if deferred > 0 {
					m.warnf("sessions: deferred automatic resume of excess stopped sessions to hibernated state to stay within host memory budget",
						"tenant", tenant.String(), "resuming", resumingByTenant[tenant], "hibernated", deferred, "budget", budget)
				}
			}
		}

		sem := make(chan struct{}, m.bootResumeConcurrency())
		var wg sync.WaitGroup
	loop:
		for _, cand := range candidates {
			if ctx.Err() != nil {
				break
			}
			select {
			case <-ctx.Done():
				break loop
			case sem <- struct{}{}:
			}
			if ctx.Err() != nil {
				<-sem
				break loop
			}
			wg.Add(1)
			go func(cand bootResumeCandidate) {
				defer wg.Done()
				defer func() { <-sem }()
				m.resumeOneEngineStoppedRun(ctx, cand.tenant, cand.row, cand.isReasked, waitingByTenant[cand.tenant])
			}(cand)
		}
		wg.Wait()
	}

	for _, tenant := range tenants {
		if w := waitingByTenant[tenant]; w != nil && w.Load() > 0 {
			m.warnf("sessions: runs the engine stopped cannot resume by themselves and stay stopped until a person resumes them or deletes them; debug logging names each",
				"tenant", tenant.String(), "runs", w.Load())
		}
	}
}

func (m *Module) resumeOneEngineStoppedRun(ctx context.Context, tenant model.TenantID, row model.Record, isReasked bool, waiting *atomic.Int64) {
	if ctx.Err() != nil {
		return
	}
	runRef := row.String(colRunRef)
	// A run that waits for continueUnreadStops waits no more once this has an answer for it. It is
	// asked again only when the database, or something else that should answer, failed (again).
	unread, again := m.unreadStopOf(tenant, runRef), false
	defer func() {
		if !again {
			m.forgetUnreadStop(unread)
		}
	}()
	// A run only a person can resume now: counted below, named at debug level.
	stays := func(why string, args ...any) {
		waiting.Add(1)
		m.debugf("sessions: a run the engine stopped stays stopped: "+why,
			append([]any{"tenant", tenant.String(), "run_ref", runRef}, args...)...)
	}
	credential, ok := resumeCredentialOf(row)
	switch {
	case m.rt.QueuedLaunchAuthorization == nil:
		stays("this engine has no way to restore its launcher")
		return
	case !ok:
		stays("it records no launcher credential to resume it with")
		return
	case row.String(colRunAgentRef) != "":
		stays("an agent drives it, and only its driver resumes it")
		return
	}
	principal, err := m.rt.QueuedLaunchAuthorization(ctx, tenant, credential, row.String(model.ColID), model.ID(row.String(colRunAuthzWorkspaceID)))
	if errors.Is(err, auth.ErrUnauthenticated) || errors.Is(err, store.ErrNotFound) {
		stays("its launcher's credential no longer authorizes the resume", "err", redactErr(err))
		return
	}
	if err != nil {
		again = true
		if ctx.Err() == nil {
			m.warnf("sessions: a run the engine stopped could not have its launcher restored; it is tried again at the next start",
				"tenant", tenant.String(), "run_ref", runRef, "err", redactErr(err))
		}
		return
	}
	// No successor starts while the process the stopped engine left behind may still
	// run: it is ended first, or the run stays stopped and says why.
	if gone, err := m.lostProcessGone(ctx, tenant, runRef, principal.Actor(), principal.ActorKind()); err != nil || !gone {
		again = err != nil
		if err != nil && ctx.Err() == nil {
			m.warnf("sessions: a run the engine stopped could not have its stopped engine's process read; it is tried again at the next start",
				"tenant", tenant.String(), "run_ref", runRef, "err", redactErr(err))
		}
		return
	}
	// The launcher's account is fenced as a queued launch's is: an offboard that commits
	// between the revalidation above and the resume's writes refuses them.
	// A cut turn whose tool call waited on a person's approval is continued saying so.
	resumeCtx := withApprovalCut(withQueuedLaunchUser(withEngineResume(ctx, principal), principal.UserID), row.String(colReason))
	if isReasked {
		resumeCtx = context.WithValue(resumeCtx, updateReaskKey{}, true)
	}
	_, err = m.resumeRun(resumeCtx, tenant, runRef, principal.Actor(), principal.ActorKind(), "")
	// A refusal is an answer. A failure is none: the next check reads what became of the run.
	var refusal *runErr
	again = err != nil && (!errors.As(err, &refusal) || refusal.status >= http.StatusInternalServerError)
	if waitApr, intent, ok := waitingApprovalFrom(err); ok && waitApr.ref != "" {
		again = false
		m.rememberPendingResumeIntent(tenant, runRef, waitApr.ref, intent)
		m.watchResumeApproval(tenant, runRef, waitApr.ref, intent, credential, row.String(model.ColID), model.ID(row.String(colRunAuthzWorkspaceID)), true)
	}
	// The run does not start by itself when that stop is lifted, now or at a later start.
	var covered *emergencyStopRefusal
	if errors.As(err, &covered) && !isReasked {
		if again = !m.holdUnderEmergencyStop(ctx, tenant, runRef); !again {
			return
		}
	}
	// A 409 is also what a launch gate's approval and an account fence answer. It means a
	// person got there first only when the run no longer awaits the engine's resume.
	if err != nil && ctx.Err() == nil && (!isRunConflict(err) || m.stillAwaitsEngineResume(ctx, tenant, runRef)) {
		m.warnf("sessions: the engine's resume of a run did not complete; a run still stopped is tried again at the next start or a person resumes it",
			"tenant", tenant.String(), "run_ref", runRef, "err", redactErr(err))
	}
}

func (m *Module) hibernateBootOverflowRun(ctx context.Context, tenant model.TenantID, row model.Record, hasCutTurn, isReasked bool) bool {
	state := row.String(colState)
	reason := row.String(colReason)
	switch {
	case state == stateStopped && endedByTheEngine(reason):
	case isReasked && m.failedByTheUpdate(row):
	default:
		return false
	}
	// Preserve restart-cut approval and cut-turn markers in the deferred hibernation reason
	// so the recovery banner and continuation stay intact when the session later resumes.
	targetReason := bootHibernatedReason
	switch {
	case strings.Contains(reason, approvalCutDetail):
		targetReason = bootHibernatedReason + "; " + approvalCutDetail
	case hasCutTurn:
		targetReason = bootHibernatedReason + "; cut_turn"
	}
	runRef := row.String(colRunRef)
	release, err := m.lockRunControl(ctx, tenant, runRef)
	if err != nil {
		return false
	}
	defer release()
	// A session that somebody stopped while it ended stays stopped: a message does not wake it.
	if stopped, err := m.heldStop(ctx, tenant, runRef); stopped {
		if err != nil && ctx.Err() == nil {
			m.warnf("sessions: a stop of a session that the server had ended could not be recorded yet", "run_ref", runRef, "err", redactErr(err))
		}
		return false
	}
	// Confirm any surviving process left behind by a crashed engine is ended and gone
	// before marking this overflow run hibernated (matching the base boot-recovery loop).
	if gone, err := m.lostProcessGone(ctx, tenant, runRef, model.ActorSystem, model.ActorSystem); err != nil || !gone {
		if err != nil && ctx.Err() == nil {
			m.warnf("sessions: boot overflow run could not have its stopped engine's process read; leaving stopped",
				"tenant", tenant.String(), "run_ref", runRef, "err", redactErr(err))
		}
		return false
	}
	toState := ""
	if state == stateFailed {
		toState = stateStopped
	}
	_, err = m.transition(ctx, tenant, runRef, transitionInput{
		event:      "hibernated_on_boot",
		toState:    toState,
		actor:      model.ActorSystem,
		actorKind:  model.ActorSystem,
		detail:     bootResumeHibernatedDetail,
		keepReason: true,
		guard: func(cur model.Record) error {
			curState := cur.String(colState)
			if curState == stateStopped && endedByTheEngine(cur.String(colReason)) {
				return nil
			}
			if isReasked && m.failedByTheUpdate(cur) {
				return nil
			}
			return conflictErr("run no longer awaits boot resume")
		},
		mutate: func(cur model.Record) {
			cur[colReason] = targetReason
		},
	})
	return err == nil
}

// ceilingLeft is the session time a run had left when it was stopped: the ceiling its last
// start armed (colTemplateCeiling) less the time from that start to the stop. The engine's
// own resume arms it instead of the template's full time, so a restart never grants the
// time again; the downtime of a clean stop is not the session's (a run a crashed engine left
// behind counts until the recovery that stopped it). ok is false when the row does not say:
// no ceiling, or a run that predates the columns.
func ceilingLeft(rec model.Record) (time.Duration, bool) {
	secs := rec.Int(colTemplateCeiling)
	started, err := model.ParseTimestamp(rec.String(colStartedAt))
	if secs <= 0 || err != nil {
		return 0, false
	}
	stopped, err := model.ParseTimestamp(rec.String(colStoppedAt))
	if err != nil {
		return 0, false
	}
	return time.Duration(secs)*time.Second - stopped.Time().Sub(started.Time()), true
}

// stillAwaitsEngineResume reports whether the run is still stopped with the engine's reason,
// or still failed with an update launch failure, true when it cannot be read: a refusal must
// then be logged, never taken for a person's.
func (m *Module) stillAwaitsEngineResume(ctx context.Context, tenant model.TenantID, runRef string) bool {
	d, err := m.getRun(ctx, tenant, runRef)
	return err != nil || (d.State == stateStopped && endedByTheEngine(d.Reason)) || (d.State == stateFailed && launchFailedByUpdateReason(d.Reason))
}

// launchesFailedByTheUpdate reads the tenant's runs whose start or resume ended failed before
// their program ran due to a confinement, network-boundary, or binary-mismatch failure inside
// the update window (WithUpdateWindow): the engine the update outlived made them, with the new
// binary at its path, in the seconds before the update restarted it. Nothing when this start
// follows no update.
func (m *Module) launchesFailedByTheUpdate(ctx context.Context, tenant model.TenantID) ([]model.Record, error) {
	if m.rt.updateFrom.IsZero() {
		return nil, nil
	}
	rows, err := m.runsWhere(ctx, tenant, eq(colState, stateFailed))
	var out []model.Record
	for _, row := range rows {
		if m.failedByTheUpdate(row) {
			out = append(out, row)
		}
	}
	return out, err
}

// failedByTheUpdate reports whether the run's start or resume ended failed before its program ran
// due to a confinement, network-boundary, or binary-mismatch launch failure inside the update
// window: what launchesFailedByTheUpdate lists, and what the resume checks again on the row it
// is about to change. A running program killed by a signal (exit -1, e.g. SIGKILL/OOM) and
// non-upgrade launch failures (work launch bind, missing tool binary, bad dir/config, policy or
// driver refusals) are never matched.
func (m *Module) failedByTheUpdate(rec model.Record) bool {
	if m.rt.updateFrom.IsZero() || rec.String(colState) != stateFailed {
		return false
	}
	if !launchFailedByUpdateReason(rec.String(colReason)) {
		return false
	}
	at, err := model.ParseTimestamp(rec.String(model.ColUpdatedAt))
	if err != nil {
		return false
	}
	t := at.Time()
	return !t.Before(m.rt.updateFrom) && t.Before(m.rt.updateTo)
}

// launchFailedByUpdateReason reports whether a failed run's stored reason is a confinement,
// network-boundary, or binary-mismatch launch failure before its program ran (including a
// 1.0.0/1.0.1 proc!=nil "launch_error" where finalize had no failureDetail), distinct from
// any exit of a running program ("exit ...") or non-upgrade refusal.
func launchFailedByUpdateReason(reason string) bool {
	if reason == "" || strings.HasPrefix(reason, "exit ") {
		return false
	}
	if strings.HasPrefix(reason, networkBoundaryErrPrefix) {
		return !strings.Contains(reason, ": chdir ")
	}
	if reason == "launch_error" || strings.HasPrefix(reason, "launch_error;") {
		return true
	}
	for _, marker := range []string{
		coreconfine.EngineReplaced,
		coreconfine.EngineReplacedRemedy,
		"unexpected confinement argument",
		"invalid explicit confinement payload",
		"mount layer: no valid descriptor",
		"mount layer: no payload",
	} {
		if strings.Contains(reason, marker) {
			return true
		}
	}
	return false
}

// engineStoppedRuns reads the tenant's stopped runs whose reason is the engine's own: the
// clean stop in full, and an emergency stop it could not read and the crash by their opening
// (the detail after it varies). The store's
// LIKE may be case-insensitive, so endedByTheEngine has the last word on every row. A listing
// that fails returns the rows read before it with its error.
func (m *Module) engineStoppedRuns(ctx context.Context, tenant model.TenantID) ([]model.Record, error) {
	var out []model.Record
	var errs []error
	for _, reason := range []model.Filter{
		eq(colReason, engineStoppedReason),
		eq(colReason, engineStoppedApprovalCutReason),
		{Column: colReason, Op: model.OpLike, Value: stopUnreadReason + "%"},
		{Column: colReason, Op: model.OpLike, Value: engineDiedReason + "%"},
	} {
		rows, err := m.stoppedRunsWhere(ctx, tenant, reason)
		errs = append(errs, err)
		for _, row := range rows {
			if endedByTheEngine(row.String(colReason)) {
				out = append(out, row)
			}
		}
	}
	return out, errors.Join(errs...)
}

func (m *Module) stoppedRunsWhere(ctx context.Context, tenant model.TenantID, reason model.Filter) ([]model.Record, error) {
	return m.runsWhere(ctx, tenant, eq(colState, stateStopped), reason)
}

// runsWhere reads every run of the tenant the filters match, page by page.
func (m *Module) runsWhere(ctx context.Context, tenant model.TenantID, filters ...model.Filter) ([]model.Record, error) {
	q := model.Query{Limit: 200, Filters: filters}
	var out []model.Record
	for {
		var rows []model.Record
		var page model.Page
		if err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(runKind)
			if err != nil {
				return err
			}
			rows, page, err = repo.List(ctx, q)
			return err
		}); err != nil {
			return nil, err
		}
		out = append(out, rows...)
		if !page.HasMore || page.Cursor == "" {
			return out, nil
		}
		if q.Cursor == page.Cursor {
			return nil, errors.New("engine-stopped run listing cursor did not advance")
		}
		q.Cursor = page.Cursor
	}
}

// bindResumeCredential records, for the engine's own resume, a verifier fingerprint of the
// credential that launched the run: references only, never bearer material. A launch whose
// credential cannot be bound still starts; that run just does not resume by itself.
func (m *Module) bindResumeCredential(ctx context.Context, runRef string, c auth.QueuedCredential) auth.QueuedCredential {
	if c.ID.IsZero() || c.Seal != "" || m.rt.QueuedCredentialCapture == nil {
		return c
	}
	bound, err := m.rt.QueuedCredentialCapture(ctx, c)
	if err != nil {
		m.warnf("sessions: the launcher's credential could not be kept for an automatic resume; this run will not resume by itself",
			"run_ref", runRef, "err", redactErr(err))
		return c
	}
	return bound
}

// resumeCredentialOf reads the credential a run was launched with, false when it records none.
func resumeCredentialOf(row model.Record) (auth.QueuedCredential, bool) {
	c := auth.QueuedCredential{
		ID: model.ID(row.String(colRunResumeCredentialID)), UserID: model.ID(row.String(colRunLauncherUserID)),
		Kind: auth.PrincipalKind(row.String(colRunResumeCredentialKind)), Version: row.Int(colRunResumeCredentialVersion),
		Seal: row.String(colRunResumeCredentialSeal),
	}
	return c, !c.ID.IsZero() && !c.UserID.IsZero() && c.Seal != ""
}
