// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"crypto/sha256"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

const egressRefusalTimeout = 5 * time.Second

// maxRunCredentialFindings bounds the credential findings one run writes across all its
// launches (each launch's proxy reports at most egress.maxReportedRefusals): a session
// cannot make the engine write without end.
const maxRunCredentialFindings = 16

// watchEgressRefusals makes each key the session proxy refuses a finding on the
// session, and each stand-in of a granted secret sent where the server does not add it. A
// policy that pins no key and holds no secret refuses none and gets no callback.
func (m *Module) watchEgressRefusals(tenant model.TenantID, runRef string, p *egress.Policy) {
	if p == nil || p.CredentialSHA256 == ([sha256.Size]byte{}) && len(p.Secrets) == 0 {
		return
	}
	p.OnRefusal = func(r egress.Refusal) error { return m.recordEgressRefusal(tenant, runRef, r) }
}

// recordEgressRefusal writes one core Finding on the run's core Session naming the
// session, host and header. The proxy has already refused the request, so a write
// that fails is logged and returned (the proxy reports that refusal again next
// time) and the refusal stands. A header value cannot reach this far: Refusal has
// none. A run without a core Session still gets the finding, named by run_ref.
func (m *Module) recordEgressRefusal(tenant model.TenantID, runRef string, r egress.Refusal) error {
	ctx, cancel := context.WithTimeout(context.Background(), egressRefusalTimeout)
	defer cancel()
	title, kind := "Session "+runRef+" sent another key in "+r.Header+" to "+r.Host+"; refused", "sessions.egress.credential"
	if r.Token {
		// The token stands for a key the server holds, in a header to the session's
		// provider only. r.Header is the fixed label "header" or "URL".
		where := "a header"
		if r.Header == "URL" {
			where = "a URL"
		}
		title, kind = "Session "+runRef+" sent its session token in "+where+" to "+r.Host+", where the server cannot use it; refused", "sessions.egress.token"
		if r.Secret != "" {
			// The stand-in of a granted secret, by the secret's name. The stand-in itself
			// cannot reach this far: Refusal has none.
			title, kind = "Session "+runRef+" sent the stand-in of "+r.Secret+" in "+where+" to "+r.Host+", where the server does not add that secret; refused", "sessions.egress.secret"
		}
	}
	err := m.runtimeData(ctx).Mutate(ctx, tenant, func(sc store.Scope) error {
		runs, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		run, err := findRunRec(ctx, runs, runRef)
		if err != nil {
			return err
		}
		subject, _ := model.ParseID(run.String(colRunCoreSessionID))
		if !subject.IsZero() {
			// The run's earlier launches count too. A run without a core Session is bounded
			// by each launch's own cap only.
			found, _, err := sc.Findings().List(ctx, model.Query{Filters: []model.Filter{
				eq("kind", "egress"), eq("source", Name), eq("subject_kind", "session"), eq("subject_id", subject.String())}, Limit: maxRunCredentialFindings})
			if err != nil {
				return err
			}
			if len(found) >= maxRunCredentialFindings {
				return nil // the request is refused all the same; the run has said enough
			}
		}
		_, err = sc.Findings().Create(ctx, model.Finding{
			Kind: "egress", Severity: model.SeverityHigh, Status: model.FindingOpen,
			Source: Name, SubjectKind: "session", SubjectID: subject,
			Title:      title,
			DetailHash: hashBytes([]byte(kind + "\x00" + runRef + "\x00" + r.Host + "\x00" + r.Header + r.Secret)),
			OccurredAt: model.NewTimestamp(m.now()),
			Metadata:   egressRefusalMetadata(runRef, r),
		})
		return err
	})
	if err != nil {
		m.warnf("sessions: a refused provider key was not recorded as a finding", "run_ref", runRef, "host", r.Host, "header", r.Header, "error", err.Error())
	}
	return err
}

// egressRefusalMetadata names the session, the host and where the credential was, and the
// secret when it was a granted secret's stand-in. Names only.
func egressRefusalMetadata(runRef string, r egress.Refusal) map[string]any {
	meta := map[string]any{"run_ref": runRef, "host": r.Host, "header": r.Header, "token": r.Token}
	if r.Secret != "" {
		meta["secret"] = r.Secret
	}
	return meta
}
