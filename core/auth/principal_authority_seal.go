// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"hash"
	"sort"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// principalAuthoritySealDomain is written verbatim as the first bytes of every
// v7 preimage. The trailing NUL is part of the domain, not a separator supplied
// by the encoder. v7 adds the groups that bind a token without its being in them to
// v6, which added the suspended-tenant set to v5's complete authority
// provenance. Seals are computed in this process and never stored or exchanged,
// so no earlier verifier is kept.
const principalAuthoritySealDomain = "olivares.auth.principal-authority-seal.v7\x00"

var errInvalidPrincipalAuthoritySeal = errors.New("auth: invalid principal authority seal input")

// The v7 encoding has a fixed field order and a closed set of type tags. Every
// variable-width value carries an unsigned 64-bit big-endian byte length; every
// collection carries an unsigned 64-bit big-endian element count. Integers are
// fixed-width two's-complement big-endian values. Maps and authority sets are
// copied and sorted before encoding. This is deliberately not JSON and does not
// use formatted text, so map insertion order, delimiters and formatter changes
// cannot alter or alias the preimage.
const (
	principalSealTagString byte = 0x01
	principalSealTagID     byte = 0x02
	principalSealTagTenant byte = 0x03
	principalSealTagBool   byte = 0x04
	principalSealTagInt64  byte = 0x05
	principalSealTagList   byte = 0x06
	principalSealTagMap    byte = 0x07
	principalSealTagSet    byte = 0x08
	principalSealTagNil    byte = 0x09
	principalSealTagTime   byte = 0x0a
	principalSealTagRef    byte = 0x0b
	principalSealTagFact   byte = 0x0c
)

// computePrincipalAuthoritySeal validates and seals the complete authority
// shape carried by a resolved Principal. The provenance seal bytes themselves
// are excluded to avoid recursion. Email is display-only on the hot path and
// must be empty in the closed evidence shape; v7 therefore encodes no email.
// PasswordChangeRequired is likewise a hot-path request gate (the middleware
// refuses such a session before any authorization), so the closed shape carries
// it false and v7 encodes it no more than the email. The agents behind a token are
// a question that ResolvePrincipalScope asks before it answers: the closed shape
// carries none. A schedule-launch principal starts its one run and is never evidence,
// so the shape refuses its run too.
func computePrincipalAuthoritySeal(p Principal) ([sha256.Size]byte, error) {
	if !validPrincipalAuthorityShape(p) {
		return [sha256.Size]byte{}, errInvalidPrincipalAuthoritySeal
	}

	w := newPrincipalAuthoritySealWriter()
	if p.credentialRef.installation {
		// Only this closed OS profile uses the installation domain; the field
		// order below is the same. v4 follows the v7 field order.
		w.h.Reset()
		_, _ = w.h.Write([]byte("olivares.auth.os-account-installation-seal.v4\x00"))
	}
	if p.evidence.authorityMode == principalEngineSystemAuthority {
		// The engine system shape is the only one with local attribution, so it
		// has its own domain; the field order below is the same.
		w.h.Reset()
		_, _ = w.h.Write([]byte(systemAuthoritySealDomain))
	}
	w.str(string(p.Kind))
	w.id(p.UserID)
	w.id(p.CredID)
	w.boolean(p.Superadmin)
	w.str(p.DisplayName)
	w.i64(int64(p.AAL))
	w.stringSet(p.AMR)
	w.str(p.AgentIdentity)
	w.str(p.SessionIdentity)
	w.id(p.SessionWorkspaceID)
	w.str(p.SessionRunRef)
	w.i64(p.SessionFence)
	w.grantMap(p.grants)
	w.groupMap(p.groups)
	w.groupMap(p.restricting)
	w.stringSet(p.audiences)
	w.id(p.actAs)
	w.confinementMap(p.confined)
	w.restrictionMap(p.restricted)
	// Ask Olivares never decides an approval; the mark that says so is authority.
	w.boolean(p.askOrigin)
	w.str(p.localVia)
	w.str(p.localSubject)
	// A resolved principal must carry no local attribution. Encode the semantic
	// zero explicitly so adding a local shape to a future protocol requires a
	// new domain/version rather than silently changing v7. The engine system
	// shape is that domain; its audit metadata stays attribution, not authority.
	w.nilValue()
	w.boolean(p.localSystem)
	w.ref(p.credentialRef)
	w.tenant(p.evidence.tenant)
	w.ref(p.evidence.ref)
	w.fact(p.evidence.directoryEpoch)
	w.i64(int64(p.evidence.authorityMode))
	w.id(p.evidence.userAuthority.UserID)
	w.i64(p.evidence.userAuthority.Version)
	w.instant(p.evidence.observedAt)
	w.instant(p.evidence.freshUntil)
	// The account's standing narrows what its grant may authorize: the authorizer
	// refuses an excluded tenant and a grant snapshot older than the tenant's
	// retirement floor, and a scoped session acts in one tenant only. None of it
	// may change under a valid seal.
	w.tenantSet(p.excluded)
	w.tenantSet(p.suspended)
	w.tenant(p.sessionScope)
	w.floorMap(p.floors)
	w.instant(p.evidence.authenticatedAt)
	return w.sum(), nil
}

