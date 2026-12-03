// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
)

const acpMaxInlineBase64Bytes = 64 << 10

// truncateOversizedBase64InACPUpdate replaces base64 blobs exceeding 64 KiB inside
// ACP session/update notifications before they enter the attach ring or I/O recorder,
// preserving valid single-line JSON without retaining multi-megabyte binary payloads.
func truncateOversizedBase64InACPUpdate(data []byte) []byte {
	if len(data) <= acpMaxInlineBase64Bytes || !bytes.Contains(data, []byte(`"session/update"`)) {
		return data
	}
	var root any
	if json.Unmarshal(data, &root) != nil {
		return data
	}
	obj, ok := root.(map[string]any)
	if !ok || obj["method"] != acpNotifySessionUpdate {
		return data
	}
	if !scrubOversizedBase64Value(obj) {
		return data
	}
	encoded, err := json.Marshal(obj)
	if err != nil {
		return data
	}
	return encoded
}

func scrubOversizedBase64Value(v any) bool {
	changed := false
	switch node := v.(type) {
	case map[string]any:
		for k, val := range node {
			switch child := val.(type) {
			case string:
				if replacement, ok := replaceOversizedBase64String(child); ok {
					node[k] = replacement
					changed = true
				}
			case map[string]any, []any:
				if scrubOversizedBase64Value(child) {
					changed = true
				}
			}
		}
	case []any:
		for i, val := range node {
			switch child := val.(type) {
			case string:
				if replacement, ok := replaceOversizedBase64String(child); ok {
					node[i] = replacement
					changed = true
				}
			case map[string]any, []any:
				if scrubOversizedBase64Value(child) {
					changed = true
				}
			}
		}
	}
	return changed
}

func replaceOversizedBase64String(s string) (string, bool) {
	if len(s) <= acpMaxInlineBase64Bytes {
		return "", false
	}
	payload := s
	if strings.HasPrefix(payload, "data:") {
		if idx := strings.Index(payload, ";base64,"); idx > 0 {
			payload = payload[idx+len(";base64,"):]
		}
	}
	if len(payload) <= acpMaxInlineBase64Bytes || !looksLikeBase64Payload(payload) {
		return "", false
	}
	return "[truncated base64 payload: " + strconv.Itoa(len(payload)) + " bytes]", true
}

func looksLikeBase64Payload(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z':
		case c >= 'a' && c <= 'z':
		case c >= '0' && c <= '9':
		case c == '+' || c == '/' || c == '=' || c == '-' || c == '_':
		default:
			return false
		}
	}
	return true
}
