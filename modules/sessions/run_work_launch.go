// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"crypto/sha256"

	"github.com/olivaresai/olivares/core/model"
)

// The shape of a work launch as the shared runtime path carries it (createRunInternal): only a
// work item's launch, which is Olivares AI Engineer (EDITIONS K2, runtime_work_launch.go), gives
// that path a work call; an ordinary launch passes none.

// WorkLaunchAttemptLeaseBind is the first K4 launch-attempt vocabulary. It is
// intentionally the value K2 already committed into runtimeWorkDispatchKey, so
// work-bound rows created before and after K4 share one verifiable key format.
const WorkLaunchAttemptLeaseBind = "lease-bind"

// WorkLaunchSpec is the private in-process request to turn one WorkItem
// generation into a supervised session. Runtime contains the ordinary launch
// choices; work authority is always re-read from the durable WorkItem/WorkLease.
//
// AuditActorRef is required. OwnerEpoch, WorkLeaseFence, AttemptKind, and
// DispatchKey may be omitted; the service fills them from the observed
// claimable generation. Supplying them turns each value into an exact
// precondition, which is what orchestration uses on durable replay.
type WorkLaunchSpec struct {
	WorkItemID      model.ID
	OwnerEpoch      int64
	WorkLeaseFence  int64
	AttemptKind     string
	DispatchKey     [sha256.Size]byte
	LeaseTTLSeconds int64
	// AuditActorRef is the canonical authenticated actor reference. Runtime.Actor
	// remains the display/audit principal (for example token:<credential>), while
	// the executor and Claim holder are derived exclusively from the WorkItem's
	// durable agent owner.
	AuditActorRef string
	Runtime       CreateRunParams
	// Schedule is set by a scheduled run, which no person launches: the session then
	// runs as the work item's owner agent, on that agent's own credential, once the
	// launch gate has verified the approval it names.
	Schedule *ScheduledLaunch
	// askedAgent is the owner agent createRunForWork asked the profile assignments for;
	// the reservation refuses a launch whose owner changed since.
	askedAgent string
}

type workLaunchReservation struct {
	itemID        model.ID
	workspaceID   model.ID
	ownerEpoch    int64
	leaseFence    int64
	attemptKind   string //nolint:unused // used by modules/sessions/runtime_work_launch.go (//go:build enterprise)
	dispatchKey   [sha256.Size]byte
	specHash      [sha256.Size]byte
	itemVersion   int64  //nolint:unused // used by modules/sessions/runtime_work_launch.go (//go:build enterprise)
	ttlSeconds    int64  //nolint:unused // used by modules/sessions/runtime_work_launch.go (//go:build enterprise)
	auditActorRef string //nolint:unused // used by modules/sessions/runtime_work_launch.go (//go:build enterprise)
	ownerRef      string
	claimHolder   string
}

type workLaunchCall struct {
	spec        WorkLaunchSpec
	reservation workLaunchReservation
	replayed    bool
}
