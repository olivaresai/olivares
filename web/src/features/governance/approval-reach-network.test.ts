// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
// @vitest-environment jsdom
//
// dev row 7.5a: a request's reach says «Network: this server's network» for a session
// whose launch nothing holds to a list of hosts, and nothing of the kind for one that is.
import { describe, expect, it } from 'vitest'
import i18n from '@/lib/i18n'
import { withEveryLanguage } from '@/test/languages'
import './i18n'
import { approvalReaches } from './approval-preview'
import type { ApprovalDTO } from './types'

const approval = { id: 'apr_1', subject_kind: 'claude.tool' } as ApprovalDTO
const reaches = {
  folders: [{ path: '/srv/payments-api', access: 'write' as const }],
  hosts: [],
}

withEveryLanguage()

describe('the reach of a request names the network of its session', () => {
  it("says this server's network where the session has it", () => {
    const reach = approvalReaches(
      approval,
      { ...reaches, network: 'server' },
      i18n.getFixedT('en', 'governance'),
    )
    expect(reach).toContainEqual({ text: "Network: this server's network" })
  })

  it('says nothing of it for a session held to its hosts, or when the engine cannot say', () => {
    for (const network of ['limited', undefined] as const) {
      const reach = approvalReaches(
        approval,
        { ...reaches, network },
        i18n.getFixedT('en', 'governance'),
      )
      expect(reach.map((r) => ('text' in r ? r.text : r.path))).toEqual([
        '/srv/payments-api',
      ])
    }
  })

  it('is said in the console language', () => {
    const reach = approvalReaches(
      approval,
      { ...reaches, network: 'server' },
      i18n.getFixedT('es', 'governance'),
    )
    expect(reach).toContainEqual({ text: 'Red: la red de este servidor' })
  })
})
