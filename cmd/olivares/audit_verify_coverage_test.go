// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type auditVerifyStubReader struct{}

func (auditVerifyStubReader) ViewAudit(context.Context, model.TenantID, func(store.AuditLog) error) error {
	return nil
}

func (auditVerifyStubReader) Close() error { return nil }

type auditVerifyStubDRReader struct {
	auditVerifyStubReader
	orgs []model.Org
	err  error
}

func (r auditVerifyStubDRReader) ListOrgs(context.Context) ([]model.Org, error) {
	return r.orgs, r.err
}

func TestParseEventPubKeySpecCoverage(t *testing.T) {
	keyBytes := make([]byte, ed25519.PublicKeySize)
	for i := range keyBytes {
		keyBytes[i] = byte(i + 1)
	}
	validB64 := base64.StdEncoding.EncodeToString(keyBytes)
	shortB64 := base64.StdEncoding.EncodeToString([]byte("short"))

	cases := []struct {
		name      string
		spec      string
		wantFirst int64
		wantLast  int64
		wantErr   string
	}{
		{name: "bare current key", spec: validB64, wantFirst: 0, wantLast: 0},
		{name: "bare key with whitespace", spec: "  " + validB64 + "  ", wantFirst: 0, wantLast: 0},
		{name: "retired key with upper bound", spec: validB64 + "@42", wantFirst: 0, wantLast: 42},
		{name: "explicit window", spec: validB64 + "@10:99", wantFirst: 10, wantLast: 99},
		{name: "single-seq window", spec: validB64 + "@7:7", wantFirst: 7, wantLast: 7},
		{name: "window with spaces", spec: " " + validB64 + " @ 2 : 8 ", wantFirst: 2, wantLast: 8},
		{name: "invalid base64", spec: "!!!not-base64!!!", wantErr: "invalid base64 Ed25519 public key"},
		{name: "wrong key length", spec: shortB64, wantErr: "invalid base64 Ed25519 public key"},
		{name: "zero upper bound", spec: validB64 + "@0", wantErr: "invalid boundary"},
		{name: "negative upper bound", spec: validB64 + "@-5", wantErr: "invalid boundary"},
		{name: "non-numeric upper bound", spec: validB64 + "@abc", wantErr: "invalid boundary"},
		{name: "window lo less than 1", spec: validB64 + "@0:5", wantErr: "invalid range"},
		{name: "window hi less than lo", spec: validB64 + "@10:5", wantErr: "invalid range"},
		{name: "window non-numeric", spec: validB64 + "@a:b", wantErr: "invalid range"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseEventPubKeySpec(tc.spec)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("parseEventPubKeySpec(%q) err = %v, want substring %q", tc.spec, err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseEventPubKeySpec(%q) unexpected err = %v", tc.spec, err)
			}
			if got.FirstSeq != tc.wantFirst || got.LastSeq != tc.wantLast {
				t.Fatalf("bounds = (%d, %d), want (%d, %d)", got.FirstSeq, got.LastSeq, tc.wantFirst, tc.wantLast)
			}
			if !bytes.Equal(got.Key, keyBytes) {
				t.Fatalf("key bytes mismatch")
			}
		})
	}
}

func TestLatestAttestedAtAndFormatCheckpointsCoverage(t *testing.T) {
	ts := model.NewTimestamp(time.Date(2026, 6, 15, 12, 30, 0, 0, time.UTC))

	if got := latestAttestedAtText(audit.CheckpointReport{LatestAttestedSeq: 0, LatestAttestedAt: ts}); got != nil {
		t.Fatalf("seq=0 latestAttestedAtText = %q, want nil", *got)
	}
	if got := latestAttestedAtText(audit.CheckpointReport{LatestAttestedSeq: 5}); got != nil {
		t.Fatalf("zero timestamp latestAttestedAtText = %q, want nil", *got)
	}
	got := latestAttestedAtText(audit.CheckpointReport{LatestAttestedSeq: 5, LatestAttestedAt: ts})
	if got == nil || *got != ts.String() {
		t.Fatalf("latestAttestedAtText = %v, want %q", got, ts.String())
	}

	unattested := formatAuditVerifyCheckpoints(audit.CheckpointReport{
		Checkpoints: 0,
		OK:          false,
		Reason:      "no_checkpoints",
	})
	if unattested.LatestAttestedAt != "" || unattested.Reason != "no_checkpoints" {
		t.Fatalf("unattested formatted = %+v", unattested)
	}

	attested := formatAuditVerifyCheckpoints(audit.CheckpointReport{
		Checkpoints:       3,
		OK:                true,
		FirstBadSeq:       0,
		LatestAttestedSeq: 12,
		LatestAttestedAt:  ts,
	})
	if attested.Checkpoints != 3 || !attested.OK || attested.LatestAttestedSeq != 12 || attested.LatestAttestedAt != ts.String() {
		t.Fatalf("attested formatted = %+v", attested)
	}
}

