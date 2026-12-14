// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// SESSION LAUNCH, ONE MODULE for both New session forms. The quick form names a tool, a
// folder and a permission choice; the advanced dialog names the profile and every field
// of the run. Either way this module resolves what the form did not choose (the profile,
// the folder record, the permission template), launches the session under the
// form's authority, as the signed-in user or as an agent, and sends its first message.
import type { RequestOptions, TenantRequestOptions } from '@/lib/api/client'
import { ApiError } from '@/lib/api/errors'
import {
  sentTurnsPartition,
  useSentTurns,
} from '@/features/sessions/sent-turns'
import { agentOpsApi } from '@/lib/api/sessions/api'
import { launchRunAsAgent } from './launch-agent-api'
import { stoppedAtStartReason } from '@/lib/api/sessions/launch-readiness'
import { sessionTurnBody } from './session-turn'
import type { SessionTool } from '@/lib/api/sessions/engine-tools'
import {
  DEFAULT_DLP_MODE,
  type CreateRunRequest,
  type RunDTO,
  type SecretEnvRef,
  type SourceItemDTO,
  type WorkspaceDTO,
} from '@/lib/api/sessions/types'

/** The authority a launch was confirmed under: its organization and the step-up
 * attempt (sign-in, credential, organization) with the form's own checks. It is checked
 * before the launch and at every dispatch after it, the first message's retries included. */
export interface LaunchAuthority {
  tenant: string | null
  signal: AbortSignal
  dispatchGuard: () => void
}

/** The permission choices of the quick form, the same for every tool (N1: the engine
 * applies each preset to every driver, and refuses with one sentence a launch a tool cannot
 * honour). "Edit files and run commands" (the default) is the engine's built-in template:
 * an allowlist under dontAsk, so the named tools run without asking and every other tool
 * is refused. The others are plain permission modes. Supervised is `ask`, Auto-accept edits
 * is `editsOnly`: the names are a view over the engine's modes (modules/sessions
 * permission_modes.go lists them and what each tool receives). */
export type PermissionChoice =
  'readOnly' | 'ask' | 'editsOnly' | 'editsAndCommands' | 'auto' | 'full'
/** The choices from the least to the most the agent may do, as the engine lists them. */
export const PERMISSION_CHOICES: readonly PermissionChoice[] = [
  'readOnly',
  'ask',
  'editsOnly',
  'editsAndCommands',
  'auto',
  'full',
]
/** The engine's name for each choice: what `olivares session start --permission` takes
 * and what the Settings table lists (settings/permission-modes.gen.json). */
export const PERMISSION_NAME: Record<PermissionChoice, string> = {
  readOnly: 'read-only',
  ask: 'supervised',
  editsOnly: 'auto-accept-edits',
  editsAndCommands: 'edits-and-commands',
  auto: 'auto',
  full: 'full',
}
/** Whether someone may choose a permission: Full and Auto let the tool act without a
 * person approving each call, so the engine refuses them to anyone who does not run
 * sessions as an administrator (modules/sessions needsRunAdministration). */
export const mayChoosePermission = (
  choice: PermissionChoice,
  mayRunAdmin: boolean,
): boolean => mayRunAdmin || (choice !== 'full' && choice !== 'auto')
/** Never `full`: Full is chosen on purpose, and the engine refuses it to anyone who is
 * not a run administrator. */
export const DEFAULT_PERMISSION: PermissionChoice = 'editsAndCommands'
/** The name of the session template catalog's copy of Edit files and run commands
 * (modules/sessions/templates.go seedBuiltins), which sessions started before
 * EDITS_AND_COMMANDS_REF name. */
export const EDITS_AND_COMMANDS_TEMPLATE = 'Edits and commands'
/** What a launch names in template_id for Edit files and run commands: the engine's own
 * rules (modules/sessions/permission_edits_and_commands.go EditsAndCommandsRef), applied
 * without the session template catalog, as `olivares session start` names them. */
