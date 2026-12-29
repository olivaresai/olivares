// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Who installed a tool, and its update by that installer: GET and POST
// /v1/m/agenttools/updates. The update is a job, read as an install's is (agentToolsApi.job).
import {
  http,
  type RequestOptions,
  type TenantRequestOptions,
} from '@/lib/api/client'
import type { paths } from '@/lib/api/openapi.gen'

const PATH = '/v1/m/agenttools/updates'
type Route = paths['/v1/m/agenttools/updates']
/** `version` is empty when the server cannot vouch for the program, so it never ran it to
 * ask. An update in place waits for the `live_sessions`, the running ones that use it. */
type ToolUpdate = Route['get']['responses'][200]['content']['application/json']
type UpdateJob = Route['post']['responses'][202]['content']['application/json']

export const toolUpdatesApi = {
  /** Asked when a person presses Update, never on arrival: the engine records the read and
   * asks the tool its version. */
  owner: (driver: string, signal?: AbortSignal) =>
    http.get<ToolUpdate>(PATH, { query: { driver }, signal }),
  /** Runs the installer's own update. The job belongs to the tenant that asked, and the same
   * `request_id` answers the same job. */
  start: (
    body: { driver: string; request_id: string },
    opts: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) => http.post<UpdateJob>(PATH, body, opts),
}
