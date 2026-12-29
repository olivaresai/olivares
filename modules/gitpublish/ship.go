// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitpublish

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode"

	gp "github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A ship is one decision made of the three steps a person takes by hand: commit
// the session's folder, push that commit, open the pull request. Each step is
// the module's own (the sessions module's confined commit, Push and
// OpenPullRequest, each admitted as the caller), so a ship adds no authority: it
// orders them, refuses before the commit what it can, and names the reason.
//
// The ship's operation id keys both effects ("<id>:push" and "<id>:pr"), so a
// retry replays their receipts instead of publishing again.

// The states of a ship.
const (
	ShipShipped          = "shipped"
	ShipAwaitingApproval = "awaiting_approval"
	ShipIncomplete       = "incomplete"
)

const (
	// shipOpMax leaves room for the effect suffix inside the 128 characters an operation id has.
	shipOpMax       = 100
	shipMessageMax  = 8192
	shipGateSubject = "gitpublish.target"
	// FolderGateSubject is the subject of an approval of a publication to a folder's own
	// remote: a session's request, decided as a session's tool request is.
	FolderGateSubject = "gitpublish.folder"
)

// ShipInput is one ship. Target and SessionRun name where the work is and where
// it goes; Message is the commit message, needed only when the folder has
// changes. Base defaults to the target's first merge base.
type ShipInput struct {
	Target            model.ID
	OperationID       string
	SessionRun        string
	Message           string
	Title, Body, Base string
	Draft             bool
}

// ShipResult is how far the ship got. Push and PullRequest are the receipts of
// the steps that ran; PullRequestError is the refusal of a pull request that
// could not be opened after the push applied.
type ShipResult struct {
	State            string
	Branch, Commit   string
	Committed        bool
	CommittedPaths   []string
	LeftOut          []gp.LeftChange
	LeftOutTruncated bool
	Approval         string
	Secret           FoundSecret // as the Receipt's
	Push             *Receipt
	PullRequest      *Receipt
	PullRequestURL   string
	PullRequestError string
}

func (in ShipInput) check() *Error {
	if !opRe.MatchString(in.OperationID) || len(in.OperationID) > shipOpMax {
		return errInvalid
	}
	if id, err := model.ParseID(in.SessionRun); err != nil || id.String() != in.SessionRun {
		return errInvalid
	}
	if len(in.Message) > shipMessageMax || in.Title == "" || len(in.Title) > 256 || len(in.Body) > 65536 || (in.Base != "" && !validBranch(in.Base)) {
		return errInvalid
	}
	if strings.IndexFunc(in.Title, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) >= 0 {
		return errInvalid
	}
	return nil
}

