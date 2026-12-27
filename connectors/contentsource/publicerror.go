// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package contentsource

// PublicError is a failure whose text is written for the person who set the source up: a
// setting that is missing, or what the vendor answered when it refused the sign-in. The text
// never holds a credential. Every other error of a connector ran with the live credential,
// so the engine shows only that it failed.
type PublicError struct {
	Text string
	// Status is the HTTP status of the vendor's answer, and 0 when the failure is not one. It is
	// 429 for a vendor that got too many requests, whatever status it says that with.
	Status int
}

func (e *PublicError) Error() string { return e.Text }