func validPrincipalAuthoritySeal(p Principal) bool {
	want, err := computePrincipalAuthoritySeal(p)
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(want[:], p.evidence.seal[:]) == 1
}

// validPrincipalAuthorityShape accepts exactly the credential shapes the
// resolver can reconstruct: a human session, an ordinary bound token, a
// canonical agent-OBO token, or one of the two server-authored runtime tokens.
// A human superadmin may carry owner admission to one explicit tenant, with
// that tenant bound into the seal and SessionScope. Global tokens, synthetic,
// ambiguous delegation/act-as and local principals remain ineligible; the one
// exception is the engine system principal ResolveSystemScope produces.
func validPrincipalAuthorityShape(p Principal) bool {
	if p.evidence.authorityMode == principalEngineSystemAuthority {
		return validSealedSystemPrincipal(p)
	}
	if p.Email != "" || p.PasswordChangeRequired || len(p.agents) != 0 || p.sessionOrigin != nil || p.scheduleLaunchRun != "" || p.localVia != "" || p.localSubject != "" || len(p.localMeta) != 0 || p.localSystem ||
		(p.Superadmin && p.Kind != KindUser) || !validPrincipalAuthorityProvenanceShape(p) || !validPrincipalReadAuthorityShape(p) ||
		len(p.grants) != 1 {
		return false
	}
	role, admitted := p.grants[p.evidence.tenant]
	if !admitted {
		return false
	}
	if p.credentialRef.installation {
		if !p.Superadmin || role != RoleOwner || !p.sessionScope.IsZero() ||
			p.credentialRef.binding.subject.Tenant != p.evidence.tenant || p.credentialRef.binding.subject.User != p.UserID {
			return false
		}
	} else if p.Superadmin && (role != RoleOwner || p.sessionScope != p.evidence.tenant) {
		return false
	}

	switch p.Kind {
	case KindUser:
		return validSealedSessionPrincipal(p, role)
	case KindToken:
		if p.restricted == nil {
			return validSealedOrdinaryTokenPrincipal(p, role) ||
				validSealedAgentOBOTokenPrincipal(p, role)
		}
		return validSealedWorkSessionPrincipal(p, role) ||
			validSealedCommunicationSessionPrincipal(p, role) ||
			validSealedOrchestrationSessionPrincipal(p, role)
	default:
		return false
	}
}

func validPrincipalReadAuthorityShape(p Principal) bool {
	switch p.evidence.authorityMode {
	case principalHumanAuthority:
		return p.Kind == KindUser && validPrincipalEvidenceID(p.UserID) &&
			p.evidence.userAuthority.UserID == p.UserID && p.evidence.userAuthority.Version > 0 &&
			validAuthenticationInstant(p.evidence.authenticatedAt) && !afterTransactionClock(p.evidence.authenticatedAt, model.NewTimestamp(p.evidence.observedAt))
	case principalTokenDirectoryOnly:
		return p.Kind == KindToken && p.evidence.userAuthority == (store.UserAuthorityFactRef{}) && p.evidence.authenticatedAt.IsZero()
	default:
		return false
	}
}

func validPrincipalAuthorityProvenanceShape(p Principal) bool {
	evidence := p.evidence
	plainEpoch := store.AuthorizationFactRef{
		Kind: evidence.directoryEpoch.Kind, ID: evidence.directoryEpoch.ID,
		Version: evidence.directoryEpoch.Version,
	}
	return validPrincipalEvidenceTenant(evidence.tenant) &&
		validPrincipalRef(p.credentialRef) && p.credentialRef == evidence.ref &&
		p.credentialRef.kind == p.Kind && p.credentialRef.credentialID == p.CredID &&
		validPrincipalDirectoryEpochFact(evidence.tenant, evidence.directoryEpoch) &&
		evidence.directoryEpoch == plainEpoch &&
		!evidence.observedAt.IsZero() && evidence.freshUntil.After(evidence.observedAt)
}

