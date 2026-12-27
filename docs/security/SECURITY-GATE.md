<!-- SPDX-FileCopyrightText: 2026 Olivares AI -->
<!-- SPDX-License-Identifier: AGPL-3.0-only -->

# Security gate runbook

This runbook describes the repeatable security checks and where they are wired.
Execution and acceptance must be established for the candidate being reviewed.
These checks do not replace an external penetration test, and none has been performed:
see [penetration-testing.md](../trust/penetration-testing.md). The adversarial
campaign starts from `task security:report`.

## What runs where

The [CI workflow](../../.github/workflows/pr-ci.yml) runs on every pull request to `main` and on
every push to `main`. The table describes wiring, not a successful execution: record
the exact SHA, run/job/step, result and omissions. A skipped or absent substantive
check is not a pass.

| Check | Command | pre-push hook | CI | Needs |
|-------|---------|---------------|----|-------|
| SAST (gosec, high-signal blocking set) | `bash scripts/sast.sh && bash scripts/test-sast-gate.sh` | the Go packages that the push touches (`scripts/sast.sh --packages`) | every module, in the `pr-security` job | `gosec` (`task tools`) |
| Dependency vulns (fail-closed) | `bash scripts/govulncheck-gate.sh`, `bash scripts/npm-vuln-gate.sh` | - | what the change adds or moves, in `pr-security`; all of them, in the [release workflow](../../.github/workflows/release.yml) | `govulncheck`, `pnpm`, `npm` + network |
| Secret scan | `task lint:secrets` | the pushed commits | the commits that a pull request adds, in `pr-security`; the full history, in [secrets-weekly](../../.github/workflows/secrets-weekly.yml), where scheduled runs are on or a maintainer starts it | `gitleaks` |
| Security invariants (policy tests) | Go test suites | - | the Go test shards | go toolchain |
| Fuzz smoke (bounded, every target) | `task fuzz:smoke` | - | not wired: run it by hand | go toolchain |
| Consolidated evidence report | `task security:report` | - | not wired: run it by hand | all of the above |

**The pre-push hook.** `task setup` installs it. It checks only what the push changes and is built to take
under two minutes: secrets in the pushed commits, SPDX headers, generated console output, the module
boundary, migrations, `go vet` and SAST. It runs no test. CI runs these checks again, so the hook saves a
round trip and is not a security boundary. The dependency gates need the network, so they run in CI and
at release. The **security invariants** (below) are plain Go tests: before you push a change to what one of
them protects, run `go test` on its package.

Measure `bash scripts/sast.sh` on the candidate and record the tool version, module set,
cache state and elapsed time with the result. Historical timings do not establish
the cost or outcome of the current candidate.

## SAST: gosec

`scripts/sast.sh` runs gosec over every module. The **blocking** gate runs only the
high-signal rules declared in `.github/linters/gosec.json` `block_rules` and requires **zero**
findings:

- **G201/G202** SQL injection · **G203** template/XSS · **G204** command injection
- **G107** SSRF · **G401/G404** weak crypto / weak RNG · **G402/G403** TLS misconfig
- **G501–G505** blocklisted weak-crypto imports (md5/des/rc4/sha1)

Every other gosec rule (G101 name-matched credentials, G104 unhandled errors,
G115/G703 integer-overflow-on-conversion, G304 file-path-from-variable, G301/G302/G306
file permissions, …) is **high-false-positive** in this tree and is **non-blocking**.
Their real-risk counterparts are covered elsewhere: `gitleaks` + the no-secrets-in-logs
invariant for credentials; the plugin/rich-doc sandboxes for hostile path
handling; `go vet` + review for error discipline. They stay visible in the informational
full scan (`task security:report`), so nothing is hidden, just not release-blocking.

### Before CI: the pre-push leg

`scripts/sast.sh --packages ./dir...` runs the same blocking gate (same rules, flags and
fail-closed checks) over just the named package directories; `/...` works as in Go. The
pre-push hook runs it on the packages the push changes, right after `go vet`, so a new
`exec.Command` with variable arguments meets the gate before CI does.
A whole-module scan of `cmd/olivares` needs more than 4 GiB; a package does not.
The hook prints `SAST NOT CHECKED` when the pushed tree has no such gate or the host has no
`gosec` (`task tools`); CI still runs the whole gate.

