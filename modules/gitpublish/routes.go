// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitpublish

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	gp "github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// sealedRegistrar is the governed door, for the collection and for one stored
// row. A registrar without both mounts no mutation route: a governed route never
// falls back to Handle, nor one on a row to the collection's door.
type sealedRegistrar interface {
	HandleSealed(method, pattern string, perm auth.Permission, s api.SealedRoute, h api.ModuleHandler)
	HandleSealedEntity(method, pattern string, perm auth.Permission, s api.SealedRoute, ref api.EntityRef, h api.ModuleHandler)
}

func sealed(action auth.CedarAction, aal int) api.SealedRoute {
	s, err := api.SealRoute(api.RouteMetadata{RouteMetadata: auth.RouteMetadata{CedarAction: string(action), MinimumAAL: aal}})
	if err != nil {
		panic("gitpublish: route metadata: " + err.Error())
	}
	return s
}

// stored is the row a mutation acts on. Its door decides about the row's own
// workspace, so a person placed in a department is admitted to what their
// department holds. A refusal is told (403) to who reads the row and to a role
// that has the permission nowhere; for anyone else the row does not exist.
func stored(kind model.Kind) api.EntityRef {
	return api.EntityRef{
		Kind: kind, IDParam: "id", WorkspaceColumn: "workspace_id",
		ConcealDeniedAsNotFound: true, DeniedReadPermission: permTargetRead, DeniedRoleDisclosed: true,
	}
}

// APIRoutes implements api.Module. Reads mount on the ordinary doors;
// every mutation mounts through the sealed door with its Cedar action and AAL
// floor. Creating a target is decided on the collection, which has no row yet;
// every other mutation on its stored target or intent and that row's workspace.
// The in-handler admission (A1) then asks about the stored target again, as the
// exact credential, and holds that decision through the effect.
func (m *Module) APIRoutes(reg api.RouteRegistrar) {
	reg.Handle("GET", "/targets", permTargetRead, m.handleListTargets)
	reg.HandleEntity("GET", "/targets/{id}", permTargetRead, api.EntityRef{
		Kind: kindTarget, IDParam: "id", WorkspaceColumn: "workspace_id", ConcealDeniedAsNotFound: true,
	}, m.handleGetTarget)
	reg.HandleEntity("GET", "/targets/{id}/pull-requests", permTargetRead, api.EntityRef{
		Kind: kindTarget, IDParam: "id", WorkspaceColumn: "workspace_id", ConcealDeniedAsNotFound: true,
	}, m.handleHostPullRequests)
	reg.Handle("GET", "/bindings", permTargetAdmin, m.handleListBindings)
	reg.Handle("GET", "/intents", permTargetRead, m.handleListIntents)
	reg.Handle("GET", "/intents/{id}", permTargetRead, m.handleGetIntent)
	reg.Handle("GET", "/intents/{id}/observations", permTargetRead, m.handleObservations)

	door, ok := reg.(sealedRegistrar)
	if !ok {
		return
	}
	door.HandleSealed("POST", "/targets", permTargetAdmin, sealed(actionTarget, auth.AAL3), m.handleCreateTarget)
	target, intent := stored(kindTarget), stored(kindIntent)
	door.HandleSealedEntity("PUT", "/targets/{id}", permTargetAdmin, sealed(actionTarget, auth.AAL3), target, m.handleUpdateTarget)
	door.HandleSealedEntity("DELETE", "/targets/{id}", permTargetAdmin, sealed(actionTarget, auth.AAL3), target, m.handleDeleteTarget)
	door.HandleSealedEntity("POST", "/targets/{id}/pushes", permPush, sealed(actionPush, 0), target, m.publicationReply(m.handlePush))
	// A ship is a push and a pull request in one decision: its door is the push's,
	// and each effect is admitted again as the caller inside it.
	door.HandleSealedEntity("POST", "/targets/{id}/ships", permPush, sealed(actionPush, 0), target, m.holdReply(m.handleShip, m.shipBudget()))
	door.HandleSealedEntity("POST", "/targets/{id}/pull-requests", permPullRequest, sealed(actionPullRequest, 0), target, m.publicationReply(m.handlePullRequest))
	door.HandleSealedEntity("POST", "/targets/{id}/merges", permMerge, sealed(actionMerge, auth.AAL3), target, m.publicationReply(m.handleMerge))
	door.HandleSealedEntity("POST", "/targets/{id}/issue-comments", permIssueComment, sealed(actionIssueComment, 0), target, m.publicationReply(m.handleIssueComment))
	// Reconcile writes tenant state for an uncertain intent, so its door holds
	// the publish floor every publishing role carries — never the read
	// permission; admission then re-checks the intent's own effect permission.
	door.HandleSealedEntity("POST", "/intents/{id}/reconcile", permPush, sealed(actionReconcile, 0), intent, m.handleReconcile)
	door.HandleSealedEntity("POST", "/intents/{id}/abandon", permTargetAdmin, sealed(actionAbandon, auth.AAL3), intent, m.handleAbandon)
}