func validSealedSessionPrincipal(p Principal, role string) bool {
	if !validPrincipalEvidenceID(p.UserID) || !IsRole(role) ||
		!validEvidenceAALAMR(p.AAL, p.AMR) || !defensiveAMRValid(p.AMR) ||
		p.AgentIdentity != "" || p.SessionIdentity != "" ||
		!p.SessionWorkspaceID.IsZero() || p.SessionRunRef != "" || p.SessionFence != 0 ||
		len(p.audiences) != 0 || !p.actAs.IsZero() || p.restricted != nil {
		return false
	}
	// The person's own groups bind their session; a list beside them is not its shape.
	if !validSealedGroupSet(p.groups, p.evidence.tenant) || len(p.restricting) != 0 {
		return false
	}
	return validSealedConfinement(p.confined, p.evidence.tenant, model.ID(""), false)
}

// validSealedTokenMembership accepts a token in no group, bound in the sealed tenant by
// those of its person and confined there with them. A token nobody holds is neither.
func validSealedTokenMembership(p Principal) bool {
	if len(p.groups) != 0 || (p.UserID.IsZero() && len(p.restricting)+len(p.confined) != 0) {
		return false
	}
	return validSealedGroupSet(p.restricting, p.evidence.tenant) &&
		validSealedConfinement(p.confined, p.evidence.tenant, "", false)
}

func validSealedOrdinaryTokenPrincipal(p Principal, role string) bool {
	return (p.UserID.IsZero() || validPrincipalEvidenceID(p.UserID)) && IsRole(role) &&
		p.AAL == 0 && len(p.AMR) == 0 && p.AgentIdentity == "" &&
		p.SessionIdentity == "" && p.SessionWorkspaceID.IsZero() &&
		p.SessionRunRef == "" && p.SessionFence == 0 && validSealedTokenMembership(p) &&
		len(p.audiences) == 0 && p.actAs.IsZero()
}

func validSealedAgentOBOTokenPrincipal(p Principal, role string) bool {
	return validPrincipalEvidenceID(p.UserID) && IsRole(role) && role != RoleOwner &&
		p.AAL == 0 && len(p.AMR) == 0 && validRuntimeAgentIdentity(p.AgentIdentity) &&
		p.AgentIdentity != "" && p.SessionIdentity == "" && p.SessionWorkspaceID.IsZero() &&
		p.SessionRunRef == "" && p.SessionFence == 0 && validSealedTokenMembership(p) &&
		len(p.audiences) == 0 && p.actAs.IsZero()
}

func validSealedWorkSessionPrincipal(p Principal, role string) bool {
	if !p.UserID.IsZero() || role != workSessionRole || p.AAL != 0 || len(p.AMR) != 0 ||
		!validWorkSessionRef(p.SessionIdentity) || !p.SessionWorkspaceID.IsZero() ||
		!validWorkSessionRunRef(p.SessionRunRef) || p.SessionFence < 1 ||
		p.DisplayName != workSessionCredentialName(p.SessionRunRef, p.SessionFence) ||
		len(p.groups) != 0 || len(p.restricting) != 0 || len(p.audiences) != 0 || !p.actAs.IsZero() ||
		len(p.confined) != 0 || !validRuntimeAgentIdentity(p.AgentIdentity) {
		return false
	}
	return exactRestrictedPermissionSet(p.restricted, p.evidence.tenant,
		WorkSessionLeaseWrite, WorkSessionWorkWrite)
}

func validSealedCommunicationSessionPrincipal(p Principal, role string) bool {
	if !p.UserID.IsZero() || role != communicationSessionRole || p.AAL != 0 || len(p.AMR) != 0 ||
		!validCommunicationSessionRef(p.SessionIdentity) ||
		!validCommunicationSessionWorkspaceID(p.SessionWorkspaceID) ||
		!validCommunicationSessionRunRef(p.SessionRunRef) || p.SessionFence < 1 ||
		p.DisplayName != communicationSessionName || len(p.groups) != 0 ||
		len(p.restricting) != 0 || len(p.audiences) != 0 || !p.actAs.IsZero() ||
		!validCommunicationSessionAgentRef(p.AgentIdentity) ||
		!validSealedConfinement(p.confined, p.evidence.tenant, p.SessionWorkspaceID, true) {
		return false
	}
	return exactRestrictedPermissionSet(p.restricted, p.evidence.tenant,
		CommunicationSessionDeliveryRead,
		CommunicationSessionDeliveryWrite,
		CommunicationSessionMessageSendWrite,
		CommunicationSessionHandoffResponseWrite)
}