// Ship commits, pushes and opens the pull request for a session run's folder.
// With a policy asking for review, it stops before the push as
// ShipAwaitingApproval; the same call, once a second person approved, goes on.
func (m *Module) Ship(ctx context.Context, c Caller, in ShipInput) (ShipResult, error) {
	if e := in.check(); e != nil {
		return ShipResult{}, e
	}
	if m.opts.Work == nil || m.opts.Gate == nil {
		return ShipResult{}, errUnavailable
	}
	tg, withPR, err := m.shipPreflight(ctx, c, &in)
	if err != nil {
		return ShipResult{}, err
	}
	head, err := m.opts.Work.CommitRun(ctx, c.Principal, c.Tenant, tg.Workspace, in.SessionRun, in.Message)
	if err != nil {
		return ShipResult{}, commitError(err)
	}
	res := ShipResult{Branch: head.Branch, Commit: head.Commit, Committed: head.Committed,
		CommittedPaths: head.Paths, LeftOut: head.LeftOut, LeftOutTruncated: head.Truncated}
	branch := head.Branch
	if !strings.HasPrefix(branch, tg.PushPrefix) {
		branch = tg.PushPrefix + branch
	}
	push := PushInput{Target: tg.ID, OperationID: in.OperationID + ":push", Ref: "refs/heads/" + branch, Commit: head.Commit, Tree: head.Tree, SessionRun: in.SessionRun}
	// The read feeds the commit into the server repository and asks the host,
	// as the push will: what it refuses, it refuses before anyone reviews it.
	read, err := m.read(ctx, c, tg.Workspace, spec{effect: effectPush, perm: permPush, action: actionPush, host: gp.EffectPush, target: tg.ID,
		req: Requested{Ref: push.Ref, Commit: push.Commit, Tree: push.Tree}, branch: branch, session: in.SessionRun, ship: in.OperationID})
	if err != nil {
		return res, err
	}
	if len(read.paths) == 0 {
		if !head.Committed && (len(head.LeftOut) > 0 || head.Truncated) {
			// The folder has changes, and none is this session's: Ship says so, not Git,
			// and carries the left-out list so callers (CLI and console) can name them.
			return res, &Error{Code: "nothing_to_ship", Status: http.StatusConflict, Reason: "nothing_of_this_session",
				LeftOut: head.LeftOut, LeftOutTruncated: head.Truncated,
				message: fmt.Sprintf("Nothing this session changed is left to commit. The folder's other changes (%d) were not made by this session's turns and stay uncommitted.", len(head.LeftOut))}
		}
		return res, refuse("nothing_to_ship", http.StatusConflict)
	}
	lease, priorProposal, err := m.shipLease(ctx, c, tg.ID, push.OperationID, read.tip)
	if err != nil {
		return res, err
	}
	push.ExpectedOld, push.Proposal = lease, priorProposal
	if e := push.check(); e != nil {
		return res, e
	}
	// The push asks the approval policy for the whole ship, under the ship's
	// operation id. A ship the module has already pushed for is a retry: it
	// replays that push's receipt and is not asked again.
	ps := pushSpec(push)
	ps.ship, ps.published = in.OperationID, read.published
	if withPR {
		ps.pullBase = in.Base // the approval is for the whole ship, so it is of what both change
	}
	ps.reason = fmt.Sprintf("Push commit %s to %s on publication target %s, then open a pull request into %s.", push.Commit, push.Ref, tg.ID, in.Base)
	pushed, err := m.publish(ctx, c, ps)
	if err != nil {
		return res, err
	}
	if pushed.Answer == ShipAwaitingApproval {
		res.State, res.Approval, res.Secret = ShipAwaitingApproval, pushed.Approval, pushed.Secret
		return res, nil
	}
	// A retry replays a push that was approved with its base: into another base it is a request that
	// nobody approved. A push that recorded no base was sent on its own under this ship's operation
	// id, or by an earlier release: what was asked for it stands for the target's first base only (planOf).
	was := pushed.Intent
	otherBase := withPR && cmp.Or(was.Requested.Base, tg.MergeBases[0]) != in.Base
	if otherBase && (was.Proposal.Approval != "" || was.Requested.Base == "") {
		return res, withIntent(refuse("operation_conflict", http.StatusConflict), was.ID)
	}
	res.Push, res.State = &pushed, ShipIncomplete
	if !landed(pushed) {
		return res, nil
	}
	if !withPR {
		res.State = ShipShipped
		return res, nil
	}
	pr := PullRequestInput{Target: tg.ID, OperationID: in.OperationID + ":pr", HeadRef: branch, Base: in.Base,
		Commit: head.Commit, Title: in.Title, Body: in.Body, Draft: in.Draft, Proposal: pushed.Intent.Proposal, SessionRun: in.SessionRun}
	var pull Receipt
	if e := pr.check(); e != nil {
		err = e
	} else {
		// The ship was approved as one decision, at its push. No policy asked for that push when it
		// went for another base: the pull request into this one asks what the policy says now.
		prs := pullRequestSpec(pr)
		prs.approved, prs.launcher = !otherBase, was.SessionLauncher
		prs.reason = fmt.Sprintf("Open a pull request for commit %s into %s on publication target %s.", pr.Commit, pr.Base, tg.ID)
		pull, err = m.publish(ctx, c, prs)
	}
	var refused *Error
	if errors.As(err, &refused) {
		res.PullRequestError = refused.Code
		return res, nil
	}
	if err != nil {
		return res, err
	}
	if pull.Answer == ShipAwaitingApproval {
		res.State, res.Approval, res.Secret = ShipAwaitingApproval, pull.Approval, pull.Secret
		return res, nil
	}
	res.PullRequest = &pull
	if landed(pull) {
		res.State = ShipShipped
		res.PullRequestURL = m.changeLinker(ctx, c, tg)(pull.Intent.Observed.Number)
	}
	return res, nil
}