// publicationReply runs after the sealed door's authorization. Only an effect
// reply needs more than the server's ordinary write budget; admission and
// dispatch keep their existing deadlines, and streaming routes are untouched.
func (m *Module) publicationReply(h api.ModuleHandler) api.ModuleHandler {
	return m.holdReply(h, m.PublicationBudget())
}

// shipBudget is how long a ship may take until its reply is written: the read
// of the commit, the push and the pull request each have a publication's budget.
func (m *Module) shipBudget() time.Duration {
	return m.opts.AdmissionTimeout + 2*m.PublicationBudget()
}

// holdReply keeps the writer open for budget from the moment the handler runs.
func (m *Module) holdReply(h api.ModuleHandler, budget time.Duration) api.ModuleHandler {
	return func(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
		if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(budget)); err != nil && !errors.Is(err, http.ErrNotSupported) {
			// Refuse before any effect when the transport cannot set its deadline.
			writeErr(w, errUnavailable)
			return
		}
		// ErrNotSupported also covers in-process adapters such as ResponseRecorder,
		// which have no socket write timeout. Production writers support this
		// through the API's existing ResponseController unwrap chain.
		h(w, r, mc)
	}
}

// PublicationBudget is how long one publication may take until its reply is
// written: admission, the host write, settling, release and the reply itself.
// Every caller that answers a publication holds its writer open this long.
func (m *Module) PublicationBudget() time.Duration {
	return m.opts.AdmissionTimeout + m.opts.DispatchTimeout + 3*settleTimeout + releaseTimeout + replyTimeout
}

func callerOf(mc api.ModuleContext) Caller { return Caller{Principal: mc.Principal, Tenant: mc.Tenant} }

// decode reads a bounded body strictly. A field the contract does not
// accept (a secret reference, an endpoint, an installation id, a path) is
// field_not_accepted.
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := api.DecodeRequestBody(w, r, v, api.RequestBodySpec{MaxBytes: 1 << 20}); err != nil {
		code := "invalid_request"
		if strings.Contains(err.Error(), "unknown field") {
			code = "field_not_accepted"
		}
		writeResponse(w, http.StatusBadRequest, api.ErrorBody(code, api.RequestBodyErrorMessage(err, code)))
		return false
	}
	return true
}

// writeResponse retains this route family's media type, nil and cache policy.
func writeResponse(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Cache-Control", "no-store")
	if v == nil {
		v = json.RawMessage("null")
	}
	api.WriteJSON(w, status, v, "application/json")
}

func writeErr(w http.ResponseWriter, err error) {
	var e *Error
	if !errors.As(err, &e) {
		// An error no refusal of this module named. The store's sentinels this module
		// words itself go first (storeError: another tenant's or a confined folder is not
		// found); any other store or license refusal is answered as the product answers
		// it on every route (core/api's shared mapping); anything else stays
		// authority_unavailable.
		e = errUnavailable
		if err != nil {
			_ = errors.As(storeError(err), &e)
		}
		if e == errUnavailable {
			if status, body, ok := api.StoreErrorBodyForRequest(api.RequestContext(w), err); ok {
				writeResponse(w, status, body)
				return
			}
		}
	}
	message := e.Code
	if e.message != "" {
		message = e.message
	}
	body := api.ErrorBody(e.Code, message)
	if e.Path != "" {
		body["path"], body["class"] = e.Path, e.Class
	}
	if e.Commit != "" {
		body["commit"] = e.Commit
	}
	if e.Intent != "" {
		body["intent_id"] = e.Intent.String()
	}
	if e.Reason != "" {
		body["reason"] = e.Reason
	}
	if len(e.LeftOut) > 0 {
		out := make([]leftOutDTO, 0, len(e.LeftOut))
		for _, l := range e.LeftOut {
			out = append(out, leftOutDTO{Path: l.Path, Reason: l.Reason, SessionRun: l.SessionRun, SessionName: l.SessionName})
		}
		body["left_out"] = out
	}
	if e.LeftOutTruncated {
		body["left_out_truncated"] = true
	}
	if e.Code == "policy_unavailable" || e.Code == "rights_data_unavailable" {
		w.Header().Set("Retry-After", "5")
	}
	writeResponse(w, e.Status, body)
}

