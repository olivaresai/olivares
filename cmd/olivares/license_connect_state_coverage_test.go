// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/license/connectv1"
)

func TestConnectPendingOpBodyBytesCoverage(t *testing.T) {
	payload := []byte(`{"deployment_id":"dep-1"}`)
	validOp := &connectPendingOp{
		Body:       base64.StdEncoding.EncodeToString(payload),
		BodySHA256: connectv1.BodyDigest(payload),
	}
	got, err := validOp.bodyBytes()
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("valid bodyBytes() = (%q, %v), want (%q, nil)", got, err, payload)
	}

	badB64 := &connectPendingOp{Body: "%%%not-base64%%%", BodySHA256: "abc"}
	if _, err := badB64.bodyBytes(); !errors.Is(err, errConnectStateUnsafe) {
		t.Fatalf("bad base64 err = %v, want errConnectStateUnsafe", err)
	}

	mismatch := &connectPendingOp{
		Body:       base64.StdEncoding.EncodeToString(payload),
		BodySHA256: "0000000000000000000000000000000000000000000000000000000000000000",
	}
	if _, err := mismatch.bodyBytes(); !errors.Is(err, errConnectStateUnsafe) {
		t.Fatalf("digest mismatch err = %v, want errConnectStateUnsafe", err)
	}
}

func TestReadOwnerOnlyAndWriteAtomicCoverage(t *testing.T) {
	dir := t.TempDir()

	// Missing file returns present=false, err=nil.
	data, present, err := readOwnerOnly(filepath.Join(dir, "missing"), 64)
	if err != nil || present || data != nil {
		t.Fatalf("missing readOwnerOnly = (%v, %v, %v), want (nil, false, nil)", data, present, err)
	}

	// writeAtomic0600 creates owner-only file and readOwnerOnly reads it back.
	target := filepath.Join(dir, "secret.json")
	if err := writeAtomic0600(target, []byte("v1")); err != nil {
		t.Fatalf("writeAtomic0600: %v", err)
	}
	data, present, err = readOwnerOnly(target, 64)
	if err != nil || !present || string(data) != "v1" {
		t.Fatalf("readOwnerOnly(v1) = (%q, %v, %v)", data, present, err)
	}

	// Oversized file is rejected.
	if _, _, err := readOwnerOnly(target, 1); !errors.Is(err, errConnectStateUnsafe) {
		t.Fatalf("oversized err = %v, want errConnectStateUnsafe", err)
	}

	// Failed fill in writeAtomicFrom leaves previous file untouched.
	boom := errors.New("write aborted")
	if err := writeAtomicFrom(target, 0o600, func(io.Writer) error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("writeAtomicFrom err = %v, want %v", err, boom)
	}
	afterFail, err := os.ReadFile(target)
	if err != nil || string(afterFail) != "v1" {
		t.Fatalf("file after failed atomic write = (%q, %v), want v1", afterFail, err)
	}

	// Group-readable file is rejected.
	if err := os.Chmod(target, 0o640); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readOwnerOnly(target, 64); !errors.Is(err, errConnectStateUnsafe) {
		t.Fatalf("0640 readOwnerOnly err = %v, want errConnectStateUnsafe", err)
	}

	// Symlink is rejected.
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readOwnerOnly(link, 64); !errors.Is(err, errConnectStateUnsafe) {
		t.Fatalf("symlink readOwnerOnly err = %v, want errConnectStateUnsafe", err)
	}
}

