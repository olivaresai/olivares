// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package recording declares the tables of modules/recording. It is a Community
// package: a build that withholds modules/recording registers the same tables
// through its registry placeholder, so a binary swap between editions finds them.
package recording

import (
	"reflect"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Owned entity kinds and their physical tables (all within the 40-char cap).
const (
	SessionKind  model.Kind = "recording.session"
	SessionTable            = "recording_session" // 17 chars
	FrameKind    model.Kind = "recording.frame"
	FrameTable              = "recording_frame" // 15 chars
	ConfigKind   model.Kind = "recording.config"
	ConfigTable             = "recording_config" // 16 chars
)

// session columns: one privileged window of one credential in one tenant.
// Mutable lifecycle (active → sealed); its immutable evidence lives in the
// append-only frame trail plus the ledger anchors referenced from here.
const (
	ColSubject     = "subject"      // audit-actor of the recorded principal ("user:<id>"/"token:<id>")
	ColSubjectKind = "subject_kind" // "user" | "token"
	ColSubjectUser = "subject_user" // stable user id ("" for a standalone token)
	ColCred        = "cred"         // credential id (login-session id / token id) — the session anchor
	ColStatus      = "status"       // active | sealed
	ColOpenedAt    = "opened_at"
	ColLastAt      = "last_at"    // last recorded activity (idle-seal anchor)
	ColReserved    = "reserved"   // frame slots reserved by Gate
	ColWritten     = "written"    // frames actually appended; reserved>written = visible gap
	ColTipHash     = "tip_hash"   // hex chain tip over the session's frames
	ColOpenSeq     = "open_seq"   // ledger seq of the recording.session.open anchor
	ColAnchorSeq   = "anchor_seq" // ledger seq of the latest periodic anchor (0 = none yet)
	ColSealSeq     = "seal_seq"   // ledger seq of the recording.session.seal anchor (0 = unsealed)
	ColSealedAt    = "sealed_at"
	ColSealReason  = "seal_reason"      // idle | closed | breakglass_review | sweep | consent_change
	ColConsentAt   = "consent_at"       // AC-8 acknowledgement instant
	ColConsentMode = "consent_mode"     // required | notice | auto (how consent was satisfied)
	ColBGGrant     = "breakglass_grant" // bound break-glass grant id ("" = none)
	ColSummary     = "summary"          // DERIVED AI summary (never evidence)
	ColSummaryMeta = "summary_meta"     // {"derived":true,"generated_at":...,"source":...}
	ColRetention   = "retention_class"  // Retention key (no purge implemented here)
	// ColOpenGuard backs "at most one ACTIVE session per credential" at the DB
	// level: it holds OpenGuard while the session is active and NULL once sealed;
	// the unique (tenant_id, cred, open_guard) index treats NULLs as distinct on
	// both engines, mirroring the active_guard pattern.
	ColOpenGuard = "open_guard"
)

// OpenGuard is the sentinel ColOpenGuard holds while a session is active.
const OpenGuard = "open"

// frame columns: one module-route action on a recorded surface. APPEND-ONLY.
const (
	ColFrSession   = "session_id"
	ColFrIdx       = "idx" // 1-based, gap-free per session (chain order)
	ColFrAt        = "at"
	ColFrActor     = "actor"      // immediate audit-actor of the request
	ColFrActorKind = "actor_kind" // user | token
	ColFrActorUser = "actor_user" // stable user id behind the actor ("" if none)
	ColFrActAs     = "act_as"     // delegated subject (token-exchange act-as), "" if none
	ColFrNamespace = "namespace"  // module API namespace (the surface)
	ColFrMethod    = "method"
	ColFrPattern   = "pattern"    // chi route pattern (human-readable shape)
	ColFrPerm      = "perm"       // permission the route required
	ColFrParams    = "params"     // redacted URL parameters (JSON object, sorted keys)
	ColFrQueryKeys = "query_keys" // sorted query parameter NAMES, comma-joined ("" if none)
	ColFrStatus    = "http_status"
	ColFrOutcome   = "outcome"     // allowed | denied | rejected | error
	ColFrBodySHA   = "body_sha256" // hex digest of consumed request body ("" if no body)
	ColFrBodyBytes = "body_bytes"
	ColFrDurMS     = "dur_ms"
	ColFrPrevHash  = "prev_hash"  // hex; zero-hash at idx 1
	ColFrHash      = "hash"       // hex chain hash of this frame
	ColFrAnchorSeq = "anchor_seq" // ledger seq of the periodic anchor this frame triggered (0 = none)
)

// config columns: the per-tenant recording policy (one row per tenant).
const (
	ColCfgKey       = "cfg_key"    // constant "default" — backs the one-row-per-tenant unique index
	ColCfgNS        = "namespaces" // JSON array of recorded module namespaces (human operators)
	ColCfgConsent   = "consent"    // notice | required
	ColCfgIdleSecs  = "idle_seconds"
	ColCfgRetention = "retention_days" // Input; this module never purges
	ColCfgAI        = "ai_summaries"   // opt-in: the transcript leaves the trust boundary
	ColCfgUpdatedBy = "updated_by"
)

// CfgKey is the constant ColCfgKey value (one config row per tenant).
const CfgKey = "default"

// Principal declarations of the module's text, JSON and UUID columns
// (core/model/principal_decl.go). Every None cites the writer or reader lines
// that show the value names no account.
var (
	// pdeclActor is the audit-actor string of the calling principal, recorded as
	// evidence (recorder.go:299, recorder.go:404, handlers.go:1262).
	pdeclActor = model.Ref(model.EncodeUserRef, model.ClassEvidence)
	// pdeclUserID is a bare account id: the recorded principal's stable user id or
	// the user a delegated credential acts for (recorder.go:299, recorder.go:394-397,
	// recorder.go:404, core/auth/principal.go:247-252).
	pdeclUserID = model.Ref(model.EncodeUserID, model.ClassEvidence)
	// pdeclSummary is derived prose generated from a transcript that names the
	// session subject and every frame's actor (handlers.go:1106-1113), so it may
	// repeat an account reference.
	pdeclSummary = model.Scan(model.ClassEvidence)

	// Values that name no account.
	pdeclNoneSubjectKind = model.None("the recorded principal's kind, user or token: recorder.go:299, core/auth/principal.go:17-22")
	pdeclNoneActorKind   = model.None("the audit actor kind, a closed set: recorder.go:404, core/auth/principal.go:242-251")
	pdeclNoneCred        = model.None("the caller's own credential anchor, compared only with the caller's credential: recorder.go:286-288, recorder.go:551")
	pdeclNoneStatus      = model.None("the session lifecycle state, active or sealed: recording.go:78-79, recorder.go:487")
	pdeclNoneHash        = model.None("a hex SHA-256 chain hash or request-body digest: recorder.go:398-401, recorder.go:419, recorder.go:444")
	pdeclNoneSealReason  = model.None("a closed seal reason: recording.go:84-88, recorder.go:489")
	pdeclNoneConsentMode = model.None("how consent was satisfied, auto, notice or required: recorder.go:278-283, handlers.go:211")
	pdeclNoneGrant       = model.None("the id of the bound break-glass grant row, joined on by the review seal: recorder.go:568, recorder.go:613")
	pdeclNoneSummaryMeta = model.None("a fixed derivation stamp of flag, generation time, source label, frame count and chain tip: handlers.go:1071-1073")
	pdeclNoneRetention   = model.None("a constant retention tag: recording.go:93, recorder.go:304")
	pdeclNoneOpenGuard   = model.None("a constant sentinel while active, NULL once sealed: recorder.go:305, recorder.go:491")
	pdeclNoneSessionID   = model.None("the id of this module's own recording session row: recorder.go:413")
	pdeclNoneRoute       = model.None("the route's module namespace, HTTP method, route pattern or required permission: recorder.go:405, core/api/recording.go:118-119")
	pdeclNoneQueryKeys   = model.None("redacted query parameter names; values are never captured: recorder.go:406, redact.go:84-107")
	pdeclNoneOutcome     = model.None("a closed outcome classification of the HTTP status: recorder.go:451-461")
	pdeclNoneCfgKey      = model.None("the constant one-row-per-tenant key: recorder.go:75, handlers.go:1255")
	pdeclNoneConsent     = model.None("the tenant consent policy, notice or required: handlers.go:1208, recorder.go:119")

	// pdeclParams is the redacted route-parameter map (recorder.go:406, chain.go:101-111).
	// Route parameters are identifiers and may name an account on an account route;
	// email-shaped values are redacted before they persist (redact.go:31).
	pdeclParams = model.Nested(map[string]string(nil), model.ClassEvidence,
		model.Leaf("{key}", model.None("a route parameter name taken from the matched route: core/api/recording.go:122-136")),
		model.Leaf("{}", model.Scan(model.ClassEvidence)),
	)
	// pdeclNamespaces is the JSON list of recorded module namespaces (handlers.go:1244).
	pdeclNamespaces = model.Nested([]string(nil), model.ClassEvidence,
		model.Leaf("[]", model.None("a mounted module namespace, validated before write: handlers.go:1228, handlers.go:1244")),
	)
)

// Frame counters and anchors may advance under a hold. The first summary
// adds material. Replacing existing summary bytes, metadata or their subject
// association requires the disposition authority.
func preservesSessionMaterial(old, next model.Record) bool {
	for _, field := range []string{ColSubjectUser, ColSubjectKind, ColSubject, ColCred} {
		if !reflect.DeepEqual(old[field], next[field]) {
			return false
		}
	}
	return (old.String(ColSummary) == "" && old.String(ColSummaryMeta) == "") ||
		(reflect.DeepEqual(old[ColSummary], next[ColSummary]) && reflect.DeepEqual(old[ColSummaryMeta], next[ColSummaryMeta]))
}

// Register declares the module's owned entities (engine-side
// runtime.SchemaProvider seam; the engine creates the tables and attaches the
// tenant + append-only guards). Minimal data (docs/SECURITY-HARDENING.md): no column can hold a
// usable credential — params are redacted at capture, bodies are one-way
// digests, actors are id strings. The frame trail is AppendOnly so the
// recording can never be silently rewritten (docs/SECURITY-HARDENING.md); none of the entities
// is descriptor-Audited — the module appends SEMANTIC ledger events (open/
// anchor/seal/consent/replay) attributed to the real principal instead.
func Register(reg store.ExtensionRegistry) error {
	if err := reg.Register(model.EntityDescriptor{
		Kind:                      SessionKind,
		Preservation:              model.PreservationMaterial,
		PreservesMaterialOnUpdate: preservesSessionMaterial,
		Table:                     SessionTable,
		Fields: []model.FieldSpec{
			{Name: ColSubject, Kind: model.KindText, Indexed: true, Principal: pdeclActor},
			{Name: ColSubjectKind, Kind: model.KindText, Principal: pdeclNoneSubjectKind},
			{Name: ColSubjectUser, Kind: model.KindText, Nullable: true, Indexed: true, Principal: pdeclUserID},
			{Name: ColCred, Kind: model.KindText, Indexed: true, Principal: pdeclNoneCred},
			{Name: ColStatus, Kind: model.KindText, Indexed: true, Principal: pdeclNoneStatus},
			{Name: ColOpenedAt, Kind: model.KindTimestamp},
			{Name: ColLastAt, Kind: model.KindTimestamp, Indexed: true},
			{Name: ColReserved, Kind: model.KindInt},
			{Name: ColWritten, Kind: model.KindInt},
			{Name: ColTipHash, Kind: model.KindText, Principal: pdeclNoneHash},
			{Name: ColOpenSeq, Kind: model.KindInt},
			{Name: ColAnchorSeq, Kind: model.KindInt},
			{Name: ColSealSeq, Kind: model.KindInt},
			{Name: ColSealedAt, Kind: model.KindTimestamp, Nullable: true},
			{Name: ColSealReason, Kind: model.KindText, Nullable: true, Principal: pdeclNoneSealReason},
			{Name: ColConsentAt, Kind: model.KindTimestamp, Nullable: true},
			{Name: ColConsentMode, Kind: model.KindText, Principal: pdeclNoneConsentMode},
			{Name: ColBGGrant, Kind: model.KindText, Nullable: true, Indexed: true, Principal: pdeclNoneGrant},
			{Name: ColSummary, Kind: model.KindText, Nullable: true, Principal: pdeclSummary},
			{Name: ColSummaryMeta, Kind: model.KindJSON, Nullable: true, Principal: pdeclNoneSummaryMeta},
			{Name: ColRetention, Kind: model.KindText, Principal: pdeclNoneRetention},
			{Name: ColOpenGuard, Kind: model.KindText, Nullable: true, Principal: pdeclNoneOpenGuard},
		},
		Indexes: []model.IndexSpec{{
			// At most one ACTIVE recording session per credential. Leads with
			// tenant_id; NULLs are distinct, so sealed sessions never collide.
			Name:    "recording_session_open_uniq",
			Columns: []string{model.ColTenantID, ColCred, ColOpenGuard},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	if err := reg.Register(model.EntityDescriptor{
		Kind:       FrameKind,
		Table:      FrameTable,
		AppendOnly: true, // immutable evidence: frames are never updated or deleted here
		Fields: []model.FieldSpec{
			{Name: ColFrSession, Kind: model.KindUUID, Indexed: true, Principal: pdeclNoneSessionID},
			{Name: ColFrIdx, Kind: model.KindInt},
			{Name: ColFrAt, Kind: model.KindTimestamp},
			{Name: ColFrActor, Kind: model.KindText, Principal: pdeclActor},
			{Name: ColFrActorKind, Kind: model.KindText, Principal: pdeclNoneActorKind},
			{Name: ColFrActorUser, Kind: model.KindText, Nullable: true, Principal: pdeclUserID},
			{Name: ColFrActAs, Kind: model.KindText, Nullable: true, Principal: pdeclUserID},
			{Name: ColFrNamespace, Kind: model.KindText, Indexed: true, Principal: pdeclNoneRoute},
			{Name: ColFrMethod, Kind: model.KindText, Principal: pdeclNoneRoute},
			{Name: ColFrPattern, Kind: model.KindText, Principal: pdeclNoneRoute},
			{Name: ColFrPerm, Kind: model.KindText, Principal: pdeclNoneRoute},
			{Name: ColFrParams, Kind: model.KindJSON, Nullable: true, Principal: pdeclParams},
			{Name: ColFrQueryKeys, Kind: model.KindText, Nullable: true, Principal: pdeclNoneQueryKeys},
			{Name: ColFrStatus, Kind: model.KindInt},
			{Name: ColFrOutcome, Kind: model.KindText, Principal: pdeclNoneOutcome},
			{Name: ColFrBodySHA, Kind: model.KindText, Nullable: true, Principal: pdeclNoneHash},
			{Name: ColFrBodyBytes, Kind: model.KindInt},
			{Name: ColFrDurMS, Kind: model.KindInt},
			{Name: ColFrPrevHash, Kind: model.KindText, Principal: pdeclNoneHash},
			{Name: ColFrHash, Kind: model.KindText, Principal: pdeclNoneHash},
			{Name: ColFrAnchorSeq, Kind: model.KindInt},
		},
		Indexes: []model.IndexSpec{{
			// Gap-free chain order per session; the unique index is the concurrency
			// backstop for the idx assignment (append serializes on the session row's
			// version, this catches anything that slips past).
			Name:    "recording_frame_idx_uniq",
			Columns: []string{model.ColTenantID, ColFrSession, ColFrIdx},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}

	return reg.Register(model.EntityDescriptor{
		Kind:  ConfigKind,
		Table: ConfigTable,
		Fields: []model.FieldSpec{
			{Name: ColCfgKey, Kind: model.KindText, Principal: pdeclNoneCfgKey},
			{Name: ColCfgNS, Kind: model.KindJSON, Principal: pdeclNamespaces},
			{Name: ColCfgConsent, Kind: model.KindText, Principal: pdeclNoneConsent},
			{Name: ColCfgIdleSecs, Kind: model.KindInt},
			{Name: ColCfgRetention, Kind: model.KindInt},
			{Name: ColCfgAI, Kind: model.KindBool},
			{Name: ColCfgUpdatedBy, Kind: model.KindText, Principal: pdeclActor},
		},
		Indexes: []model.IndexSpec{{
			Name:    "recording_config_uniq",
			Columns: []string{model.ColTenantID, ColCfgKey},
			Unique:  true,
		}},
	})
}