// Target DTO (CONTRACT-J10-S3 §3.3).
type targetDTO struct {
	ID                  string `json:"id"`
	WorkspaceID         string `json:"workspace_id"`
	Host                string `json:"host,omitempty"`
	CredentialBindingID string `json:"credential_binding_id,omitempty"`
	RepositoryBindingID string `json:"repository_binding_id,omitempty"`
	// Repository is where a push goes, for every reader: owner/name, or the path
	// of a plain Git remote. Absent when the repository is no longer approved.
	Repository string   `json:"repository,omitempty"`
	PushPrefix string   `json:"push_prefix"`
	MergeBases []string `json:"merge_bases"`
	Version    int64    `json:"version"`
	// FolderRef is the workspace_ref of the registered folder whose own remote this
	// target is (folder_targets.go): its registrar keeps it, no administrator writes it.
	FolderRef string `json:"folder_ref,omitempty"`
}

func toTargetDTO(t Target, admin bool) targetDTO {
	d := targetDTO{ID: t.ID.String(), WorkspaceID: t.Workspace.String(), PushPrefix: t.PushPrefix, MergeBases: t.MergeBases, Version: t.Version, FolderRef: t.FolderRef}
	if d.MergeBases == nil {
		d.MergeBases = []string{}
	}
	if admin {
		d.CredentialBindingID, d.RepositoryBindingID = t.CredentialBinding, t.RepositoryBinding
	}
	return d
}

// targetReadDTO resolves only approved credential metadata, after the target
// read transaction closes. It never opens a host or a repository. Revoked
// bindings leave the target readable without promising a host capability;
// lookup failures retain the route family's unavailable answer.
func (m *Module) targetReadDTO(ctx context.Context, tenant model.TenantID, t Target, admin bool) (targetDTO, error) {
	d := toTargetDTO(t, admin)
	if m.opts.Custody == nil {
		return d, nil
	}
	ctx, cancel := m.admissionContext(ctx)
	defer cancel()
	binding, err := m.opts.Custody.CredentialBinding(ctx, tenant, t.Workspace, t.CredentialBinding)
	if errors.Is(err, ErrBindingNotApproved) {
		return d, nil
	}
	if err != nil {
		return targetDTO{}, errUnavailable
	}
	if kind, ok := gp.LookupTargetKind(binding.Host); ok {
		d.Host = kind.Name()
	}
	if namer, ok := m.opts.Custody.(RepositoryNamer); ok {
		name, err := namer.RepositoryName(ctx, tenant, t.Workspace, t.RepositoryBinding)
		if err != nil && !errors.Is(err, ErrBindingNotApproved) {
			return targetDTO{}, errUnavailable
		}
		d.Repository = name
	}
	return d, nil
}

type requestedDTO struct {
	Ref            string `json:"ref,omitempty"`
	ExpectedOld    string `json:"expected_old,omitempty"`
	Commit         string `json:"commit,omitempty"`
	Tree           string `json:"tree,omitempty"`
	HeadRef        string `json:"head_ref,omitempty"`
	Base           string `json:"base,omitempty"`
	Number         int    `json:"number,omitempty"`
	ExpectedHead   string `json:"expected_head,omitempty"`
	Method         string `json:"method,omitempty"`
	Title          string `json:"title,omitempty"`
	State          string `json:"state,omitempty"`
	PullRequestURL string `json:"pull_request_url,omitempty"`
	CostMicroUSD   *int64 `json:"cost_micro_usd,omitempty"`
}