func TestConnectStoreStateAndIdentityLifecycleCoverage(t *testing.T) {
	if _, err := openConnectStore("   ", nil); err == nil {
		t.Fatal("openConnectStore(blank) succeeded, want error")
	}
	if _, err := openConnectStoreReadOnly("", nil); err == nil {
		t.Fatal("openConnectStoreReadOnly(blank) succeeded, want error")
	}

	emptyDataDir := t.TempDir()
	if _, err := openConnectStoreReadOnly(emptyDataDir, nil); !errors.Is(err, errConnectNoState) {
		t.Fatalf("openConnectStoreReadOnly(missing) err = %v, want errConnectNoState", err)
	}

	// Unsafe permissions on connect directory must be refused.
	unsafeDir := t.TempDir()
	if err := os.Mkdir(connectDir(unsafeDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(connectDir(unsafeDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := openConnectStoreReadOnly(unsafeDir, nil); !errors.Is(err, errConnectStateUnsafe) {
		t.Fatalf("openConnectStoreReadOnly(0755) err = %v, want errConnectStateUnsafe", err)
	}

	// Full store lifecycle: open, state save/load, identities, promote, token, pending op.
	dataDir := t.TempDir()
	fixedNow := func() time.Time { return time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC) }
	st, err := openConnectStore(dataDir, fixedNow)
	if err != nil {
		t.Fatalf("openConnectStore: %v", err)
	}
	defer func() { _ = st.Close() }()

	if loaded, err := st.loadState(); err != nil || loaded != nil {
		t.Fatalf("initial loadState = (%+v, %v), want (nil, nil)", loaded, err)
	}

	wantState := &connectState{
		Endpoint:   "https://license.example.test",
		Provider:   "olivares",
		BusinessID: "biz-1",
		HolderID:   "hol-1",
		LicenseID:  "lic-1",
		Purpose:    "production",
		Label:      "eu-west-1",
		Channel:    "stable",
	}
	if err := st.saveState(wantState); err != nil {
		t.Fatalf("saveState: %v", err)
	}
	gotState, err := st.loadState()
	if err != nil || gotState == nil || gotState.Schema != connectStateSchema || gotState.LicenseID != "lic-1" {
		t.Fatalf("loadState = (%+v, %v)", gotState, err)
	}

	// Unknown identity role fails.
	if _, err := st.identityFile("bogus"); err == nil {
		t.Fatal("identityFile(bogus) succeeded, want error")
	}

	// ensureIdentity creates current once and is idempotent on repeat.
	cur1, created, err := st.ensureIdentity("current")
	if err != nil || !created || cur1.KID == "" {
		t.Fatalf("first ensureIdentity(current) = (%+v, %v, %v)", cur1.KID, created, err)
	}
	cur2, created, err := st.ensureIdentity("current")
	if err != nil || created || cur2.KID != cur1.KID {
		t.Fatalf("second ensureIdentity(current) = (%+v, %v, %v)", cur2.KID, created, err)
	}

	// Create next identity, test mismatched KID refusal, then promote and verify idempotency.
	nextID, created, err := st.ensureIdentity("next")
	if err != nil || !created || nextID.KID == cur1.KID {
		t.Fatalf("ensureIdentity(next) = (%+v, %v, %v)", nextID.KID, created, err)
	}
	if err := st.promoteIdentity("wrong-kid"); !errors.Is(err, errConnectStateUnsafe) {
		t.Fatalf("promoteIdentity(wrong-kid) err = %v, want errConnectStateUnsafe", err)
	}
	if err := st.promoteIdentity(nextID.KID); err != nil {
		t.Fatalf("promoteIdentity(next) err = %v", err)
	}
	// Repeating promoteIdentity after rename succeeds idempotently.
	if err := st.promoteIdentity(nextID.KID); err != nil {
		t.Fatalf("repeated promoteIdentity(next) err = %v", err)
	}
	// Promoting an unknown KID when only current exists is refused.
	if err := st.promoteIdentity("other-kid"); !errors.Is(err, errConnectStateUnsafe) {
		t.Fatalf("promoteIdentity(other-kid) err = %v, want errConnectStateUnsafe", err)
	}

	// writeToken writes 0600 file with trailing newline.
	if err := st.writeToken("ota-tok-abc"); err != nil {
		t.Fatalf("writeToken: %v", err)
	}
	tokBytes, present, err := readOwnerOnly(st.path(connectTokenFileName), 256)
	if err != nil || !present || string(tokBytes) != "ota-tok-abc\n" {
		t.Fatalf("read token = (%q, %v, %v)", tokBytes, present, err)
	}

	// newPending builds valid op and rejects oversized body or unknown operation.
	op, err := st.newPending("refresh", "refresh", connectv1.OpRefresh, "", 2, "current", false, []byte(`{"a":1}`))
	if err != nil {
		t.Fatalf("newPending: %v", err)
	}
	if op.Method != "POST" || op.Path != connectv1.PathRefresh || op.CreatedAt != "2026-08-01T10:00:00Z" || op.IdempotencyKey == "" {
		t.Fatalf("newPending op = %+v", op)
	}
	if _, err := st.newPending("refresh", "refresh", connectv1.OpRefresh, "", 2, "current", false, bytes.Repeat([]byte("x"), connectv1.BodyMax+1)); err == nil || !strings.Contains(err.Error(), "above the service's") {
		t.Fatalf("oversized newPending err = %v", err)
	}
	if _, err := st.newPending("bad", "bad", "unknown_op", "", 1, "current", false, []byte(`{}`)); err == nil {
		t.Fatal("unknown operation newPending succeeded, want error")
	}

	// Corrupted schema in state.json is rejected by readConnectState.
	if err := writeAtomic0600(st.path(connectStateFileName), []byte(`{"schema":"wrong.v0"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := readConnectState(st.dir); !errors.Is(err, errConnectStateUnsafe) {
		t.Fatalf("wrong schema err = %v, want errConnectStateUnsafe", err)
	}
	if err := writeAtomic0600(st.path(connectStateFileName), []byte(`{"schema":"`+connectStateSchema+`","unknown_field":1}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := readConnectState(st.dir); !errors.Is(err, errConnectStateUnsafe) {
		t.Fatalf("unknown field err = %v, want errConnectStateUnsafe", err)
	}
}
