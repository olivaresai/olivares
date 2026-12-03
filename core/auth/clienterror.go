// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import "fmt"

// ClientError is a refusal whose whole text is meant for the caller: a public sentinel and
// a detail about the caller's own request, such as the field a validation refused. The API
// answers a code below 500 with the sentinel's own text and never with what is wrapped
// around or beside it; a ClientError is how a detail is made part of the answer.
//
// The detail is written by the refusing site from constants and the caller's own input.
// It never carries another error: a cause goes in the log, not in a ClientError.
type ClientError struct {
	sentinel error
	text     string
}

// ClientErrorf is the refusal sentinel with a detail: its text is the sentinel's, a colon and
// the detail, as fmt.Errorf("%w: "+format, sentinel, args...) wrote it. The format takes no
// %w: an error's text is never a public detail.
func ClientErrorf(sentinel error, format string, args ...any) error {
	return &ClientError{sentinel: sentinel, text: sentinel.Error() + ": " + fmt.Sprintf(format, args...)}
}

func (e *ClientError) Error() string { return e.text }

// Unwrap is the sentinel, so errors.Is and the status table read the refusal as before.
func (e *ClientError) Unwrap() error { return e.sentinel }

// ClientMessage is the text the API answers with.
func (e *ClientError) ClientMessage() string { return e.text }