type observedDTO struct {
	Present        bool   `json:"present"`
	SHA            string `json:"sha,omitempty"`
	HeadSHA        string `json:"head_sha,omitempty"`
	Number         int    `json:"number,omitempty"`
	Merged         bool   `json:"merged"`
	MergeCommitSHA string `json:"merge_commit_sha,omitempty"`
	MergeTree      string `json:"merge_tree,omitempty"`
	CommentID      string `json:"comment_id,omitempty"`
	CommentURL     string `json:"comment_url,omitempty"`
	// URL is a pull request's page on the host, when the repository's address is known.
	URL    string `json:"url,omitempty"`
	Source string `json:"source,omitempty"`
	At     string `json:"at,omitempty"`
}

type acknowledgedDTO struct {
	Acknowledged bool   `json:"acknowledged"`
	Status       int    `json:"status,omitempty"`
	RequestID    string `json:"request_id,omitempty"`
	At           string `json:"at,omitempty"`
}

type intentDTO struct {
	ID               string          `json:"id"`
	TargetID         string          `json:"target_id"`
	TargetVersion    int64           `json:"target_version"`
	Effect           string          `json:"effect"`
	OperationID      string          `json:"operation_id"`
	Attempt          int64           `json:"attempt"`
	State            string          `json:"state"`
	Answer           string          `json:"answer,omitempty"`
	Reason           string          `json:"reason,omitempty"`
	Receipt          string          `json:"receipt"`
	Requested        requestedDTO    `json:"requested"`
	Observed         observedDTO     `json:"observed"`
	ContentMatch     *bool           `json:"content_match,omitempty"`
	Acknowledged     acknowledgedDTO `json:"acknowledged"`
	AuthorizedBy     string          `json:"authorized_by,omitempty"`
	DispatchDeadline string          `json:"dispatch_deadline,omitempty"`
	ReleaseFailure   string          `json:"release_failure,omitempty"`
	Proposal         *proposalDTO    `json:"proposal,omitempty"`
	// SessionRun is the session the publication came from, on every intent that has one.
	SessionRun string `json:"session_run,omitempty"`
}

// proposalDTO names the session run whose approved request the intent
// carries out and the approval that person gave.
type proposalDTO struct {
	SessionRun string `json:"session_run"`
	ApprovalID string `json:"approval_id"`
}

func toIntentDTO(in Intent, answer string) intentDTO {
	q := in.Requested
	d := intentDTO{
		ID: in.ID.String(), TargetID: in.Target.String(), TargetVersion: in.TargetVersion, Effect: in.Effect, OperationID: in.OperationID,
		Attempt: in.Attempt, State: in.State, Reason: in.Reason, Receipt: in.Receipt,
		Requested: requestedDTO{Ref: q.Ref, ExpectedOld: q.ExpectedOld, Commit: q.Commit, Tree: q.Tree, HeadRef: q.HeadRef, Base: q.Base, Number: q.Number, ExpectedHead: q.ExpectedHead, Method: q.Method, Title: q.Title,
			State: q.CommentState, PullRequestURL: q.PullRequestURL, CostMicroUSD: q.CostMicroUSD},
		Observed: observedDTO{Present: in.Observed.Present, SHA: in.Observed.SHA, HeadSHA: in.Observed.HeadSHA, Number: in.Observed.Number,
			Merged: in.Observed.Merged, MergeCommitSHA: in.Observed.MergeCommitSHA, MergeTree: in.Observed.MergeTree,
			CommentID: in.Observed.CommentID, CommentURL: in.Observed.CommentURL, Source: in.Observed.Source, At: ts(in.Observed.At)},
		Acknowledged:     acknowledgedDTO{Acknowledged: in.Acknowledged.Acknowledged, Status: in.Acknowledged.Status, RequestID: in.Acknowledged.RequestID, At: ts(in.Acknowledged.At)},
		AuthorizedBy:     in.AuthorizedBy,
		DispatchDeadline: ts(in.DispatchDeadline),
		ReleaseFailure:   in.ReleaseFailure,
	}
	if answer != in.State {
		d.Answer = answer
	}
	d.SessionRun = in.SessionRun
	if in.Proposal.SessionRun != "" {
		d.Proposal = &proposalDTO{SessionRun: in.Proposal.SessionRun, ApprovalID: in.Proposal.Approval}
	}
	if in.Effect == effectPullRequest && in.State == StateApplied {
		cm := in.ContentMatch
		d.ContentMatch = &cm
	}
	return d
}

