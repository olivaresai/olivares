// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { describe, expect, it } from 'vitest'
import { renderIntel, screen } from '@/test/intel'
import type { RunDTO } from '@/lib/api/sessions/types'
import {
  hostBoundaryBlocked,
  hostIsolationUnavailable,
  hostSELinuxBoundaryRefused,
  isResumableRun,
} from './provenance'
import { SessionFailure } from './session-failure'

function failedRun(reason: string): RunDTO {
  return {
    process_state: 'failed',
    peers: [],
    reads_conversation: false,
    reads_agent_transcripts: false,
    run_ref: 'run-boundary-1',
    transport: 'stream-json',
    permission_mode: 'default',
    isolation: 'native',
    state: 'failed',
    reason,
    last_event_seq: 1,
    pep_provisioned: true,
    record_io: false,
    critical: false,
    created_at: '2026-11-18T10:00:00Z',
  }
}

describe('SessionFailure: SELinux boundary refusal vs namespace refusal', () => {
  const selinuxReason =
    'the session was not started because its network boundary could not be set up: session network boundary could not be established ("mount layer: cover /etc/ssh/ssh_config.d: permission denied"); SELinux enforcing policy refused the session boundary: inspect the audit log (sudo ausearch --input-logs -m AVC -ts recent) and verify the installed policy package matches this release (rpm -q olivares-selinux)'

  const namespaceReason =
    'the session was not started because its network boundary could not be set up: session network boundary could not be established ("user namespace denied"); enable unprivileged user/network namespaces and Landlock on the engine host'

  it('classifies SELinux boundary refusal distinctly and renders the SELinux remedy', () => {
    const run = failedRun(selinuxReason)
    expect(hostSELinuxBoundaryRefused(run)).toBe(true)
    expect(hostIsolationUnavailable(run)).toBe(false)
    expect(hostBoundaryBlocked(run)).toBe(true)
    expect(isResumableRun(run)).toBe(false)

    renderIntel(<SessionFailure run={run} />)
    const alert = screen.getByTestId('session-failure')
    expect(alert).toHaveTextContent(/SELinux audit log/)
    expect(alert).toHaveTextContent(/olivares-selinux/)
    expect(alert).not.toHaveTextContent(
      /allow unprivileged user and network namespaces and Landlock/,
    )
  })

  it('keeps the namespace and Landlock remedy for non-SELinux host isolation refusals', () => {
    const run = failedRun(namespaceReason)
    expect(hostSELinuxBoundaryRefused(run)).toBe(false)
    expect(hostIsolationUnavailable(run)).toBe(true)
    expect(hostBoundaryBlocked(run)).toBe(true)
    expect(isResumableRun(run)).toBe(false)

    renderIntel(<SessionFailure run={run} />)
    const alert = screen.getByTestId('session-failure')
    expect(alert).toHaveTextContent(
      /allow unprivileged user and network namespaces and Landlock/,
    )
    expect(alert).not.toHaveTextContent(/olivares-selinux/)
  })
})
