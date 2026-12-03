// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Compile-only: `tsc -b` runs this file and nothing executes it. It pins the session,
// run and folder types the console reads to the GENERATED contract (openapi.gen.ts),
// so a field the engine renames or drops fails `pnpm --dir web run typecheck` here, in
// the type, and not as an empty cell in a person's console.
//
// Two things fail it:
//  - a type here that is written by hand again and differs from the generated body of
//    the route it answers (every assertion below is exact equality, not assignability);
//  - a generated body that changes: the key lists name every field the console reads,
//    so renaming `can_steer` in the queue route of openapi.gen.ts stops compiling.
//
// The routes that share one answer are compared with each other as well: the type is
// derived from one route, and the others have to still say the same thing.
import type { paths } from '@/lib/api/openapi.gen'
import type { LivePinDTO } from '@/features/sessions/types'
import type {
  FolderCandidatesDTO,
  FolderCandidateDTO,
  FolderCandidateToolDTO,
  ProfileModelCatalogDTO,
  ProfileModelDTO,
  QueuedMessageDTO,
  QueueHold,
  RunCommandDTO,
  RunCheckpointsDTO,
  RunCommandsDTO,
  RunDTO,
  RunGitStatusDTO,
  RunMarkDTO,
  RunPinDTO,
  RunQueueDTO,
  RunRewindDTO,
  WorkspaceDTO,
} from '@/lib/api/sessions/types'

type Equal<A, B> =
  (<T>() => T extends A ? 1 : 2) extends <T>() => T extends B ? 1 : 2
    ? true
    : false
type Assert<T extends true> = T

// The 200 body of one operation of the generated contract.
type Ok<Op extends { responses: { 200: { content: object } } }> =
  Op['responses'][200]['content'] extends { 'application/json': infer B }
    ? B
    : never

type Pin = paths['/v1/m/sessions/runs/{ref}/pin']
type Done = paths['/v1/m/sessions/runs/{ref}/done']
type Snooze = paths['/v1/m/sessions/runs/{ref}/snooze']
type Unread = paths['/v1/m/sessions/runs/{ref}/unread']
type Queue = paths['/v1/m/sessions/runs/{ref}/queue']
type QueueOne = paths['/v1/m/sessions/runs/{ref}/queue/{id}']
type Run = paths['/v1/m/sessions/runs/{ref}']
type Ws = paths['/v1/m/sessions/workspaces/{ref}']
type Cp = paths['/v1/m/sessions/runs/{ref}/checkpoints']
type Git = paths['/v1/m/sessions/runs/{ref}/git']
type LivePin = paths['/v1/m/sessions/live/by-id/{live_ref}/pin']

// POST and DELETE .../pin answer the same body.
export type RunPinPost = Assert<Equal<RunPinDTO, Ok<Pin['post']>>>
export type RunPinDelete = Assert<Equal<RunPinDTO, Ok<Pin['delete']>>>
export type RunPinFields = Assert<
  Equal<keyof RunPinDTO, 'run_ref' | 'pinned' | 'pinned_at'>
>

// done, snooze and unread, set and cleared, answer the marks of the signed-in person.
export type RunMarkDonePost = Assert<Equal<RunMarkDTO, Ok<Done['post']>>>
export type RunMarkDoneDelete = Assert<Equal<RunMarkDTO, Ok<Done['delete']>>>
export type RunMarkSnoozePost = Assert<Equal<RunMarkDTO, Ok<Snooze['post']>>>
export type RunMarkSnoozeDelete = Assert<
  Equal<RunMarkDTO, Ok<Snooze['delete']>>
>
export type RunMarkUnreadPost = Assert<Equal<RunMarkDTO, Ok<Unread['post']>>>
export type RunMarkUnreadDelete = Assert<
  Equal<RunMarkDTO, Ok<Unread['delete']>>
>
export type RunMarkFields = Assert<
  Equal<keyof RunMarkDTO, 'run_ref' | 'snoozed_until' | 'done' | 'unread'>
>

// The queue: read, replace, add one, edit one, drop one.
export type RunQueueFields = Assert<
  Equal<
    keyof RunQueueDTO,
    | 'run_ref'
    | 'items'
    | 'hold'
    | 'can_steer'
    | 'can_interrupt_and_send'
    | 'error'
  >
