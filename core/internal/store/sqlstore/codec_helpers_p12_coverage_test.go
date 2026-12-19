// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"bytes"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

func TestCodecHelpersJSONAndStringsP12(t *testing.T) {
	t.Parallel()

	// encJSON / decJSON
	if v, err := encJSON(nil); err != nil || v != nil {
		t.Fatalf("encJSON(nil) = (%v, %v), want (nil, nil)", v, err)
	}
	if v, err := encJSON(map[string]any{}); err != nil || v != nil {
		t.Fatalf("encJSON(empty) = (%v, %v), want (nil, nil)", v, err)
	}
	if _, err := encJSON(map[string]any{"bad": make(chan int)}); err == nil {
		t.Fatal("encJSON(unmarshalable) = nil error, want error")
	}
	encodedMap, err := encJSON(map[string]any{"k": "v", "n": float64(3)})
	if err != nil {
		t.Fatalf("encJSON(populated) unexpected error: %v", err)
	}
	sMap, ok := encodedMap.(string)
	if !ok || sMap == "" {
		t.Fatalf("encJSON(populated) = %T(%v), want non-empty string", encodedMap, encodedMap)
	}
	if got, err := decJSON(model.Record{}, "meta"); err != nil || got != nil {
		t.Fatalf("decJSON(null) = (%v, %v), want (nil, nil)", got, err)
	}
	gotMap, err := decJSON(model.Record{"meta": sMap}, "meta")
	if err != nil {
		t.Fatalf("decJSON(valid) unexpected error: %v", err)
	}
	if gotMap["k"] != "v" || gotMap["n"] != float64(3) {
		t.Fatalf("decJSON(valid) = %v, want k=v n=3", gotMap)
	}
	if _, err := decJSON(model.Record{"meta": "{broken"}, "meta"); err == nil {
		t.Fatal("decJSON(invalid) = nil error, want error")
	}

	// encStrings / decStrings
	if v, err := encStrings(nil); err != nil || v != nil {
		t.Fatalf("encStrings(nil) = (%v, %v), want (nil, nil)", v, err)
	}
	if v, err := encStrings([]string{}); err != nil || v != nil {
		t.Fatalf("encStrings(empty) = (%v, %v), want (nil, nil)", v, err)
	}
	encodedStrings, err := encStrings([]string{"alpha", "beta"})
	if err != nil {
		t.Fatalf("encStrings(populated) unexpected error: %v", err)
	}
	if got, err := decStrings(model.Record{}, "tags"); err != nil || got != nil {
		t.Fatalf("decStrings(null) = (%v, %v), want (nil, nil)", got, err)
	}
	gotStrings, err := decStrings(model.Record{"tags": encodedStrings}, "tags")
	if err != nil || len(gotStrings) != 2 || gotStrings[0] != "alpha" || gotStrings[1] != "beta" {
		t.Fatalf("decStrings(valid) = (%v, %v), want [alpha beta]", gotStrings, err)
	}
	if _, err := decStrings(model.Record{"tags": "not-json"}, "tags"); err == nil {
		t.Fatal("decStrings(invalid) = nil error, want error")
	}

	// encBools / decBools
	if v, err := encBools(nil); err != nil || v != nil {
		t.Fatalf("encBools(nil) = (%v, %v), want (nil, nil)", v, err)
	}
	if v, err := encBools(map[string]bool{}); err != nil || v != nil {
		t.Fatalf("encBools(empty) = (%v, %v), want (nil, nil)", v, err)
	}
	encodedBools, err := encBools(map[string]bool{"read": true, "write": false})
	if err != nil {
		t.Fatalf("encBools(populated) unexpected error: %v", err)
	}
	if got, err := decBools(model.Record{}, "flags"); err != nil || got != nil {
		t.Fatalf("decBools(null) = (%v, %v), want (nil, nil)", got, err)
	}
	gotBools, err := decBools(model.Record{"flags": encodedBools}, "flags")
	if err != nil || !gotBools["read"] || gotBools["write"] || len(gotBools) != 2 {
		t.Fatalf("decBools(valid) = (%v, %v), want {read:true write:false}", gotBools, err)
	}
	if _, err := decBools(model.Record{"flags": "[1,2]"}, "flags"); err == nil {
		t.Fatal("decBools(invalid) = nil error, want error")
	}
}