// shipPreflight is everything that can refuse a ship before the folder is
// committed: the caller's authority for the push and the pull request, the
// approved bindings, the run in the target's workspace and the base.
func (m *Module) shipPreflight(ctx context.Context, c Caller, in *ShipInput) (Target, bool, error) {
	actx, cancel := m.admissionContext(ctx)
	defer cancel()
	tg, err := m.admitted(actx, c, "", in.Target, permPush, actionPush)
	if err != nil {
		return Target{}, false, err
	}
	cb, _, e := m.bindings(actx, c.Tenant, tg.Workspace, tg.CredentialBinding, tg.RepositoryBinding)
	if e != nil {
		return Target{}, false, e
	}
	caps := gp.TargetCapabilitiesFor(cb.Host)
	if !caps.Supports(gp.EffectPush, "") {
		return Target{}, false, errUnsupported
	}
	withPR := caps.Supports(gp.EffectPullRequest, "")
	if withPR {
		if _, err := m.admitted(actx, c, tg.Workspace, tg.ID, permPullRequest, actionPullRequest); err != nil {
			return Target{}, false, err
		}
		if in.Base == "" && len(tg.MergeBases) > 0 {
			in.Base = tg.MergeBases[0]
		}
		if !contains(tg.MergeBases, in.Base) {
			return Target{}, false, refuse("base_not_allowed", http.StatusUnprocessableEntity)
		}
	}
	if _, e := m.runPublisher(actx, c, tg, in.SessionRun); e != nil {
		return Target{}, false, e
	}
	if _, err := m.opts.Sessions.ReadRunWorkspacePath(actx, c.Tenant, tg.Workspace, in.SessionRun); errors.Is(err, store.ErrNotFound) {
		return Target{}, false, refuse("session_source_refused", http.StatusUnprocessableEntity)
	} else if err != nil {
		return Target{}, false, refuse("session_source_unavailable", http.StatusServiceUnavailable)
	}
	return tg, withPR, nil
}

// shipLease is the lease of the ship's push and the proposal of a push the
// module has seen under this operation id. Such a ship keeps the lease it
// pushed with, so its retry is the same request and replays its receipt, even
// though the host's tip has moved to the commit that push made. A new ship
// leases the tip it just read.
func (m *Module) shipLease(ctx context.Context, c Caller, target model.ID, op, tip string) (string, Proposal, error) {
	actx, cancel := m.admissionContext(ctx)
	defer cancel()
	lease := tip
	var proposal Proposal
	if err := m.data.View(actx, c.Tenant, func(sc store.Scope) error {
		prior, found, err := findByOperation(actx, sc, target, effectPush, op)
		if found {
			lease, proposal = prior.Requested.ExpectedOld, prior.Proposal
		}
		return err
	}); err != nil {
		return "", Proposal{}, storeError(err)
	}
	return lease, proposal, nil
}

// commitError names why the folder could not be committed: a refusal of the folder
// answers commit_refused with its one cause (reason) and that cause in words.
func commitError(err error) error {
	var refused *gp.CommitRefusal
	switch {
	case errors.As(err, &refused):
		return &Error{Code: "commit_refused", Status: http.StatusUnprocessableEntity, Reason: refused.Reason,
			message: strings.TrimPrefix(refused.Error(), gp.ErrLocalInput.Error()+": ")}
	case errors.Is(err, gp.ErrNoBranch):
		return refuse("no_branch", http.StatusConflict)
	case errors.Is(err, gp.ErrNoCommit):
		return refuse("no_commit", http.StatusConflict)
	case errors.Is(err, gp.ErrLocalInput):
		return refuse("commit_refused", http.StatusUnprocessableEntity)
	case errors.Is(err, store.ErrNotFound):
		return refuse("session_source_refused", http.StatusUnprocessableEntity)
	}
	return refuse("session_source_unavailable", http.StatusServiceUnavailable)
}

// landed reports a receipt whose effect is on the host.
func landed(r Receipt) bool { return r.Answer == StateApplied || r.Answer == StateAdopted }

