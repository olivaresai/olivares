// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"encoding/json"
	"sort"
	"time"
	"unicode/utf8"
)

// MaxToolDefinitionBytes caps each stored/diffed tool definition snapshot at
// 64 KiB. Fingerprints are always computed over the full definition before
// bounding; if a snapshot is cut to this cap, Truncated and OriginalBytes
// record the cut explicitly (never silent redaction).
const MaxToolDefinitionBytes = 64 * 1024

// ToolDefinitionSnapshot is the bounded durable form of one observed MCP tool
// definition. When Truncated is true, the stored tool fields were cut to fit
// within MaxBytes from OriginalBytes while the pin fingerprint still covers the
// full untrusted definition. HazardCount, FullScanned, ScanIncomplete, and
// ScanIncompleteReason preserve the result of scanning the full definition
// before bounding so hidden characters past MaxBytes or at deep nesting are
// never reported clean.
type ToolDefinitionSnapshot struct {
	Tool                 Tool            `json:"tool"`
	Raw                  json.RawMessage `json:"raw,omitempty"`
	Truncated            bool            `json:"truncated,omitempty"`
	OriginalBytes        int             `json:"original_bytes,omitempty"`
	MaxBytes             int             `json:"max_bytes,omitempty"`
	FullScanned          bool            `json:"full_scanned,omitempty"`
	HazardCount          int             `json:"hazard_count,omitempty"`
	ScanIncomplete       bool            `json:"scan_incomplete,omitempty"`
	ScanIncompleteReason string          `json:"scan_incomplete_reason,omitempty"`
}

type toolDefinitionSnapshotWire struct {
	Tool                 *Tool           `json:"tool,omitempty"`
	Raw                  json.RawMessage `json:"raw,omitempty"`
	RawText              string          `json:"raw_text,omitempty"`
	Truncated            bool            `json:"truncated,omitempty"`
	OriginalBytes        int             `json:"original_bytes,omitempty"`
	MaxBytes             int             `json:"max_bytes,omitempty"`
	FullScanned          bool            `json:"full_scanned,omitempty"`
	HazardCount          int             `json:"hazard_count,omitempty"`
	ScanIncomplete       bool            `json:"scan_incomplete,omitempty"`
	ScanIncompleteReason string          `json:"scan_incomplete_reason,omitempty"`
}

// MarshalJSON stores the canonical raw tool definition without duplicating the
// parsed Tool struct when Raw is populated, so definitions fit without
// unnecessary truncation while their JSON-escaped form stays within
// MaxToolDefinitionBytes. RawText preserves exact bytes across JSON round-trips
// even when nested objects carry duplicate keys or HTML-escaped characters.
func (s ToolDefinitionSnapshot) MarshalJSON() ([]byte, error) {
	w := toolDefinitionSnapshotWire{
		Truncated:            s.Truncated,
		OriginalBytes:        s.OriginalBytes,
		MaxBytes:             s.MaxBytes,
		FullScanned:          s.FullScanned,
		HazardCount:          s.HazardCount,
		ScanIncomplete:       s.ScanIncomplete,
		ScanIncompleteReason: s.ScanIncompleteReason,
	}
	if len(s.Raw) > 0 && json.Valid(s.Raw) {
		w.RawText = string(s.Raw)
	} else {
		clean := cleanToolForSnapshot(s.Tool)
		w.Tool = &clean
	}
	return json.Marshal(w)
}

// UnmarshalJSON restores both Raw and Tool whether the durable column stored
// verbatim RawText, a raw JSON object, or a Tool-only snapshot.
func (s *ToolDefinitionSnapshot) UnmarshalJSON(data []byte) error {
	var w toolDefinitionSnapshotWire
	if err := json.Unmarshal(data, &w); err != nil {
		return err
	}
	*s = ToolDefinitionSnapshot{
		Truncated:            w.Truncated,
		OriginalBytes:        w.OriginalBytes,
		MaxBytes:             w.MaxBytes,
		FullScanned:          w.FullScanned,
		HazardCount:          w.HazardCount,
		ScanIncomplete:       w.ScanIncomplete,
		ScanIncompleteReason: w.ScanIncompleteReason,
	}
	rawBytes := w.Raw
	if w.RawText != "" && json.Valid([]byte(w.RawText)) {
		rawBytes = json.RawMessage(w.RawText)
	}
	if len(rawBytes) > 0 {
		s.Raw = append(json.RawMessage(nil), rawBytes...)
		var parsed Tool
		if json.Unmarshal(rawBytes, &parsed) == nil {
			s.Tool = cleanToolForSnapshot(parsed)
		}
	}
	if w.Tool != nil {
		s.Tool = cleanToolForSnapshot(*w.Tool)
		if len(s.Raw) == 0 {
			s.Raw = ToolToPinRaw(s.Tool)
		}
	}
	return nil
}

