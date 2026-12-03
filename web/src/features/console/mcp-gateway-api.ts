// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { ApiError } from '@/lib/api/errors'
import type { components } from '@/lib/api/openapi.gen'

/** The MCP gateway as the engine answers it: the servers sessions use, who each reaches,
 * its last test and the tools it may run. */
export type MCPGatewaySnapshot = components['schemas']['MCPGatewaySnapshot']

/** One managed MCP server. `reach` everyone: the server reaches every session; absent: only
 * its targets. `reach_from_upgrade` is read-only. `proposed_allow` are the tested tools the
 * server's own hints call read-only: a proposal to pre-select, never a grant. */
export type MCPServer = components['schemas']['MCPGatewayServer']

/** What an enabled server lets sessions do with one tested tool. */
export type MCPToolPolicy = components['schemas']['MCPGatewayToolPolicy']

/** Who a server reaches: one node of the assignment tree, or a person. */
export type MCPTarget = NonNullable<MCPServer['targets']>[number]

/** A target kind the write accepts, and the edition a refused one needs. */
export type MCPTargetKind = NonNullable<
  MCPGatewaySnapshot['target_kinds']
>[number]

/** Why an unreachable test failed, when the engine can tell. */
export type MCPProbeReason = NonNullable<MCPServer['probe']['reason']>

/** What an enabled server lets sessions do with each tested tool. */
export function toolTrust(row: MCPServer): {
  allow: string[]
  ask: string[]
  deny: string[]
} {
  const out = {
    allow: [] as string[],
    ask: [] as string[],
    deny: [] as string[],
  }
  for (const tool of row.probe.tools ?? []) {
    const policy = row.allowed_tools?.find((p) => p.name === tool.name)
    if (!policy) out.deny.push(tool.name)
    else if (policy.destructive) out.ask.push(tool.name)
    else out.allow.push(tool.name)
  }
  return out
}

/** A 409 that is not a stale version (code "conflict"), such as a held server name or an
 * operator-file roster. A retry cannot fix it, so the engine's own sentence is shown. */
export function isRefusedConflict(err: unknown): err is ApiError {
  return (
    err instanceof ApiError &&
    err.status === 409 &&
    err.code !== 'conflict' &&
    err.message !== ''
  )
}

/** What a failed write of the gateway says above its list, or null where the failure is not
 * one the list explains itself. A stale version (any other 409) also asks for a new read. */
export function gatewayWriteFailure(
  err: unknown,
  words: { conflict: string; invalid: string },
): { message: string; read: boolean } | null {
  if (isRefusedConflict(err)) return { message: err.message, read: false }
  if (err instanceof ApiError && err.status === 409)
    return { message: words.conflict, read: true }
  if (err instanceof ApiError && err.code === 'mcp_gateway_invalid')
    return { message: words.invalid, read: false }
  return null
}

export const mcpGatewayKeys = {
  scope: (tenant: string | null, epoch: number) =>
    ['console', 'mcp-gateway', tenant, epoch] as const,
}

/** A command's program, shown where a server runs and its default name: the
 * first token of the command line (the engine keeps a command as one string),
 * then its last path segment; '' when that token has `:`, `?`, `=` or `@`.
 * Never an argument, never a fragment of a string that may hold a token. */
export function programName(command: string): string {
  const token = command.trim().split(/\s+/)[0] ?? ''
  if (/[:?=@]/.test(token)) return ''
  return token.split('/').pop() ?? ''
}

/** The host of an endpoint, for messages and the default name; '' when it does not parse. */
export function hostOf(endpoint: string): string {
  try {
    return new URL(endpoint).host
  } catch {
    return ''
  }
}

export function mcpHTTPSURL(value: string): boolean {
  try {
    const url = new URL(value)
    return (
      url.protocol === 'https:' &&
      !!url.hostname &&
      !url.username &&
      !url.password &&
      !url.search &&
      !url.hash &&
      value.trim() === value &&
      value.length <= 2048
    )
  } catch {
    return false
  }
}
/** The engine's egress host form (core/auth mcpEgressHost): a lowercase public host,
 * with a port only when it is not 443. The engine also refuses reserved IP literals. */
export function mcpEgressHost(value: string): boolean {
  try {
    const url = new URL(`https://${value}`)
    return (
      url.host === value &&
      url.pathname === '/' &&
      !url.username &&
      !url.password &&
      !value.includes('*') &&
      !value.includes('%') &&
      !url.hostname.endsWith('.') &&
      url.hostname !== 'localhost' &&
      !url.hostname.endsWith('.localhost')
    )
  } catch {
    return false
  }
}
export function mcpPublicJWKS(value: string): Record<string, unknown> | null {
  try {
    const obj = JSON.parse(value) as {
      keys?: Record<string, unknown>[]
    } & Record<string, unknown>
    const allowed = new Set([
      'kty',
      'crv',
      'x',
      'y',
      'n',
      'e',
      'kid',
      'use',
      'alg',
      'key_ops',
      'x5c',
      'x5t',
      'x5t#S256',
    ])
    if (
      Object.keys(obj).length !== 1 ||
      !Array.isArray(obj.keys) ||
      obj.keys.length === 0 ||
      obj.keys.length > 16 ||
      value.length > 32768
    )
      return null
    if (
      obj.keys.some(
        (k) =>
          !k ||
          typeof k !== 'object' ||
          !['OKP', 'EC', 'RSA'].includes(String(k.kty)) ||
          Object.keys(k).some((name) => !allowed.has(name)),
      )
    )
      return null
    return obj
  } catch {
    return null
  }
}