export const EDITS_AND_COMMANDS_REF = PERMISSION_NAME.editsAndCommands
export const PERMISSION_MODE: Record<PermissionChoice, string> = {
  editsAndCommands: '',
  editsOnly: 'acceptEdits',
  readOnly: 'plan',
  ask: 'default',
  auto: 'auto',
  full: 'bypassPermissions',
}

/** What the quick form chose: the engine resolves the profile for the tool (its own
 * login, or a key from Providers) unless a profile was chosen, and a folder path is registered when it is new. */
export interface QuickLaunch {
  driver: SessionTool
  /** A folder path; '' names none. With no folder named or registered, the engine starts
   * the session in the person's own folder (My files), unless `newFolder` asks otherwise. */
  folder: string
  /** «A new folder for this session»: a new, empty folder of the session's own
   * (an internal design note (not shipped)), never the person's My files.*/
  newFolder?: boolean
  /** The registration already chosen by the caller. Used as is, without a path lookup
   * or registration; the engine refuses one that is no longer registered or active.
   * When present, no folder registration is needed. */
  workspace_ref?: string
  permission: PermissionChoice
  /** The enrolled remote node chosen by Run on. Absent runs on this engine. */
  runOn?: string
  /** A model the user chose. Absent means the engine resolves it: the key's saved
   * default, else the tool's own. */
  model?: string
  /** An effort level of that model. Absent leaves the model's own. */
  effort?: string
  fastMode?: boolean
  serviceTier?: string
  /** Vault secrets the session receives as environment variables, by name. */
  secretEnv?: SecretEnvRef[]
  /** Managed credentials the session may use, by name (the launch's
   * credentials field; the engine's broker carries each use). */
  credentials?: string[]
  /** The profile the person chose when the tool has several: it is the session's, and the
   * engine's rule for the default login is not asked. Absent means that rule. */
  profileRef?: string
  /** The person's role may not set an account up (no sessions:profile:write: a member, a
   * viewer, a person confined to a department). With no profile chosen, the session runs on
   * the profile the engine's launch decision names for them now (the preview, a read that
   * makes nothing): their own signed-in account, what an administrator prepared for them, or
   * a key of their own, on which the start makes their profile. When there is none, the
   * engine's own refusal says what they can do. */
  reusesProfile?: boolean
  /** A git worktree and branch of the session's own, made from the folder. Absent works in
   * the folder's current checkout. */
  worktree?: boolean
  /** With `worktree`: the commit id or local branch it starts at. Absent starts at the
   * folder's current commit. */
  worktreeFrom?: string
}

/** One launch from either form, with the first message ('' sends none). The quick form
 * passes its choices; the advanced dialog passes the run it built and, to launch as an
 * agent, that identity as `actor`. */
export type SessionLaunch = { message: string } & (
  { quick: QuickLaunch } | { run: CreateRunRequest; actor?: string }
)

/** Launches a session and sends its first message under `authority`. A launch whose
 * authority retires keeps its run and sends nothing under the next one. */
export async function launchSession(
  launch: SessionLaunch,
  authority: LaunchAuthority,
): Promise<RunDTO> {
  // The sign-in and organization this start belongs to, before anything is awaited.
  const partition = sentTurnsPartition()
  authority.dispatchGuard()
  const { model, ...run } =
    'quick' in launch ? await quickRun(launch.quick, authority) : launch.run
  // A start from an issue or pull request page reads the item first, so a page the
  // engine cannot read leaves no session behind; its title and body lead the message.
  let message = launch.message
  if (run.source_url) {
    const item = await agentOpsApi.sourceItem(
      run.workspace_ref,
      run.source_url,
      authority,
    )
    message = sourceItemMessage(item, launch.message)
  }
  const chosenModel = model?.trim()
  const body: CreateRunRequest = {
    ...run,
    // Only a name the person typed: the engine refuses one another session holds,
    // and titles a session it was not given a name for from its first message.
    name: run.name.trim(),
    // acceptance: no model chosen, so none is sent and the engine resolves it.
    ...(chosenModel ? { model: chosenModel } : {}),
  }
  const actor = 'actor' in launch ? (launch.actor ?? '') : ''
  authority.dispatchGuard()
  const created = actor
    ? await launchRunAsAgent(body, actor, authority.tenant, authority)
    : await agentOpsApi.createRun(body, authority)
  // The first message is retried while the child starts, and kept with the session
  // when the engine refuses it.
  if (created?.run_ref && !authority.signal.aborted)
    await sendFirstMessage(created, message, partition, authority)
  return created
}