// shipPlan binds an approval to the exact push: the target, ref, expected old
// tip (the lease), commit and tree, so an approval is for one push over one tip.
// The pull request's text is not what a person reviews here, so it is not in it.
func shipPlan(p PushInput) string {
	sum := sha256.Sum256([]byte("olivares.gitpublish.ship.v2\x00" + p.Target.String() + "\x00" + p.Ref + "\x00" + p.ExpectedOld + "\x00" + p.Commit + "\x00" + p.Tree))
	return hex.EncodeToString(sum[:])
}

// approve asks the tenant's approval policy for one publication: the one door
// every publishing route passes, a ship's push included. A detected credential
// (secrets, a ship's only) requires a person even without a policy. launcher is
// who launched the session the change comes from, zero for none, and changes
// lists what it changes, for a policy that decides by it. Pending and granted
// are answered as the decision; anything else refuses.
func (m *Module) approve(ctx context.Context, c Caller, tg Target, s spec, secrets []FoundSecret, launcher model.ID, changes func(context.Context) ([]string, error)) (GateDecision, *Error) {
	if m.opts.Gate == nil {
		return GateDecision{}, errUnavailable
	}
	consumer, reason := s.op, s.reason
	if s.ship != "" {
		consumer = s.ship
	}
	if reason == "" {
		reason = fmt.Sprintf("Publish %s on publication target %s.", strings.ReplaceAll(s.effect, "_", " "), tg.ID)
	}
	if len(secrets) > 0 {
		reason += credentialReason(secrets)
	}
	req := GateRequest{Action: "gitpublish." + s.effect, SubjectKind: shipGateSubject, SubjectRef: tg.ID.String(),
		PlanHash: planOf(c.Tenant, tg, s, secrets), RequestedBy: c.Principal.Actor(), ConsumerID: consumer, Reason: reason, RequireApproval: len(secrets) > 0, Changes: changes}
	if !launcher.IsZero() {
		req.LaunchedBy = auth.Principal{Kind: auth.KindUser, UserID: launcher}.Actor()
	}
	if !tg.Folder.IsZero() {
		// A folder's own remote: every publication waits for one approval, asked as the
		// session's, so supervision decides who gives it as for any tool request (the
		// person who launched the session, unless a policy names others).
		session := cmp.Or(s.session, s.from)
		if session == "" {
			return GateDecision{}, refuse("session_required", http.StatusUnprocessableEntity)
		}
		req.SubjectKind, req.SessionRef, req.RequireApproval = FolderGateSubject, session, true
		// The session's own person is who the request is decided by (as a tool request's
		// launcher), not whoever asks to publish: an administrator publishing another
		// person's session does not approve their own request.
		// Where the run records no launcher, it is the person who publishes: an API token's
		// own actor would name nobody.
		if person := cmp.Or(launcher, c.Principal.Person()); !person.IsZero() {
			req.RequestedBy = auth.Principal{Kind: auth.KindUser, UserID: person}.Actor()
		}
		req.LaunchedBy = req.RequestedBy
		if s.effect == effectPush {
			req.Reason = fmt.Sprintf("Publish commit %s of the session's folder to %s on the folder's remote, then open a pull request when the remote's server takes one.", s.req.Commit, s.branch)
			if len(secrets) > 0 {
				req.Reason += credentialReason(secrets)
			}
		}
	}
	// The plan binds who asks too: a session and its person or, for a target an administrator
	// wrote, who publishes, whatever credential they use. So an approval never answers another
	// person who publishes the same thing.
	asker := req.RequestedBy
	if person := c.Principal.Person(); tg.Folder.IsZero() && !person.IsZero() {
		asker = person.String()
	}
	plan := sha256.Sum256([]byte("olivares.gitpublish.asker.v1\x00" + req.PlanHash + "\x00" + req.SessionRef + "\x00" + asker))
	req.PlanHash = hex.EncodeToString(plan[:])
	decision, err := m.opts.Gate.Authorize(ctx, c.Tenant, req)
	var refused *Error
	switch {
	case errors.As(err, &refused):
		return GateDecision{}, refused // changes' own: the policy asks for what cannot be read
	case err != nil:
		return GateDecision{}, refuse("approval_unavailable", http.StatusServiceUnavailable)
	case decision.State == GatePending, decision.State == GateGranted:
		return decision, nil
	}
	return GateDecision{}, refuse("approval_denied", http.StatusForbidden)
}