// SnapshotRawDefinition returns the canonical raw JSON bytes for snap, deriving
// them from snap.Tool when snap.Raw was not populated directly.
func SnapshotRawDefinition(snap ToolDefinitionSnapshot) json.RawMessage {
	if len(snap.Raw) > 0 && json.Valid(snap.Raw) {
		return CanonicalToolPinPayload(snap.Raw)
	}
	return ToolToPinRaw(snap.Tool)
}

// SnapshotPinFingerprint computes the toolpin-def-v1 digest of snap.
func SnapshotPinFingerprint(snap ToolDefinitionSnapshot) string {
	return ToolPinFingerprint(SnapshotRawDefinition(snap))
}

// ToolPinDriftReview holds the approved and live tool snapshots used for
// side-by-side operator drift inspection. Raw tool definitions live only in
// the pin store / review surface and are NEVER written to logs or the
// immutable audit ledger (only digests enter the ledger).
type ToolPinDriftReview struct {
	Server                       string
	Tool                         string
	Version                      int64
	ApprovedFingerprint          string
	LiveFingerprint              string
	DriftAt                      time.Time
	Approved                     *Tool
	ApprovedRaw                  json.RawMessage
	ApprovedTruncated            bool
	ApprovedOriginalBytes        int
	ApprovedFullScanned          bool
	ApprovedHazardCount          int
	ApprovedScanIncomplete       bool
	ApprovedScanIncompleteReason string
	Live                         *Tool
	LiveRaw                      json.RawMessage
	LiveTruncated                bool
	LiveOriginalBytes            int
	LiveFullScanned              bool
	LiveHazardCount              int
	LiveScanIncomplete           bool
	LiveScanIncompleteReason     string
}

// ToolPinDiffProvider is an optional ToolPinAdmin capability that supplies the
// approved and live tool definitions for a drifted tool so an operator can
// inspect a plain side-by-side canonical diff before deciding whether to
// approve or revoke the pin.
type ToolPinDiffProvider interface {
	DriftReview(ctx context.Context, server, tool string) (ToolPinDriftReview, bool, error)
}

// BoundRawToolDefinition returns a durable, size-bounded snapshot of raw capped
// at maxBytes (default MaxToolDefinitionBytes). Untruncated snapshots preserve
// every top-level JSON member hashed by ToolPinFingerprint (excluding "icons")
// so SnapshotPinFingerprint(snap) equals ToolPinFingerprint(raw).
func BoundRawToolDefinition(raw json.RawMessage, maxBytes int) ToolDefinitionSnapshot {
	if maxBytes <= 0 {
		maxBytes = MaxToolDefinitionBytes
	}
	canon := CanonicalToolPinPayload(raw)
	if !json.Valid(canon) {
		canon = encodeRawAsJSONString(raw)
	}
	var parsed Tool
	_ = json.Unmarshal(canon, &parsed)
	clean := cleanToolForSnapshot(parsed)

	candidate := ToolDefinitionSnapshot{
		Tool: clean,
		Raw:  canon,
	}
	if encoded, err := json.Marshal(candidate); err == nil && len(encoded) <= maxBytes {
		return candidate
	}
	origBytes := len(canon)

	const envelopeReserve = 384
	budget := max(maxBytes-envelopeReserve, 512)

	var rawObj map[string]json.RawMessage
	_ = json.Unmarshal(canon, &rawObj)

	trimmed := clean
	trimmed.OutputSchema = nil
	trimmed.Meta = nil
	trimmed.Name = truncateUTF8(trimmed.Name, min(512, budget/8))
	trimmed.Title = truncateUTF8(trimmed.Title, min(512, budget/8))
	if trimmed.Annotations != nil {
		ann := *trimmed.Annotations
		ann.Title = truncateUTF8(ann.Title, min(512, budget/8))
		trimmed.Annotations = &ann
	}

	// Preserve small extra top-level members (_meta, execution, unknown keys) when
	// possible, truncating oversized ones as bounded strings so changed fields remain visible.
	extraMembers := map[string]any{}
	if len(rawObj) > 0 {
		extraKeys := make([]string, 0, len(rawObj))
		for k := range rawObj {
			switch k {
			case "name", "title", "description", "inputSchema", "annotations", "icons":
				continue
			default:
				extraKeys = append(extraKeys, k)
			}
		}
		sort.Strings(extraKeys)
		extraBudget := min(budget/6, 4096)
		usedExtra := 0
		for _, k := range extraKeys {
			if usedExtra >= extraBudget {
				break
			}
			sk := truncateUTF8(k, 128)
			val := rawObj[k]
			if len(val) <= min(512, extraBudget-usedExtra) && json.Valid(val) {
				extraMembers[sk] = val
				usedExtra += len(sk) + len(val) + 8
			} else {
				cut := truncateUTF8(string(val), min(256, max(extraBudget-usedExtra, 64)))
				extraMembers[sk] = cut
				usedExtra += len(sk) + len(cut) + 8
			}
		}
	}

	extraBytes := 0
	if len(extraMembers) > 0 {
		if eb, err := json.Marshal(extraMembers); err == nil {
			extraBytes = len(eb)
		}
	}

	used := len(trimmed.Name) + len(trimmed.Title) + extraBytes + 128
	rem := max(budget-used, 256)
	descLen := len(trimmed.Description)
	schemaLen := len(trimmed.InputSchema)

	var descCap, schemaCap int
	switch {
	case descLen+schemaLen <= rem:
		descCap, schemaCap = descLen, schemaLen
	case descLen <= rem/2:
		descCap = descLen
		schemaCap = rem - descCap
	case schemaLen <= rem/2:
		schemaCap = schemaLen
		descCap = rem - schemaCap
	default:
		descCap = rem / 2
		schemaCap = rem - descCap
	}

	if len(trimmed.Description) > descCap {
		trimmed.Description = truncateUTF8(trimmed.Description, descCap)
	}
	if len(trimmed.InputSchema) > schemaCap {
		trimmed.InputSchema = encodeRawAsJSONString([]byte(truncateUTF8(string(trimmed.InputSchema), max(schemaCap-16, 64))))
	}

	buildTrimmedRaw := func(t Tool, extras map[string]any) json.RawMessage {
		base := ToolToPinRaw(t)
		if len(extras) == 0 {
			return base
		}
		var m map[string]any
		if json.Unmarshal(base, &m) != nil || m == nil {
			return base
		}
		for k, v := range extras {
			if _, exists := m[k]; !exists {
				m[k] = v
			}
		}
		merged, err := json.Marshal(m)
		if err != nil {
			return base
		}
		return CanonicalToolPinPayload(merged)
	}

	snap := ToolDefinitionSnapshot{
		Tool:          trimmed,
		Raw:           buildTrimmedRaw(trimmed, extraMembers),
		Truncated:     true,
		OriginalBytes: origBytes,
		MaxBytes:      maxBytes,
	}
	// Shrink iteratively if JSON escaping expanded the encoded size past maxBytes.
	for step := 0; step < 8; step++ {
		out, merr := json.Marshal(snap)
		if merr == nil && len(out) <= maxBytes {
			break
		}
		if len(snap.Tool.InputSchema) > 128 {
			snap.Tool.InputSchema = encodeRawAsJSONString([]byte(truncateUTF8(string(snap.Tool.InputSchema), len(snap.Tool.InputSchema)/2)))
		}
		if len(snap.Tool.Description) > 128 {
			snap.Tool.Description = truncateUTF8(snap.Tool.Description, len(snap.Tool.Description)/2)
		}
		snap.Raw = buildTrimmedRaw(snap.Tool, nil)
	}
	return snap
}