### <a name="justifying-a-finding"></a>Justifying a finding

When gosec flags a line in a blocking rule you have two options:

1. **Fix it.** The correct outcome for a genuine finding.
2. **Annotate a reviewed false positive** with a *dedicated* comment on the flagged
   line (or the line directly above, for a multi-line statement):

   ```go
   client.Transport = &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}} // #nosec G402 -- opt-in --insecure for local/self-signed endpoints
   ```

   The gate runs gosec with `-nosec-require-rules -nosec-require-justification`, so a
   bare `#nosec` or one without a `-- <reason>` **fails** the gate. A suppression can
   never be a silent blanket. Note: gosec does **not** honor `//nolint:gosec` (that is
   golangci-lint's directive): use `#nosec`.

## Fuzz smoke

`scripts/fuzz-smoke.sh` enumerates every `func Fuzz*` and runs each for a short,
bounded `OLIVARES_FUZZTIME` (default 10 s) from its committed seed corpus: a smoke,
not a discovery campaign. `go test -fuzz` fuzzes one target per package invocation, so
targets are run one at a time by anchored name. A crash or invariant failure is a gate
failure. New parser/decoder surfaces should ship a fuzz target (for example
`FuzzParseManifest` for OTA manifests and `FuzzParseCompactJWS` for SSF/CAEP tokens).

## Dependency vulnerabilities

`scripts/govulncheck-gate.sh` is the **fail-closed** form of a plain `govulncheck ./...` over every module: it fails on
any *called* vulnerability not covered by `.github/linters/govulncheck-allow.yaml`. Every allowlist
entry MUST carry an `expires` date; an expired entry also fails, so a temporary
exception can never become permanent. A vulnerability **with an available fix is never
allowlisted**: bump the dependency instead. `scripts/npm-vuln-gate.sh` does the same for every tracked JavaScript lockfile,
on high and critical advisories.

An advisory is published on its own day, not when this repository changes, so each run asks one question:

| Run | Command | It refuses |
|---|---|---|
| Pull request | `--since <base>` | a vulnerable module or package version that the base does not have, or a vulnerable package that starts to ship. Without a changed `go.mod`, `go.sum`, `go.work` or lockfile there is nothing to ask |
| Release | no argument for Go, `--release` for JavaScript | a called vulnerability in any Go module, and an advisory in a JavaScript package that ships. In one that only builds or tests the product it is a warning, except malicious code |
| Every night | no argument | nothing: a maintainers' script keeps everything found in one issue, each with the day to fix it by, and closes it when nothing is left |

## Consolidated evidence

`task security:report` writes `dist/security/gate-report.md`: the full informational
SAST scan, the vuln gate result, the secret-scan status and SBOM presence. Git ignores
the file, because it describes one commit on one day. It reports what ran: a tool that
did not run is recorded as "not run", never as a pass.

## Security invariants

Policy tests that fail if one of these invariants regresses, so a change cannot
break one silently. They are plain Go tests, and CI runs them in its Go test shards:

- **Fail-closed default**: `cmd/olivares/security_invariants_test.go`:
  every edition defaults a per-control availability dependency to fail-closed.
- **observer never-deny**: `connectors/claude/observer_invariant_test.go`: an
  observe-class hook is never deny-capable, and a gating/unknown event never silently
  degrades to never-deny.
- **DR passphrase floor**: `core/api/dr_passphrase_invariant_test.go`: the ≥12-rune
  floor is enforced on the create paths and deliberately absent on restore (legacy
  recovery).
- **No secrets in logs**: a repository-wide static guard that a known sensitive key is
  never logged with an un-redacted value.

## For the adversarial campaign

Security-gate scaffolding is ready; the adversarial campaign starts on top of
`task security:report`. The vuln allowlist, the `#nosec` justifications, and the
informational SAST scan are the inputs it audits.