func TestAuditVerifyOnlyTenantCoverage(t *testing.T) {
	newCmd := func() (*cobra.Command, *bytes.Buffer) {
		var errBuf bytes.Buffer
		cmd := &cobra.Command{}
		cmd.SetContext(context.Background())
		cmd.SetErr(&errBuf)
		return cmd, &errBuf
	}

	t.Run("non-DRReader requires tenant", func(t *testing.T) {
		cmd, _ := newCmd()
		_, err := auditVerifyOnlyTenant(cmd, auditVerifyStubReader{})
		if err == nil || exitcode.From(err) != exitcode.Usage {
			t.Fatalf("err = %v (code %d), want usage error", err, exitcode.From(err))
		}
	})

	t.Run("non-authoritative enumeration reports PostgreSQL message", func(t *testing.T) {
		cmd, _ := newCmd()
		_, err := auditVerifyOnlyTenant(cmd, auditVerifyStubDRReader{err: store.ErrEnumerationNotAuthoritative})
		if err == nil || exitcode.From(err) != exitcode.Usage || !strings.Contains(err.Error(), "PostgreSQL") {
			t.Fatalf("err = %v, want PostgreSQL usage error", err)
		}
	})

	t.Run("ListOrgs error propagates", func(t *testing.T) {
		cmd, _ := newCmd()
		boom := errors.New("sqlite locked")
		_, err := auditVerifyOnlyTenant(cmd, auditVerifyStubDRReader{err: boom})
		if !errors.Is(err, boom) {
			t.Fatalf("err = %v, want %v", err, boom)
		}
	})

	t.Run("no user organizations returns usage error", func(t *testing.T) {
		cmd, _ := newCmd()
		reader := auditVerifyStubDRReader{orgs: []model.Org{
			{BaseFields: model.BaseFields{TenantID: ""}, Name: "zero"},
			{BaseFields: model.BaseFields{TenantID: model.SystemTenantID}, Name: "sys"},
		}}
		_, err := auditVerifyOnlyTenant(cmd, reader)
		if err == nil || exitcode.From(err) != exitcode.Usage || !strings.Contains(err.Error(), "no organization yet") {
			t.Fatalf("err = %v, want no organization usage error", err)
		}
	})

	t.Run("single org deduplicated and announced on stderr", func(t *testing.T) {
		cmd, errBuf := newCmd()
		t1 := model.TenantID("tenant-alpha")
		reader := auditVerifyStubDRReader{orgs: []model.Org{
			{BaseFields: model.BaseFields{TenantID: model.SystemTenantID}, Name: "sys"},
			{BaseFields: model.BaseFields{TenantID: t1}, Name: "Alpha Org"},
			{BaseFields: model.BaseFields{TenantID: t1}, Name: "Alpha Org Duplicate"},
		}}
		got, err := auditVerifyOnlyTenant(cmd, reader)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if got != t1 {
			t.Fatalf("got %q, want %q", got, t1)
		}
		if !strings.Contains(errBuf.String(), "Alpha Org") || !strings.Contains(errBuf.String(), "tenant-alpha") {
			t.Fatalf("stderr = %q, want org notice", errBuf.String())
		}
	})

	t.Run("multiple orgs returns usage error listing choices", func(t *testing.T) {
		cmd, _ := newCmd()
		reader := auditVerifyStubDRReader{orgs: []model.Org{
			{BaseFields: model.BaseFields{TenantID: "tenant-1"}, Name: "One"},
			{BaseFields: model.BaseFields{TenantID: "tenant-2"}, Name: "Two"},
		}}
		_, err := auditVerifyOnlyTenant(cmd, reader)
		if err == nil || exitcode.From(err) != exitcode.Usage ||
			!strings.Contains(err.Error(), "2 organizations") ||
			!strings.Contains(err.Error(), "tenant-1") ||
			!strings.Contains(err.Error(), "tenant-2") {
			t.Fatalf("err = %v, want 2 organizations usage error", err)
		}
	})
}