func TestCodecHelpersIDsAndTimestampsP12(t *testing.T) {
	t.Parallel()

	// encOptID / decID
	if v := encOptID(""); v != nil {
		t.Fatalf("encOptID(empty) = %v, want nil", v)
	}
	if v := encOptID(model.ID("00000000-0000-0000-0000-000000000000")); v != nil {
		t.Fatalf("encOptID(zero UUID) = %v, want nil", v)
	}
	id := model.NewID()
	if v := encOptID(id); v != id.String() {
		t.Fatalf("encOptID(%s) = %v, want %s", id, v, id.String())
	}
	if got := decID(model.Record{}, "parent_id"); !got.IsZero() {
		t.Fatalf("decID(null) = %q, want zero ID", got)
	}
	if got := decID(model.Record{"parent_id": id.String()}, "parent_id"); got != id {
		t.Fatalf("decID(valid) = %q, want %q", got, id)
	}

	// encTS / decTS
	now := model.NewTimestamp(time.Date(2026, 6, 15, 12, 30, 45, 0, time.UTC))
	enc := encTS(now)
	if enc != now.String() {
		t.Fatalf("encTS = %v, want %s", enc, now.String())
	}
	gotTS, err := decTS(model.Record{"ts": enc}, "ts")
	if err != nil || gotTS != now {
		t.Fatalf("decTS(valid) = (%v, %v), want (%v, nil)", gotTS, err, now)
	}
	if _, err := decTS(model.Record{"ts": "not-a-timestamp"}, "ts"); err == nil {
		t.Fatal("decTS(invalid) = nil error, want error")
	}

	// encOptTS / decOptTS
	if v := encOptTS(nil); v != nil {
		t.Fatalf("encOptTS(nil) = %v, want nil", v)
	}
	if v := encOptTS(&now); v != now.String() {
		t.Fatalf("encOptTS(&now) = %v, want %s", v, now.String())
	}
	if got, err := decOptTS(model.Record{}, "deleted_at"); err != nil || got != nil {
		t.Fatalf("decOptTS(null) = (%v, %v), want (nil, nil)", got, err)
	}
	gotOptTS, err := decOptTS(model.Record{"deleted_at": now.String()}, "deleted_at")
	if err != nil || gotOptTS == nil || *gotOptTS != now {
		t.Fatalf("decOptTS(valid) = (%v, %v), want (%v, nil)", gotOptTS, err, now)
	}
	if _, err := decOptTS(model.Record{"deleted_at": "bad"}, "deleted_at"); err == nil {
		t.Fatal("decOptTS(invalid) = nil error, want error")
	}
}

func TestCodecHelpersOptionalsAndFieldsP12(t *testing.T) {
	t.Parallel()

	// encBytes
	if v := encBytes(nil); v != nil {
		t.Fatalf("encBytes(nil) = %v, want nil", v)
	}
	if v := encBytes([]byte{}); v != nil {
		t.Fatalf("encBytes(empty) = %v, want nil", v)
	}
	raw := []byte{0x01, 0x02, 0x03}
	if got, ok := encBytes(raw).([]byte); !ok || !bytes.Equal(got, raw) {
		t.Fatalf("encBytes(raw) = %v, want %x", got, raw)
	}

	// encOptInt
	if v := encOptInt(0); v != nil {
		t.Fatalf("encOptInt(0) = %v, want nil", v)
	}
	if v := encOptInt(42); v != int64(42) {
		t.Fatalf("encOptInt(42) = %v, want 42", v)
	}

	// encOptStr
	if v := encOptStr(""); v != nil {
		t.Fatalf("encOptStr(empty) = %v, want nil", v)
	}
	if v := encOptStr("path/to/item"); v != "path/to/item" {
		t.Fatalf("encOptStr(non-empty) = %v, want path/to/item", v)
	}

	// field / indexedField / pdecl / pdeclStrings / pdeclBoolVector
	f := field("name", model.KindText, false)
	if f.Name != "name" || f.Kind != model.KindText || f.Nullable || f.Indexed {
		t.Fatalf("field() = %+v, unexpected", f)
	}
	idx := indexedField("parent_id", model.KindUUID, true)
	if idx.Name != "parent_id" || idx.Kind != model.KindUUID || !idx.Nullable || !idx.Indexed {
		t.Fatalf("indexedField() = %+v, unexpected", idx)
	}
	dStr := pdeclStrings("opaque label tags")
	if dStr == nil {
		t.Fatal("pdeclStrings returned nil")
	}
	dBool := pdeclBoolVector("feature flags")
	if dBool == nil {
		t.Fatal("pdeclBoolVector returned nil")
	}
	pf := pdecl(f, dStr)
	if pf.Principal != dStr || pf.Name != f.Name || pf.Kind != f.Kind {
		t.Fatalf("pdecl() = %+v, want Principal set and other fields preserved", pf)
	}
}
