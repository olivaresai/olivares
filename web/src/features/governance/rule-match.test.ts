// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { describe, expect, it } from 'vitest'
import { permissionsMatched, requestsMatched, whoItStops } from './rule-match'
import type { ApprovalDTO } from './types'

const KNOWN = [
  'agent:read',
  'agent:write',
  'governance:policy:admin',
  'governance:policy:read',
  'sessions:run:write',
  'sessions:stop:write',
]

describe('what a deny rule matches', () => {
  it('takes the exact permission, and only that one', () => {
    expect(
      permissionsMatched(
        { deny: true, permission: 'governance:policy:admin' },
        KNOWN,
      ),
    ).toEqual(['governance:policy:admin'])
  })

  it('reads the verb as the last part and the resource as the one before, both at once', () => {
    expect(permissionsMatched({ deny: true, verb: 'read' }, KNOWN)).toEqual([
      'agent:read',
      'governance:policy:read',
    ])
    expect(
      permissionsMatched({ deny: true, resource: 'policy' }, KNOWN),
    ).toEqual(['governance:policy:admin', 'governance:policy:read'])
    expect(
      permissionsMatched(
        { deny: true, resource: 'agent', verb: 'read' },
        KNOWN,
      ),
    ).toEqual(['agent:read'])
  })

  it('takes the permissions split off the one it names, as the engine does', () => {
    expect(
      permissionsMatched(
        { deny: true, permission: 'sessions:run:write' },
        KNOWN,
      ),
    ).toEqual(['sessions:run:write', 'sessions:stop:write'])
  })

  it('matches nothing where the name is not one this server has', () => {
    expect(
      permissionsMatched({ deny: true, permission: 'agent:wirte' }, KNOWN),
    ).toEqual([])
  })

  it('says whom it stops', () => {
    expect(whoItStops({ deny: true })).toBe('everyone')
    expect(whoItStops({ deny: true, principal_kind: 'user' })).toBe('people')
    expect(whoItStops({ deny: true, min_aal: 2 })).toBe('below')
    expect(whoItStops({ deny: true, principal_kind: 'user', min_aal: 2 })).toBe(
      'peopleBelow',
    )
    // A token is always below any minimum sign-in.
    expect(
      whoItStops({ deny: true, principal_kind: 'token', min_aal: 2 }),
    ).toBe('tokens')
  })
})

describe('what an approval rule matches', () => {
  const request = (over: Partial<ApprovalDTO>): ApprovalDTO => ({
    id: 'a',
    status: 'pending',
    required_approvals: 1,
    approve_count: 0,
    reject_count: 0,
    escalated: false,
    ...over,
  })
  const requests = [
    request({
      id: 'deploy',
      action: 'deploy.apply',
      subject_kind: 'deployment',
    }),
    request({ id: 'push', action: 'gitpublish.push', change_class: 'code' }),
  ]
  const ids = (spec: Parameters<typeof requestsMatched>[0]) =>
    requestsMatched(spec, requests).map((r) => r.id)

  it('matches any request where it names nothing', () => {
    expect(ids({})).toEqual(['deploy', 'push'])
  })

  it('needs every part it names to be equal', () => {
    expect(ids({ match: { action: 'deploy.apply' } })).toEqual(['deploy'])
    expect(
      ids({ match: { action: 'deploy.apply', subject_kind: 'agent' } }),
    ).toEqual([])
  })

  it('keeps a stored class of change as a condition', () => {
    expect(ids({ match: { change_class: 'code' } as never })).toEqual(['push'])
  })
})