// BoundToolDefinition returns a durable, size-bounded copy of t capped at
// maxBytes (default MaxToolDefinitionBytes). It never mutates t and never
// silently redacts: when the serialized tool exceeds maxBytes, Truncated is set
// to true alongside OriginalBytes and MaxBytes.
func BoundToolDefinition(t Tool, maxBytes int) ToolDefinitionSnapshot {
	clean := cleanToolForSnapshot(t)
	snap := BoundRawToolDefinition(ToolToPinRaw(clean), maxBytes)
	if !snap.Truncated {
		snap.Tool = clean
	}
	return snap
}

func cleanToolForSnapshot(t Tool) Tool {
	out := Tool{
		Name:        t.Name,
		Title:       t.Title,
		Description: t.Description,
	}
	if t.Annotations != nil {
		ann := ToolAnnotations{Title: t.Annotations.Title}
		if t.Annotations.ReadOnlyHint != nil {
			v := *t.Annotations.ReadOnlyHint
			ann.ReadOnlyHint = &v
		}
		if t.Annotations.DestructiveHint != nil {
			v := *t.Annotations.DestructiveHint
			ann.DestructiveHint = &v
		}
		if t.Annotations.IdempotentHint != nil {
			v := *t.Annotations.IdempotentHint
			ann.IdempotentHint = &v
		}
		if t.Annotations.OpenWorldHint != nil {
			v := *t.Annotations.OpenWorldHint
			ann.OpenWorldHint = &v
		}
		out.Annotations = &ann
	}
	if len(t.InputSchema) > 0 {
		if json.Valid(t.InputSchema) {
			out.InputSchema = append(json.RawMessage(nil), t.InputSchema...)
		} else {
			out.InputSchema = encodeRawAsJSONString(t.InputSchema)
		}
	}
	if len(t.OutputSchema) > 0 {
		if json.Valid(t.OutputSchema) {
			out.OutputSchema = append(json.RawMessage(nil), t.OutputSchema...)
		} else {
			out.OutputSchema = encodeRawAsJSONString(t.OutputSchema)
		}
	}
	if len(t.Meta) > 0 {
		if json.Valid(t.Meta) {
			out.Meta = append(json.RawMessage(nil), t.Meta...)
		} else {
			out.Meta = encodeRawAsJSONString(t.Meta)
		}
	}
	return out
}

func encodeRawAsJSONString(raw []byte) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	b, err := json.Marshal(string(raw))
	if err != nil {
		return nil
	}
	return json.RawMessage(b)
}

func truncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) == 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
