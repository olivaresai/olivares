// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { http, type RequestOptions } from '@/lib/api/client'
import type { components } from '@/lib/api/openapi.gen'

/** The host the engine runs on, with its last 24 hours: `GET /v1/system/host`. */
export type HostStatus = components['schemas']['HostStatus']

/** One component of the engine's public status (`GET /status`, no sign-in). A state this
 * build cannot name arrives as a plain string and reads as a warning. */
export type ComponentStatus =
  'operational' | 'not_configured' | 'degraded' | 'outage' | (string & {})

export interface ComponentStatusDTO {
  name: string
  /** The engine's own words for what is wrong, where it has any. */
  reason?: string
  status: ComponentStatus
  /** Set on what the server watches (the agents, the MCP servers), and not on its own parts. */
  open_incidents?: number
}

/** A state that asks for attention: an optional part nobody set up does not. */
export const isFault = (c: ComponentStatusDTO) =>
  c.status !== 'operational' && c.status !== 'not_configured'

export interface PublicStatusResponse {
  /** The server's own: what it watches is only in `components`. */
  status: ComponentStatus
  components: ComponentStatusDTO[]
  timestamp: string
}

export const operationsApi = {
  /** The engine's public status: each component and its state. Needs no sign-in. */
  publicStatus: () => http.get<PublicStatusResponse>('/status'),
  /** A system administrator's read; a host that cannot be read (not Linux) answers 501. */
  host: (opts?: Pick<RequestOptions, 'signal'>) =>
    http.get<HostStatus>('/v1/system/host', opts),
}

export const operationsKeys = {
  /** Public and tenant-free: the same answer for everyone who can reach the engine. */
  publicStatus: () => ['publicStatus'] as const,
  host: (tenant: string | null) => ['operations', tenant, 'host'] as const,
}