// WriteReceipt maps a receipt, or its refusal, to its HTTP answer. The
// session publish tool answers with it, as the routes do. A publication waiting
// for a person's approval answers 202 as a ship waiting for one does.
func WriteReceipt(w http.ResponseWriter, r Receipt, err error) {
	if err != nil {
		writeErr(w, err)
		return
	}
	if r.Answer == ShipAwaitingApproval {
		writeResponse(w, http.StatusAccepted, toShipDTO(ShipResult{State: ShipAwaitingApproval, Approval: r.Approval, Secret: r.Secret}))
		return
	}
	status := http.StatusOK
	switch r.Answer {
	case StateUncertain, StateDispatching:
		status = http.StatusAccepted
	case StateRejected:
		status = http.StatusConflict
	}
	writeResponse(w, status, toIntentDTO(r.Intent, r.Answer))
}

func idParam(r *http.Request) model.ID { return model.ID(chi.URLParam(r, "id")) }

type targetBody struct {
	WorkspaceID         string   `json:"workspace_id"`
	CredentialBindingID string   `json:"credential_binding_id"`
	RepositoryBindingID string   `json:"repository_binding_id"`
	PushPrefix          string   `json:"push_prefix"`
	MergeBases          []string `json:"merge_bases"`
	ExpectedVersion     int64    `json:"expected_version"`
}

// handleCreateTarget records a publication target in a workspace: an approved
// credential binding, an approved repository binding, the branch prefix pushes
// must stay under and the allowed merge bases. It requires target
// administration at AAL3.
func (m *Module) handleCreateTarget(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var b targetBody
	if !decode(w, r, &b) {
		return
	}
	t, err := m.CreateTarget(r.Context(), callerOf(mc), TargetInput{Workspace: model.ID(b.WorkspaceID), CredentialBinding: b.CredentialBindingID, RepositoryBinding: b.RepositoryBindingID, PushPrefix: b.PushPrefix, MergeBases: b.MergeBases})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeResponse(w, http.StatusCreated, toTargetDTO(t, true))
}

// handleUpdateTarget replaces a publication target's bindings, push prefix and
// merge bases under optimistic concurrency, refusing a stale expected_version.
func (m *Module) handleUpdateTarget(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var b targetBody
	if !decode(w, r, &b) {
		return
	}
	if b.WorkspaceID != "" {
		writeResponse(w, http.StatusBadRequest, api.ErrorBody("field_not_accepted", "field_not_accepted"))
		return
	}
	t, err := m.UpdateTarget(r.Context(), callerOf(mc), idParam(r), TargetUpdate{ExpectedVersion: b.ExpectedVersion, CredentialBinding: b.CredentialBindingID, RepositoryBinding: b.RepositoryBindingID, PushPrefix: b.PushPrefix, MergeBases: b.MergeBases})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeResponse(w, http.StatusOK, toTargetDTO(t, true))
}