// credentialReason tells whoever decides what an approval lets out, and whoever asked how to do
// without one.
func credentialReason(found []FoundSecret) string {
	return " Detected secret.credential in " + namedSecrets(found) + ": an approval publishes it. To publish without it, " + wayOut(found) + "."
}

// planOf binds an approval to the exact publication: a push's as shipPlan,
// any other effect's by its request, with no operation id or subject. A ship into another
// base than the target's first is for that base; one into the first keeps the plan of the push
// alone, which approvals given before a base was bound carry. One that lets
// credentials out is for those it named: the same commit sends more of its history
// once a branch of the remote is gone.
func planOf(tenant model.TenantID, tg Target, s spec, secrets []FoundSecret) string {
	var plan string
	if s.effect == effectPush {
		plan = shipPlan(PushInput{Target: s.target, Ref: s.req.Ref, ExpectedOld: s.req.ExpectedOld, Commit: s.req.Commit, Tree: s.req.Tree})
		if s.pullBase != "" && slices.Index(tg.MergeBases, s.pullBase) != 0 {
			sum := sha256.Sum256([]byte("olivares.gitpublish.ship-base.v1\x00" + plan + "\x00" + s.pullBase))
			plan = hex.EncodeToString(sum[:])
		}
	} else {
		s.op = ""
		plan = digestOf(tenant, s, Subject{})
	}
	if len(secrets) == 0 {
		return plan
	}
	sum := sha256.New()
	sum.Write([]byte("olivares.gitpublish.credentials.v1\x00" + plan))
	for _, f := range secrets {
		sum.Write([]byte("\x00" + f.Path + "\x00" + f.Commit))
	}
	return hex.EncodeToString(sum.Sum(nil))
}

// changeLinker names a pull request's page on the host, for the target's
// repository: the resolved web address is read once. It answers "" when that
// address is not known, so a link is shown only when it is certain.
func (m *Module) changeLinker(ctx context.Context, c Caller, tg Target) func(number int) string {
	none := func(int) string { return "" }
	resolver, ok := m.opts.Custody.(WebBaseResolver)
	if !ok {
		return none
	}
	actx, cancel := m.admissionContext(ctx)
	defer cancel()
	cb, rb, e := m.bindings(actx, c.Tenant, tg.Workspace, tg.CredentialBinding, tg.RepositoryBinding)
	if e != nil {
		return none
	}
	base, err := resolver.RepositoryWebBase(actx, c.Tenant, tg.Workspace, tg.RepositoryBinding)
	if err != nil {
		return none
	}
	return func(number int) string { return changeURL(base, cb.Host, rb, number) }
}

// changeURL is a pull request's page: the server's web origin (RepositoryWebBase,
// which has no repository path), then /owner/repo, then the host kind's own shape,
// the one commentLinkAllowed accepts. It answers "" when any part is not known.
func changeURL(base, hostKind string, rb RepositoryBinding, number int) string {
	if base == "" || rb.Owner == "" || rb.Name == "" || number <= 0 {
		return ""
	}
	path := "/pull/"
	switch {
	case hostKind == "gitlab":
		path = "/-/merge_requests/"
	case gp.GiteaFamily(hostKind):
		path = "/pulls/"
	}
	return strings.TrimRight(base, "/") + "/" + rb.Owner + "/" + rb.Name + path + strconv.Itoa(number)
}

// withLinks fills the page of every landed pull request among the intents, which
// belong to one target.
func (m *Module) withLinks(ctx context.Context, c Caller, target model.ID, intents []intentDTO) {
	var link func(int) string
	for i := range intents {
		in := &intents[i]
		if in.Effect != effectPullRequest || (in.State != StateApplied && in.State != StateAdopted) || in.Observed.Number <= 0 {
			continue
		}
		if link == nil {
			link = func(int) string { return "" }
			actx, cancel := m.admissionContext(ctx)
			var tg Target
			if err := m.data.View(actx, c.Tenant, func(sc store.Scope) error {
				var err error
				tg, err = loadTarget(actx, sc, target)
				return err
			}); err == nil {
				link = m.changeLinker(ctx, c, tg)
			}
			cancel()
		}
		in.Observed.URL = link(in.Observed.Number)
	}
}