>
export type RunQueuePut = Assert<Equal<RunQueueDTO, Ok<Queue['put']>>>
export type RunQueueDeleteOne = Assert<
  Equal<RunQueueDTO, Ok<QueueOne['delete']>>
>
export type QueuedMessageIsTheQueueItem = Assert<
  Equal<QueuedMessageDTO, RunQueueDTO['items'][number]>
>
export type QueuedMessagePatch = Assert<
  Equal<QueuedMessageDTO, Ok<QueueOne['patch']>>
>
export type QueuedMessageFields = Assert<
  Equal<
    keyof QueuedMessageDTO,
    'id' | 'text' | 'attachments' | 'queued_by' | 'queued_at'
  >
>
export type QueueHoldWords = Assert<
  Equal<QueueHold, 'turn' | 'approval' | 'starting' | 'limit' | 'stopped'>
>

// What the session's tool offers, and what a rewind put back.
export type RunCommandsFields = Assert<
  Equal<keyof RunCommandsDTO, 'tool' | 'reported' | 'stale' | 'commands'>
>
export type RunCommandFields = Assert<
  Equal<
    keyof RunCommandDTO,
    'name' | 'description' | 'argument_hint' | 'insert_text' | 'source' | 'kind'
  >
>
export type RunRewindFields = Assert<
  Equal<keyof RunRewindDTO, 'seq' | 'to' | 'files'>
>

// The model catalog of one profile.
type CatalogKeys =
  | 'profile_ref'
  | 'driver'
  | 'state'
  | 'models'
  | 'default_model'
  | 'profile_default_model'
  | 'profile_default_effort'
  | 'free_text'
  | 'message'
  | 'checked_at'
  | 'refresh_interval_seconds'
export type ProfileModelCatalogFields = Assert<
  Equal<keyof ProfileModelCatalogDTO, CatalogKeys>
>
export type ProfileModelIsTheCatalogRow = Assert<
  Equal<ProfileModelDTO, ProfileModelCatalogDTO['models'][number]>
>

// The folders a tool already worked in.
type FolderKeys =
  'path' | 'tool' | 'last_used' | 'conversations' | 'preselected' | 'skip'
export type FolderCandidatesFields = Assert<
  Equal<keyof FolderCandidatesDTO, 'tools' | 'folders'>
>
export type FolderCandidateFields = Assert<
  Equal<keyof FolderCandidateDTO, FolderKeys>
>
export type FolderCandidateToolFields = Assert<
  Equal<keyof FolderCandidateToolDTO, 'tool' | 'name' | 'readable'>
>

// The pin of an observed session (no run) answers like a run's.
export type LivePinPost = Assert<Equal<LivePinDTO, Ok<LivePin['post']>>>
export type LivePinDelete = Assert<Equal<LivePinDTO, Ok<LivePin['delete']>>>
export type LivePinFields = Assert<
  Equal<keyof LivePinDTO, 'live_ref' | 'pinned' | 'pinned_at'>
>

// KNOWN DIVERGENCES, pinned and not hidden. These types are still written by hand
// because the generated body of their route does not say what the console reads
// (measured on the generated file): the run body documents about a dozen fields and the
// console reads eighty more (`cost_micro_usd`, `title`, `workspace_ref`, ...); the workspace
// body lacks `name`, `root_path`, `mount_mode`, `state` and the rest; the checkpoint and
// git bodies carry fields the console type lacks. Each line below is green while the two
// differ and turns RED ("Unused '@ts-expect-error' directive") the day the generated body
// and the type agree: convert the type to the generated one, delete the directive and the
// type's entry in web/dto-census-baseline.txt in the same change.
// RunDTO is the generated run body (lib/api/sessions/types.ts derives it from this route).
export type RunIsTheGeneratedBody = Assert<Equal<RunDTO, Ok<Run['get']>>>
// @ts-expect-error WorkspaceDTO still diverges from the generated workspace body
export type WorkspaceDiverges = Assert<Equal<WorkspaceDTO, Ok<Ws['get']>>>
// @ts-expect-error RunCheckpointsDTO still diverges from the generated body
export type CheckpointsDiverge = Assert<Equal<RunCheckpointsDTO, Ok<Cp['get']>>>
export type GitStatusDiverges = Assert<Equal<RunGitStatusDTO, Ok<Git['get']>>>