func validRuntimeAgentIdentity(identity string) bool {
	return len(identity) <= 512 && !containsSealControl(identity)
}

func containsSealControl(value string) bool {
	for _, r := range value {
		if r == '\x00' || r == '\n' || r == '\r' {
			return true
		}
	}
	return false
}

func validSealedGroupSet(groups map[model.TenantID][]string, tenant model.TenantID) bool {
	if len(groups) == 0 {
		return true
	}
	if len(groups) != 1 || len(groups[tenant]) == 0 {
		return false
	}
	seen := make(map[string]struct{}, len(groups[tenant]))
	for _, group := range groups[tenant] {
		id := model.ID(group)
		if !validPrincipalEvidenceID(id) || id.String() != group {
			return false
		}
		if _, duplicate := seen[group]; duplicate {
			return false
		}
		seen[group] = struct{}{}
	}
	return true
}

func validSealedConfinement(
	confined map[model.TenantID]model.ID,
	tenant model.TenantID,
	want model.ID,
	required bool,
) bool {
	if !required && len(confined) == 0 {
		return true
	}
	if len(confined) != 1 {
		return false
	}
	workspace, ok := confined[tenant]
	if !ok || !validPrincipalEvidenceID(workspace) {
		return false
	}
	return !required || workspace == want
}

func exactRestrictedPermissionSet(
	restricted map[model.TenantID]map[Permission]struct{},
	tenant model.TenantID,
	want ...Permission,
) bool {
	if len(restricted) != 1 {
		return false
	}
	set, ok := restricted[tenant]
	if !ok || len(set) != len(want) {
		return false
	}
	for _, permission := range want {
		if _, ok := set[permission]; !ok {
			return false
		}
	}
	return true
}

type principalAuthoritySealWriter struct {
	h       hash.Hash
	scratch [8]byte
}

func newPrincipalAuthoritySealWriter() *principalAuthoritySealWriter {
	w := &principalAuthoritySealWriter{h: sha256.New()}
	_, _ = w.h.Write([]byte(principalAuthoritySealDomain))
	return w
}

func (w *principalAuthoritySealWriter) tag(tag byte) {
	_, _ = w.h.Write([]byte{tag})
}

func (w *principalAuthoritySealWriter) length(length int) {
	binary.BigEndian.PutUint64(w.scratch[:], uint64(length))
	_, _ = w.h.Write(w.scratch[:])
}

func (w *principalAuthoritySealWriter) rawString(tag byte, value string) {
	w.tag(tag)
	w.length(len(value))
	_, _ = w.h.Write([]byte(value))
}

func (w *principalAuthoritySealWriter) str(value string) {
	w.rawString(principalSealTagString, value)
}

func (w *principalAuthoritySealWriter) id(value model.ID) {
	w.rawString(principalSealTagID, value.String())
}

func (w *principalAuthoritySealWriter) tenant(value model.TenantID) {
	w.rawString(principalSealTagTenant, value.String())
}

func (w *principalAuthoritySealWriter) boolean(value bool) {
	w.tag(principalSealTagBool)
	if value {
		_, _ = w.h.Write([]byte{1})
		return
	}
	_, _ = w.h.Write([]byte{0})
}

func (w *principalAuthoritySealWriter) i64(value int64) {
	w.tag(principalSealTagInt64)
	binary.BigEndian.PutUint64(w.scratch[:], uint64(value))
	_, _ = w.h.Write(w.scratch[:])
}

func (w *principalAuthoritySealWriter) collection(tag byte, length int) {
	w.tag(tag)
	w.length(length)
}

func (w *principalAuthoritySealWriter) nilValue() {
	w.tag(principalSealTagNil)
}

func (w *principalAuthoritySealWriter) stringSet(values []string) {
	canonical := append([]string(nil), values...)
	sort.Strings(canonical)
	w.collection(principalSealTagSet, len(canonical))
	for _, value := range canonical {
		w.str(value)
	}
}

