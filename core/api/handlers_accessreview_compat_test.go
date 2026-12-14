// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

// TestAccessReviewPackMatchesV100Serialization verifies that accessReviewPack and
// accessReviewDigest produce byte-identical JSON and SHA-256 preimages to 1.0.0.
func TestAccessReviewPackMatchesV100Serialization(t *testing.T) {
	ts := model.NewTimestamp(time.Date(2026, 12, 9, 1, 0, 0, 123456789, time.UTC))
	pack := accessReviewPack{
		Resource:    accessReviewResource{Type: "agent", ID: "01960000-0000-7000-8000-000000000001"},
		Tenant:      "01960000-0000-7000-8000-000000000002",
		GeneratedAt: ts,
		Assurance:   3,
		Permissions: []string{"agent:read"},
		Entries:     []accessReviewEntry{},
	}
	gotJSON, err := json.Marshal(pack)
	if err != nil {
		t.Fatal(err)
	}
	gotDigest, err := accessReviewDigest(pack)
	if err != nil {
		t.Fatal(err)
	}

	const wantJSON = `{"resource":{"type":"agent","id":"01960000-0000-7000-8000-000000000001"},"tenant":"01960000-0000-7000-8000-000000000002","generated_at":{},"assurance":3,"permissions":["agent:read"],"population":null,"entries":[],"integrity":{"pack_sha256":"","sealed":false}}`
	if string(gotJSON) != wantJSON {
		t.Fatalf("accessReviewPack JSON =\n  %s\nwant 1.0.0 bytes:\n  %s", string(gotJSON), wantJSON)
	}
	wantSum := sha256.Sum256([]byte(wantJSON))
	wantDigest := hex.EncodeToString(wantSum[:])
	if gotDigest != wantDigest {
		t.Fatalf("accessReviewDigest = %s, want 1.0.0 digest %s", gotDigest, wantDigest)
	}
}