// handleDeleteTarget deletes a publication target that no dispatching, uncertain
// or abandoned intent still holds.
func (m *Module) handleDeleteTarget(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if err := m.DeleteTarget(r.Context(), callerOf(mc), idParam(r)); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// canAdmin reports whether the caller holds target:admin on t, for DTO
// exposure only; it authorizes nothing.
func (m *Module) canAdmin(ctx context.Context, c Caller, t Target) bool {
	if m.opts.Authority == nil {
		return false
	}
	ctx, cancel := m.admissionContext(ctx)
	defer cancel()
	_, err := m.opts.Authority.Admit(ctx, c.Principal, c.Tenant, Question{Permission: permTargetAdmin, Target: t.ID, Workspace: t.Workspace})
	return err == nil
}

// publicationRows is the wire envelope for targets, intents and observations.
type publicationRows[Row any] struct {
	Items api.JSONArray[Row] `json:"items"`
}

// Approved binding DTO: what a target create takes, never a secret, endpoint or path.
type bindingDTO struct {
	// ID is the credential_binding_id a target create takes.
	ID string `json:"id"`
	// Name is the roster row's name, as the administrator approved it.
	Name string `json:"name"`
	// Host is the row's kind: github, gitlab, git, gitea or forgejo.
	Host  string `json:"host"`
	Owner string `json:"owner,omitempty"`
	// Repositories are the repository_binding_id values a target may pair with ID.
	Repositories api.JSONArray[repositoryBindingDTO] `json:"repositories"`
}

type repositoryBindingDTO struct {
	// ID is the repository_binding_id a target create takes.
	ID string `json:"id"`
	// Repository is the path it publishes to: owner/name, or a plain remote's path.
	Repository string `json:"repository"`
}

// handleListBindings lists the credential and repository bindings approved for
// one workspace, to a caller who may administer its targets. It reads the
// roster only: no secret, no host call, no server repository.
func (m *Module) handleListBindings(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	workspace := model.ID(strings.TrimSpace(r.URL.Query().Get("workspace_id")))
	if workspace.IsZero() {
		writeResponse(w, http.StatusBadRequest, api.ErrorBody("invalid_request", "workspace_id is required"))
		return
	}
	lister, ok := m.opts.Custody.(BindingLister)
	if !m.wired() || !ok {
		writeErr(w, errUnavailable)
		return
	}
	ctx, cancel := m.admissionContext(r.Context())
	defer cancel()
	if _, err := m.opts.Authority.Admit(ctx, mc.Principal, mc.Tenant, Question{Permission: permTargetAdmin, Workspace: workspace}); err != nil {
		writeErr(w, authError(err))
		return
	}
	list, err := lister.ListBindings(ctx, mc.Tenant, workspace)
	if err != nil {
		writeErr(w, errUnavailable)
		return
	}
	out := make([]bindingDTO, 0, len(list))
	for _, b := range list {
		d := bindingDTO{ID: b.ID, Name: b.Name, Host: b.Host, Owner: b.Owner, Repositories: make([]repositoryBindingDTO, 0, len(b.Repositories))}
		for _, rb := range b.Repositories {
			d.Repositories = append(d.Repositories, repositoryBindingDTO{ID: rb.ID, Repository: rb.Repository}) //nolint:staticcheck // an explicit struct literal: the response names each field it sends, apart from the port's type
		}
		out = append(out, d)
	}
	writeResponse(w, http.StatusOK, publicationRows[bindingDTO]{Items: out})
}

// handleListTargets lists the publication targets the caller can read, without
// their credential and repository binding ids.
func (m *Module) handleListTargets(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var targets []Target
	err := mc.Data.View(r.Context(), func(sc store.Scope) error {
		recs, err := listAll(r.Context(), sc, kindTarget)
		for _, rec := range recs {
			targets = append(targets, targetFrom(rec))
		}
		return err
	})
	if err != nil {
		writeErr(w, storeError(err))
		return
	}
	out := make([]targetDTO, 0, len(targets))
	for _, t := range targets {
		d, err := m.targetReadDTO(r.Context(), mc.Tenant, t, false)
		if err != nil {
			writeErr(w, err)
			return
		}
		out = append(out, d)
	}
	writeResponse(w, http.StatusOK, publicationRows[targetDTO]{Items: out})
}

// handleGetTarget returns one publication target. Its credential and repository
// binding ids are included only for a caller who holds target administration on
// it.
func (m *Module) handleGetTarget(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var t Target
	err := mc.Data.View(r.Context(), func(sc store.Scope) error {
		var err error
		t, err = loadTarget(r.Context(), sc, idParam(r))
		return err
	})
	if err != nil {
		writeErr(w, storeError(err))
		return
	}
	d, err := m.targetReadDTO(r.Context(), mc.Tenant, t, m.canAdmin(r.Context(), callerOf(mc), t))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeResponse(w, http.StatusOK, d)
}

type pushBody struct {
	OperationID       string `json:"operation_id"`
	Ref               string `json:"ref"`
	ExpectedOld       string `json:"expected_old"`
	Commit            string `json:"commit"`
	Tree              string `json:"tree"`
	AcknowledgeIntent string `json:"acknowledge_intent"`
	SessionRun        string `json:"session_run"`
}

// handlePush pushes one exact commit to a branch under the target's push
// prefix, leased on the branch's expected current value, and returns the
// publication intent with its receipt. A named session run's folder first
// feeds the commit into the server repository.
func (m *Module) handlePush(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var b pushBody
	if !decode(w, r, &b) {
		return
	}
	rc, err := m.Push(r.Context(), callerOf(mc), PushInput{Target: idParam(r), OperationID: b.OperationID, Ref: b.Ref, ExpectedOld: b.ExpectedOld, Commit: b.Commit, Tree: b.Tree, AcknowledgeIntent: model.ID(b.AcknowledgeIntent), SessionRun: b.SessionRun})
	WriteReceipt(w, rc, err)
}

type prBody struct {
	OperationID       string `json:"operation_id"`
	HeadRef           string `json:"head_ref"`
	Base              string `json:"base"`
	Commit            string `json:"commit"`
	Title             string `json:"title"`
	Body              string `json:"body"`
	Draft             bool   `json:"draft"`
	AcknowledgeIntent string `json:"acknowledge_intent"`
}

// handlePullRequest opens a pull request from a branch under the target's push
// prefix into an allowed merge base, or adopts the matching open one, and
// returns the publication intent with its receipt.
func (m *Module) handlePullRequest(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var b prBody
	if !decode(w, r, &b) {
		return
	}
	rc, err := m.OpenPullRequest(r.Context(), callerOf(mc), PullRequestInput{Target: idParam(r), OperationID: b.OperationID, HeadRef: b.HeadRef, Base: b.Base, Commit: b.Commit, Title: b.Title, Body: b.Body, Draft: b.Draft, AcknowledgeIntent: model.ID(b.AcknowledgeIntent)})
	WriteReceipt(w, rc, err)
}

type mergeBody struct {
	OperationID        string `json:"operation_id"`
	Number             int    `json:"number"`
	ExpectedHead       string `json:"expected_head"`
	Method             string `json:"method"`
	ExpectedResultTree string `json:"expected_result_tree"`
	ExpectedBase       string `json:"expected_base"`
	AcknowledgeIntent  string `json:"acknowledge_intent"`
}

// handleMerge merges one pull request only while its head is still the reviewed
// expected_head, and returns the publication intent with the merge commit and
// tree it recorded.
func (m *Module) handleMerge(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var b mergeBody
	if !decode(w, r, &b) {
		return
	}
	rc, err := m.Merge(r.Context(), callerOf(mc), MergeInput{Target: idParam(r), OperationID: b.OperationID, Number: b.Number, ExpectedHead: b.ExpectedHead, Method: b.Method, ExpectedResultTree: b.ExpectedResultTree, ExpectedBase: b.ExpectedBase, AcknowledgeIntent: model.ID(b.AcknowledgeIntent)})
	WriteReceipt(w, rc, err)
}

type issueCommentBody struct {
	OperationID       string `json:"operation_id"`
	Number            int    `json:"number"`
	State             string `json:"state"`
	PullRequestURL    string `json:"pull_request_url"`
	CostMicroUSD      *int64 `json:"cost_micro_usd"`
	AcknowledgeIntent string `json:"acknowledge_intent"`
}

// handleIssueComment publishes one fixed run result to an issue.
func (m *Module) handleIssueComment(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var b issueCommentBody
	if !decode(w, r, &b) {
		return
	}
	rc, err := m.Comment(r.Context(), callerOf(mc), IssueCommentInput{Target: idParam(r), OperationID: b.OperationID, Number: b.Number, State: b.State, PullRequestURL: b.PullRequestURL, CostMicroUSD: b.CostMicroUSD, AcknowledgeIntent: model.ID(b.AcknowledgeIntent)})
	WriteReceipt(w, rc, err)
}

// handleReconcile reads the host again for one publication intent and records
// what it observed. It never dispatches, and only the requested effect, once
// observed, ends an uncertain intent.
func (m *Module) handleReconcile(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	rc, err := m.Reconcile(r.Context(), callerOf(mc), idParam(r))
	WriteReceipt(w, rc, err)
}

// handleAbandon records that an administrator takes responsibility for an
// unresolved publication intent, with a bounded reason. The intent keeps its
// conflict scope until a later request acknowledges it.
func (m *Module) handleAbandon(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var b struct {
		Reason string `json:"reason"`
	}
	if !decode(w, r, &b) {
		return
	}
	rc, err := m.Abandon(r.Context(), callerOf(mc), idParam(r), b.Reason)
	WriteReceipt(w, rc, err)
}

// handleListIntents lists the publication intents of one target, named by
// ?target_id, with what each requested, what the host was last observed to
// hold and its current state.
func (m *Module) handleListIntents(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	target := model.ID(r.URL.Query().Get("target_id"))
	if target == "" {
		writeErr(w, errInvalid)
		return
	}
	list, err := m.Intents(r.Context(), callerOf(mc), target)
	if err != nil {
		writeErr(w, err)
		return
	}
	out := make([]intentDTO, 0, len(list))
	for _, in := range list {
		out = append(out, toIntentDTO(in, in.State))
	}
	m.withLinks(r.Context(), callerOf(mc), target, out)
	writeResponse(w, http.StatusOK, publicationRows[intentDTO]{Items: out})
}

// handleGetIntent returns one publication intent: what it requested, what the
// host was last observed to hold, whether the host acknowledged the request,
// and its state.
func (m *Module) handleGetIntent(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	in, e := m.admitIntent(r.Context(), callerOf(mc), idParam(r), "", 0, false)
	if e != nil {
		writeErr(w, e)
		return
	}
	one := []intentDTO{toIntentDTO(in, in.State)}
	m.withLinks(r.Context(), callerOf(mc), in.Target, one)
	writeResponse(w, http.StatusOK, one[0])
}

// handleObservations lists every observation recorded for one publication
// intent: each host read, dispatcher outcome and refusal, with its attempt,
// result and time.
func (m *Module) handleObservations(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	list, err := m.Observations(r.Context(), callerOf(mc), idParam(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	out := make([]observationDTO, 0, len(list))
	for _, o := range list {
		out = append(out, observationDTO{Attempt: o.Attempt, Source: o.Source, Result: o.Result, HostObject: o.HostObject, Status: o.Status, RequestID: o.RequestID, At: o.At.UTC().Format(time.RFC3339Nano)})
	}
	writeResponse(w, http.StatusOK, publicationRows[observationDTO]{Items: out})
}

// observationDTO is one observation of an intent as handleObservations writes it.
type observationDTO struct {
	Attempt    int64  `json:"attempt"`
	Source     string `json:"source"`
	Result     string `json:"result"`
	HostObject string `json:"host_object,omitempty"`
	Status     int    `json:"status,omitempty"`
	RequestID  string `json:"request_id,omitempty"`
	At         string `json:"at"`
}

// DeleteTarget removes a target (target:admin, AAL3) that no unresolved
// intent still holds.
func (m *Module) DeleteTarget(ctx context.Context, c Caller, id model.ID) error {
	if !m.wired() {
		return errUnavailable
	}
	actx, cancel := m.admissionContext(ctx)
	defer cancel()
	var cur Target
	if err := m.data.View(actx, c.Tenant, func(sc store.Scope) error {
		var err error
		cur, err = loadTarget(actx, sc, id)
		return err
	}); err != nil {
		return storeError(err)
	}
	adm, e := m.admitTarget(actx, c, cur.ID, cur.Workspace)
	if e != nil {
		return e
	}
	// A folder's target leaves with the folder's remote, which its registrar removes.
	if !cur.Folder.IsZero() {
		return errFolderTarget
	}
	err := m.data.Mutate(actx, c.Tenant, func(sc store.Scope) error {
		now, err := txNow(actx, sc)
		if err != nil {
			return err
		}
		if err := adm.Lock(actx, sc, now); err != nil {
			return err
		}
		recs, err := listAll(actx, sc, kindIntent, eq("target_id", id.String()))
		if err != nil {
			return err
		}
		for _, rec := range recs {
			switch rec.String("state") {
			case StateDispatching, StateUncertain, StateAbandoned:
				return refuse("target_in_use", http.StatusConflict)
			}
		}
		repo, err := sc.Ext(kindTarget)
		if err != nil {
			return err
		}
		if err := repo.Delete(actx, id); err != nil {
			return err
		}
		return appendAudit(actx, sc, adm.Subject().Actor, adm.Subject().ActorKind, "gitpublish.target.deleted", kindTarget, id, targetMeta(cur))
	})
	return storeError(err)
}