/** The first message of a session started from an item: its title, its body, its page,
 * then whatever the person typed. */
function sourceItemMessage(item: SourceItemDTO, typed: string): string {
  return [item.title, item.body, item.url, typed]
    .map((part) => part.trim())
    .filter(Boolean)
    .join('\n\n')
}

/** A launch the gate holds for a second person's approval: the engine's 409
 * approval_required, read by its code, never by its sentence. */
export function needsApproval(err: unknown): boolean {
  return err instanceof ApiError && err.code === 'approval_required'
}

/** The engine's refusal of a session that would change a folder its launcher may only read
 * (403 `folder_read_only`, sessions workspace_api.go): the same session runs Read only. */
export function readsFolderOnly(err: unknown): boolean {
  return err instanceof ApiError && err.code === 'folder_read_only'
}

/** The quick form's run: the resolved profile, the folder record and the permission. */
async function quickRun(
  quick: QuickLaunch,
  authority: LaunchAuthority,
): Promise<CreateRunRequest> {
  const profileRef = quick.profileRef ?? (await quickProfile(quick, authority))
  // No profile yet (a key of the person's own the decision named): the start names the tool,
  // and the engine's same decision makes the profile, or refuses with its own answer.
  const profile = profileRef
    ? { provider_profile_ref: profileRef }
    : { driver: quick.driver }
  const folder = quick.folder.trim()
  const workspaceRef =
    quick.workspace_ref ??
    (folder ? (await ensureFolder(folder, authority)).workspace_ref : '')
  const template_id =
    quick.permission === 'editsAndCommands' ? EDITS_AND_COMMANDS_REF : undefined
  return {
    name: '',
    transport: 'stream-json',
    permission_mode: PERMISSION_MODE[quick.permission],
    effort: quick.effort ?? '',
    ...(quick.fastMode !== undefined ? { fast_mode: quick.fastMode } : {}),
    ...(quick.serviceTier ? { service_tier: quick.serviceTier } : {}),
    ...(quick.model ? { model: quick.model } : {}),
    workspace_ref: workspaceRef,
    ...(quick.newFolder && !workspaceRef ? { new_folder: true } : {}),
    ...(quick.runOn ? { run_on: quick.runOn } : {}),
    isolation: 'native',
    env_allow: [],
    ...profile,
    ...(template_id ? { template_id } : {}),
    ...(quick.secretEnv?.length ? { secret_env: quick.secretEnv } : {}),
    ...(quick.credentials?.length ? { credentials: quick.credentials } : {}),
    ...(quick.worktree
      ? {
          worktree: true,
          ...(quick.worktreeFrom ? { worktree_from: quick.worktreeFrom } : {}),
        }
      : {}),
  }
}

/** The profile of a quick launch that names none, as the engine's one launch decision
 * answers it for this person: the resolve, which may set the profile up, for a person who may
 * set accounts up; the preview, a read that makes nothing, for anyone else (reusesProfile).
 * Each answer is the engine's own, refusal included: nothing here falls back from one to the
 * other, so what the form says is what the engine decided. */
async function quickProfile(
  quick: QuickLaunch,
  authority: LaunchAuthority,
): Promise<string> {
  if (quick.reusesProfile) return startableProfile(quick.driver, authority)
  return (await agentOpsApi.resolveProfile(quick.driver, authority)).profile
    .profile_ref
}

/** The profile the engine's decision names for a person who may not set accounts up, or ''
 * when it names a key of theirs with no profile on it yet: the start then names no profile,
 * and the engine makes it there. A refusal is the engine's own, said as it is. */
