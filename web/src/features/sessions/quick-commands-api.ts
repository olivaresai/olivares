// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE PROMPTS PEOPLE SAVE UNDER A NAME, to put in a message later: a person's own, which
// nobody else reads, and those of a registered folder, which its people share. A saved prompt
// starts nothing: choosing one only writes it in the message.
import {
  http,
  type RequestOptions,
  type TenantRequestOptions,
} from '@/lib/api/client'
import type { paths } from '@/lib/api/openapi.gen'
import { agentOpsKeys } from '@/lib/api/sessions/api'

type QuickCommands =
  paths['/v1/m/sessions/quick-commands']['get']['responses'][200]['content']['application/json']
/** One saved prompt. `version` changes with every change; naming it refuses one made on top
 * of someone else's. */
export type QuickCommand = QuickCommands['items'][number]

/** What the engine keeps of one: longer is refused. */
export const QUICK_COMMAND_NAME_MAX = 200
export const QUICK_COMMAND_PROMPT_BYTES = 16 * 1024

const OWN = '/v1/m/sessions/quick-commands'
const FOLDERS = '/v1/m/sessions/workspaces'
const enc = encodeURIComponent

/** `folder` is the registered folder whose library it is; absent, the person's own. */
export const quickCommandsApi = {
  list: (
    folder: string | undefined,
    request: Pick<RequestOptions, 'tenant' | 'signal'>,
  ) =>
    folder === undefined
      ? http.get<QuickCommands>(OWN, request)
      : http.get<QuickCommands>(
          `${FOLDERS}/${enc(folder)}/quick-commands`,
          request,
        ),
  create: (
    folder: string | undefined,
    body: Pick<QuickCommand, 'name' | 'prompt'>,
    request: TenantRequestOptions,
  ) =>
    folder === undefined
      ? http.post<QuickCommand>(OWN, body, request)
      : http.post<QuickCommand>(
          `${FOLDERS}/${enc(folder)}/quick-commands`,
          body,
          request,
        ),
  update: (
    folder: string | undefined,
    id: string,
    body: Pick<QuickCommand, 'name' | 'prompt' | 'version'>,
    request: TenantRequestOptions,
  ) =>
    folder === undefined
      ? http.patch<QuickCommand>(`${OWN}/${enc(id)}`, body, request)
      : http.patch<QuickCommand>(
          `${FOLDERS}/${enc(folder)}/quick-commands/${enc(id)}`,
          body,
          request,
        ),
  remove: (
    folder: string | undefined,
    id: string,
    request: TenantRequestOptions,
  ) =>
    folder === undefined
      ? http.delete<void>(`${OWN}/${enc(id)}`, undefined, request)
      : http.delete<void>(
          `${FOLDERS}/${enc(folder)}/quick-commands/${enc(id)}`,
          undefined,
          request,
        ),
}

/** Under the authority boundary, which clears them with the person who read them. With no
 * `folder`, both libraries. */
export const quickCommandsKey = (
  tenant: string | null,
  epoch: number,
  folder?: string | null,
) => [
  ...agentOpsKeys.boundaryScope(tenant, epoch),
  'quick-commands',
  ...(folder === undefined ? [] : [folder]),
]