type shipBody struct {
	OperationID string `json:"operation_id"`
	SessionRun  string `json:"session_run"`
	Message     string `json:"message"`
	Title       string `json:"title"`
	Body        string `json:"body"`
	Base        string `json:"base"`
	Draft       bool   `json:"draft"`
}

type shipDTO struct {
	State     string `json:"state"`
	Branch    string `json:"branch,omitempty"`
	Commit    string `json:"commit,omitempty"`
	Committed bool   `json:"committed"`
	// CommittedPaths are the paths this ship committed: this session's changes, and only
	// them. Empty when it committed nothing.
	CommittedPaths []string `json:"committed_paths"`
	// LeftOut are the folder's changes the ship left uncommitted, in the work tree, and why.
	LeftOut []leftOutDTO `json:"left_out"`
	// LeftOutTruncated: the folder holds more changes than the 200 listed.
	LeftOutTruncated bool   `json:"left_out_truncated,omitempty"`
	ApprovalID       string `json:"approval_id,omitempty"`
	// SecretPath is the first file in which the ship gives what looks like a credential, when it
	// waits for an approval because of it; the approval names them all. Without the approval:
	// remove it from the file, amend the commit and ship again.
	SecretPath string `json:"secret_path,omitempty"`
	// SecretCommit is the commit that gives it, when it is an earlier one, which the push sends
	// too. Rewrite it without the credential; a later commit that removes it leaves it in the
	// history. One that the remote has already stays: the branch is brought up to date.
	SecretCommit     string     `json:"secret_commit,omitempty"`
	Push             *intentDTO `json:"push,omitempty"`
	PullRequest      *intentDTO `json:"pull_request,omitempty"`
	PullRequestURL   string     `json:"pull_request_url,omitempty"`
	PullRequestError string     `json:"pull_request_error,omitempty"`
}

// leftOutDTO is a change of the folder a ship left out: its path, why (outside_session,
// other_session, other_person or unknown) and, only when it is the caller's own, the other session.
type leftOutDTO struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
	// SessionRun and SessionName name the caller's own other session that worked in the
	// folder; another person's session is never named.
	SessionRun  string `json:"session_run,omitempty"`
	SessionName string `json:"session_name,omitempty"`
}

func toShipDTO(r ShipResult) shipDTO {
	d := shipDTO{State: r.State, Branch: r.Branch, Commit: r.Commit, Committed: r.Committed, ApprovalID: r.Approval, SecretPath: r.Secret.Path, SecretCommit: r.Secret.Commit,
		PullRequestURL: r.PullRequestURL, PullRequestError: r.PullRequestError,
		CommittedPaths: r.CommittedPaths, LeftOut: make([]leftOutDTO, 0, len(r.LeftOut)), LeftOutTruncated: r.LeftOutTruncated}
	if d.CommittedPaths == nil {
		d.CommittedPaths = []string{}
	}
	for _, l := range r.LeftOut {
		d.LeftOut = append(d.LeftOut, leftOutDTO{Path: l.Path, Reason: l.Reason, SessionRun: l.SessionRun, SessionName: l.SessionName})
	}
	if r.Push != nil {
		p := toIntentDTO(r.Push.Intent, r.Push.Answer)
		d.Push = &p
	}
	if r.PullRequest != nil {
		p := toIntentDTO(r.PullRequest.Intent, r.PullRequest.Answer)
		d.PullRequest = &p
	}
	return d
}

// handleShip commits the named session run's folder, pushes the commit to a
// branch under the target's push prefix and opens the pull request, as one
// decision. It answers 200 when shipped, 202 while a second person has to
// approve or a step is not settled, and the module's refusal otherwise.
func (m *Module) handleShip(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var b shipBody
	if !decode(w, r, &b) {
		return
	}
	res, err := m.Ship(r.Context(), callerOf(mc), ShipInput{Target: idParam(r), OperationID: b.OperationID, SessionRun: b.SessionRun, Message: b.Message,
		Title: b.Title, Body: b.Body, Base: b.Base, Draft: b.Draft})
	if err != nil {
		writeErr(w, err)
		return
	}
	status := http.StatusOK
	if res.State != ShipShipped {
		status = http.StatusAccepted
	}
	writeResponse(w, status, toShipDTO(res))
}