async function startableProfile(
  driver: SessionTool,
  authority: LaunchAuthority,
): Promise<string> {
  const preview = await agentOpsApi.previewProfile(driver, {
    tenant: authority.tenant,
    signal: authority.signal,
  })
  return preview.profile?.profile_ref ?? ''
}

/** The registered folder for a path, created when it is new. */
export async function ensureFolder(
  path: string,
  authority: LaunchAuthority,
): Promise<WorkspaceDTO> {
  const list = await agentOpsApi.listWorkspaces(
    { root_path: path, state: 'active', limit: 1 },
    { tenant: authority.tenant, signal: authority.signal },
  )
  const found = list.items.find(
    (w) => w.root_path === path && w.state === 'active',
  )
  if (found) return found
  const name = path.split('/').filter(Boolean).pop() || path
  return agentOpsApi.createWorkspace(
    {
      name,
      root_path: path,
      mount_mode: 'rw',
      container_target: '',
      allow_subpaths: [],
      max_read_bytes: 0,
      dlp_mode: DEFAULT_DLP_MODE,
    },
    authority,
  )
}

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms))

/** Sends a new session's first message and keeps it with the session. `partition` is
 * sentTurnsPartition() taken when the start began. The launch's authority guard travels
 * to every input dispatch, including retries. A launch that waits (for an approval, or
 * for its worktree's setup) puts the message in the session's queue on the server, which
 * sends it once the session runs and shows it meanwhile, so the form opens the session
 * at once and nothing depends on this page staying open. */
async function sendFirstMessage(
  run: RunDTO,
  message: string,
  partition: string,
  options: TenantRequestOptions &
    Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
): Promise<void> {
  const prompt = message.trim()
  if (!prompt) return
  const { note } = useSentTurns.getState()
  // POST /runs answered waiting_approval or pending: no child takes input yet. The
  // engine's queue keeps the message (it survives a reload and shows on every device);
  // a queue that refused it is said with the message, as a refused send is.
  if (run.state === 'waiting_approval' || run.state === 'pending') {
    try {
      await agentOpsApi.queueAdd(run.run_ref, prompt, options)
    } catch (err) {
      options.signal?.throwIfAborted()
      options.dispatchGuard?.()
      note(partition, run.run_ref, {
        text: prompt,
        refused: err instanceof Error ? err.message : String(err),
      })
    }
    return
  }
  try {
    await sendFirstPrompt(run, prompt, options)
    options.signal?.throwIfAborted()
    options.dispatchGuard?.()
    note(partition, run.run_ref, { text: prompt })
  } catch (err) {
    // Retirement is not a refused turn and must not resume a superseded launch.
    options.signal?.throwIfAborted()
    options.dispatchGuard?.()
    // A tool that stopped as it started did not start: the form says why.
    if (stoppedAtStartReason(err) !== null) throw err
    // The session runs and its first message did not reach it (acceptance: a refused key,
    // "auth_required"). The session opens with the message and the engine's reason,
    // instead of a form saying it did not start while it runs on.
    note(partition, run.run_ref, {
      text: prompt,
      refused: err instanceof Error ? err.message : String(err),
    })
  }
}

/** The child takes a moment to start; its first turn is retried briefly. */
async function sendFirstPrompt(
  run: RunDTO,
  prompt: string,
  options: TenantRequestOptions &
    Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
) {
  const body = sessionTurnBody(run, prompt)
  let lastError: unknown
  for (let i = 0; i < 20; i++) {
    options.signal?.throwIfAborted()
    options.dispatchGuard?.()
    try {
      if ('text' in body)
        await agentOpsApi.inputText(run.run_ref, body.text, undefined, options)
      else await agentOpsApi.input(run.run_ref, body.line, undefined, options)
      return
    } catch (err) {
      options.signal?.throwIfAborted()
      options.dispatchGuard?.()
      lastError = err
      await sleep(750)
    }
  }
  throw lastError
}