func sortedPrincipalTenants[V any](values map[model.TenantID]V) []model.TenantID {
	keys := make([]model.TenantID, 0, len(values))
	for tenant := range values {
		keys = append(keys, tenant)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	return keys
}

func (w *principalAuthoritySealWriter) grantMap(values map[model.TenantID]string) {
	w.collection(principalSealTagMap, len(values))
	for _, tenant := range sortedPrincipalTenants(values) {
		w.tenant(tenant)
		w.str(values[tenant])
	}
}

func (w *principalAuthoritySealWriter) groupMap(values map[model.TenantID][]string) {
	w.collection(principalSealTagMap, len(values))
	for _, tenant := range sortedPrincipalTenants(values) {
		w.tenant(tenant)
		w.stringSet(values[tenant])
	}
}

// tenantSet encodes a set of tenants in byte order, so the map's iteration order
// cannot alter the preimage.
func (w *principalAuthoritySealWriter) tenantSet(values map[model.TenantID]struct{}) {
	w.collection(principalSealTagSet, len(values))
	for _, tenant := range sortedPrincipalTenants(values) {
		w.tenant(tenant)
	}
}

// floorMap encodes each tenant's retirement floor, tenants in byte order.
func (w *principalAuthoritySealWriter) floorMap(values map[model.TenantID]int64) {
	w.collection(principalSealTagMap, len(values))
	for _, tenant := range sortedPrincipalTenants(values) {
		w.tenant(tenant)
		w.i64(values[tenant])
	}
}

func (w *principalAuthoritySealWriter) confinementMap(values map[model.TenantID]model.ID) {
	w.collection(principalSealTagMap, len(values))
	for _, tenant := range sortedPrincipalTenants(values) {
		w.tenant(tenant)
		w.id(values[tenant])
	}
}

func (w *principalAuthoritySealWriter) restrictionMap(
	values map[model.TenantID]map[Permission]struct{},
) {
	if values == nil {
		w.nilValue()
		return
	}
	w.collection(principalSealTagMap, len(values))
	for _, tenant := range sortedPrincipalTenants(values) {
		w.tenant(tenant)
		permissions := make([]string, 0, len(values[tenant]))
		for permission := range values[tenant] {
			permissions = append(permissions, string(permission))
		}
		w.stringSet(permissions)
	}
}

func (w *principalAuthoritySealWriter) ref(ref PrincipalRef) {
	w.tag(principalSealTagRef)
	w.str(string(ref.kind))
	w.id(ref.credentialID)
	w.i64(ref.version)
	if ref.installation {
		w.id(ref.binding.id)
		w.tenant(ref.binding.subject.Tenant)
		w.str(ref.binding.subject.Kind)
		w.id(ref.binding.subject.User)
		w.i64(int64(ref.binding.subject.OSUID))
		w.str(ref.binding.subject.OSAccount)
	}
}

func (w *principalAuthoritySealWriter) fact(fact store.AuthorizationFactRef) {
	w.tag(principalSealTagFact)
	w.str(string(fact.Kind))
	w.id(fact.ID)
	w.i64(fact.Version)
}

func (w *principalAuthoritySealWriter) instant(value time.Time) {
	value = value.UTC()
	w.tag(principalSealTagTime)
	binary.BigEndian.PutUint64(w.scratch[:], uint64(value.Unix()))
	_, _ = w.h.Write(w.scratch[:])
	var nanos [4]byte
	binary.BigEndian.PutUint32(nanos[:], uint32(value.Nanosecond()))
	_, _ = w.h.Write(nanos[:])
}

func (w *principalAuthoritySealWriter) sum() [sha256.Size]byte {
	var out [sha256.Size]byte
	copy(out[:], w.h.Sum(nil))
	return out
}

func validSealedOrchestrationSessionPrincipal(p Principal, role string) bool {
	binding, ok := p.OrchestrationSessionGrant()
	if !ok || !p.UserID.IsZero() || role != orchestrationSessionRole || p.AAL != 0 || len(p.AMR) != 0 ||
		!validCommunicationSessionRef(p.SessionIdentity) || !validCommunicationSessionWorkspaceID(p.SessionWorkspaceID) ||
		!validCommunicationSessionRunRef(p.SessionRunRef) || p.SessionFence < 1 ||
		len(p.groups) != 0 || len(p.restricting) != 0 || len(p.audiences) != 0 || !p.actAs.IsZero() || !validRuntimeAgentIdentity(p.AgentIdentity) ||
		!validSealedConfinement(p.confined, p.evidence.tenant, p.SessionWorkspaceID, true) {
		return false
	}
	return exactRestrictedPermissionSet(p.restricted, p.evidence.tenant, orchestrationGrantPermissions(binding.Capabilities)...)
}
