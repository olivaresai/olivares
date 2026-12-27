// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"unicode/utf8"
)

var (
	terminalWorkStatuses = setOf("completed", "failed", "canceled")
)

func broken(status int, code string) error {
	return &workError{status: status, code: code, verdict: VerdictBroken}
}

func unknown(code string, cause error) error {
	return &workError{status: 503, code: code, verdict: VerdictUnknown, cause: cause}
}

func asWorkError(err error) *workError {
	var we *workError
	if errors.As(err, &we) {
		return we
	}
	return nil
}

func boundedToken(s string, limit int) bool {
	return len(s) >= 1 && len(s) <= limit && utf8.ValidString(s) && workTokenRE.MatchString(s)
}

func boundedText(s string, minimum, limit int) bool {
	return len(s) >= minimum && len(s) <= limit && utf8.ValidString(s)
}

func hashBytes(b []byte) []byte {
	s := sha256.Sum256(b)
	return s[:]
}

// canonicalJSON is the kernel's constrained JCS boundary. It rejects trailing
// input and non-integral numbers, disables HTML rewriting and relies on
// encoding/json's lexical map-key ordering. Work command documents contain no
// floating-point fields, avoiding the only JCS number-normalisation ambiguity.
func canonicalJSON(v any) ([]byte, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var normalized any
	if err := dec.Decode(&normalized); err != nil {
		return nil, err
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("work canonical json: trailing input")
	}
	if err := rejectFractionalNumbers(normalized); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(normalized); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte{'\n'}), nil
}

var workTokenRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

func setOf(v ...string) map[string]bool {
	out := make(map[string]bool, len(v))
	for _, s := range v {
		out[s] = true
	}
	return out
}

type workError struct {
	status  int
	code    string
	verdict AssessmentVerdict
	cause   error
	// field names the command field that caused the rejection, in the CALLER's
	// vocabulary (`blocked_code`, not `Code`). Empty when the rejection is not about a field.
	field string
	// message is the sentence a person reads for this refusal when the handler knows more
	// than its code says. Empty takes the sentence of the code (workAnswers).
	message string
}

func (e *workError) Error() string {
	if e.cause != nil {
		return e.code + ": " + e.cause.Error()
	}
	return e.code
}

func (e *workError) Unwrap() error { return e.cause }

func rejectFractionalNumbers(v any) error {
	switch x := v.(type) {
	case json.Number:
		if _, err := x.Int64(); err != nil {
			return fmt.Errorf("work canonical json: non-integral number")
		}
	case []any:
		for _, item := range x {
			if err := rejectFractionalNumbers(item); err != nil {
				return err
			}
		}
	case map[string]any:
		for _, item := range x {
			if err := rejectFractionalNumbers(item); err != nil {
				return err
			}
		}
	}
	return nil
}
