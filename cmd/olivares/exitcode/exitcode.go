// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package exitcode defines the olivares CLI exit-code contract. Scripts and CI
// pipelines branch on these values, so they are API: never renumber an existing
// code, only append.
package exitcode

import "errors"

// The exit-code contract (documented in `olivares help exit-codes`).
const (
	// OK — the command succeeded. From `activate` it means that the license is in
	// place on this server: when the licensed build still has to follow (a restart,
	// or a package channel that does not give it yet), the output names the next step.
	OK = 0
	// Err — generic failure with no more specific classification.
	Err = 1
	// Usage — the invocation itself is wrong (unknown flag, bad arguments).
	Usage = 2
	// Auth - the server rejected the caller (401/403).
	Auth = 3
	// NotFound — the addressed entity does not exist (404).
	NotFound = 4
	// Conflict — the request contradicts current state (409).
	Conflict = 5
	// Server - a required server, service, or store failed or could not
	// be accessed. `db check --strict` also uses this code when connection or
	// authentication failure prevents a role verdict. Resolve the reported
	// dependency failure before retrying; a proven role refusal uses code 1.
	Server = 6
	// Degraded — the command succeeded but reports a degraded condition
	// (`status` when the engine is not fully ok; `security check` on an
	// affected version; `activate` when the activation is stored but its
	// license waits for this server's clock or has already ended at it, or the
	// server keeps another license; `deactivate` when the key is released and the
	// server still uses a license or keeps an add-on on; `license uninstall` when
	// the license is removed and the add-ons it turned on could not be turned off;
	// `dr backup`, `dr verify`, and `dr drill --from` when the data directory or
	// bundle contains undeclared content omitted from the bundle).
	Degraded = 7
	// Indeterminate — the command could not reach a verdict because an input it
	// needs is UNKNOWN, as distinct from a verdict of "fine" (0) or "bad" (7)
	// and from a failure to run (1). `security check` returns it when the build
	// declares no usable version, so no advisory range can be evaluated against
	// it: a clean answer there would be an artifact, not a measurement.
	// A fleet sweep must treat this as "not yet answered", never as "clean".
	Indeterminate = 8
	// Edition — the capability asked for is a feature of Olivares AI Engineer or
	// Olivares AI Business that this build or its license does not include. It is not a failure of the request
	// or of the engine; the answer names where the capability is described.
	Edition = 9
	// SessionFailed is a pipeline turn or session that failed.
	SessionFailed = 10
	// ApprovalRequired means the session is waiting for a human decision.
	ApprovalRequired = 11
	// RunTimeout means the run reached its requested deadline.
	RunTimeout = 12
	// CostCap means the engine stopped the run at its requested cost ceiling.
	CostCap = 13
	// SessionLimit means another tool or policy limit stopped the run.
	SessionLimit = 14
	// Refused means the engine refused to boot on a configuration or a store that
	// only an operator can change: a store whose core or module schema a newer release
	// wrote, a permanent store-guard refusal (incompatible edition or guard history,
	// invalid bootstrap receipts, divergent control-plane shape or function, broken or
	// operator-blocked guard gate, receipt conflict, or unsupported PostgreSQL major),
	// a PostgreSQL package upgrade without the --admin-dsn its pre-migration
	// snapshot needs, or an audit signing key that a key transition in the ledger
	// retired. Applies to `serve` and commands that start the engine's store,
	// such as `audit` (excluding `audit verify`), `dr`, `eventing`, `admin`, `keys`,
	// `secrets`, `sources`, `superadmin`, `support`, and `ddil import`. Starting the
	// same binary again fails the same way, so the systemd unit does not restart
	// `serve` on it; after fixing the cause, start the unit explicitly.
	Refused = 15
)

// coded wraps an error with the exit code the process must return.
type coded struct {
	code int
	err  error
}

func (c coded) Error() string {
	if c.err == nil {
		return ""
	}
	return c.err.Error()
}

func (c coded) Unwrap() error { return c.err }

// New wraps err so the CLI exits with code. A nil err still carries the code
// with an empty message (used for quiet degraded exits whose report is already
// on stdout).
func New(code int, err error) error { return coded{code: code, err: err} }

// From extracts the exit code carried by err, or Err when none is attached.
func From(err error) int {
	var c coded
	if errors.As(err, &c) {
		return c.code
	}
	return Err
}

// Has reports whether err already carries a code of its own.
//
// From cannot answer this: it returns Err (1) both for "classified as the
// generic failure" and for "not classified at all", and a caller supplying a
// FALLBACK has to tell those apart.
func Has(err error) bool {
	var c coded
	return errors.As(err, &c)
}

// Or classifies err as fallback ONLY if nothing already classified it, and
// returns it untouched otherwise.
//
// It is the shape a call site wants when it knows the code an UNCLASSIFIED
// failure deserves but must not overrule a helper that knew better. New is the
// shape for the opposite case — the call site itself establishing the code.
//
// The distinction is not academic (C08-03). Four CLI clients wrote
// New(Server, …) around cliTransport, whose refusals about the caller's own
// arguments are classified Usage: a mistyped --pin-sha256 came back as 6, "the
// control plane failed or was unreachable", from `mcp`, `findings`, `compliance`
// and `auth status`, while the identical mistake exits 2 from `agent session
// ls`. A script that retries a 6 retried a typo forever, and the operator was
// told to go look at a healthy server.
func Or(fallback int, err error) error {
	if err == nil || Has(err) {
		return err
	}
	return New(fallback, err)
}

// Silent reports whether err carries no message of its own — the command
// already printed its report and the wrapper exists only for the code.
func Silent(err error) bool {
	var c coded
	return errors.As(err, &c) && c.err == nil
}
