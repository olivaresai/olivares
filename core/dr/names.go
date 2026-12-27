// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

import (
	"encoding/base64"
	"fmt"
	"strings"
	"unicode/utf8"
)

// A file name on Linux is any bytes, and a folder that came from an older system holds names in
// Latin-1 or Shift JIS. A sealed tree keeps them. The manifest and the records a restore works from
// are JSON, which holds UTF-8 only and writes U+FFFD for each other byte.

// recordedName is name as a manifest records it. Two names of one folder may be recorded as one.
func recordedName(name string) string {
	if utf8.ValidString(name) {
		return name
	}
	return string([]rune(name))
}

// pathBytes starts the text of a path that is not UTF-8 (PathText). No path holds a NUL, so a reader
// that does not know the form fails on it and never takes it for another file.
const pathBytes = "\x00"

// PathText is p as text that JSON keeps whole: p itself when it is UTF-8, else its bytes in base64.
func PathText(p string) string {
	if utf8.ValidString(p) {
		return p
	}
	return pathBytes + base64.StdEncoding.EncodeToString([]byte(p))
}

// ParsePathText is the path PathText wrote as text.
func ParsePathText(text string) (string, error) {
	coded, is := strings.CutPrefix(text, pathBytes)
	if !is {
		return text, nil
	}
	p, err := base64.StdEncoding.DecodeString(coded)
	if err != nil {
		return "", fmt.Errorf("read the path %q: %w", text, err)
	}
	return string(p), nil
}
