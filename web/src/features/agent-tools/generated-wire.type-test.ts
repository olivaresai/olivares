// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Compile-only: `tsc -b` runs this file and nothing executes it. It pins the AI tools
// types the console reads to the GENERATED contract (openapi.gen.ts), so a field the
// engine renames or drops fails `pnpm --dir web run typecheck` here and not as an empty
// panel. Every assertion is exact equality, and the routes that share an answer are
// compared with each other: the type is read off one route, the others must still agree.
import type { paths } from '@/lib/api/openapi.gen'
import type {
  agentToolsApi,
  ModelServerStatus as Server,
  OllamaPull,
  OllamaStatus,
  ProviderLimit,
  ProviderSnapshot,
  ToolJob,
  ToolVersionPin,
} from './api'

type Equal<A, B> =
  (<T>() => T extends A ? 1 : 2) extends <T>() => T extends B ? 1 : 2
    ? true
    : false
type Assert<T extends true> = T

// The JSON body of an operation's 200 (or 202) answer.
type Ok<Op extends { responses: { 200: { content: object } } }> =
  Op['responses'][200]['content'] extends { 'application/json': infer B }
    ? B
    : never
type Accepted<Op extends { responses: { 202: { content: object } } }> =
  Op['responses'][202]['content'] extends { 'application/json': infer B }
    ? B
    : never

type Root = '/v1/m/agenttools'
type Ollama = paths[`${Root}/ollama`]
type OllamaStart = paths[`${Root}/ollama/start`]
type OllamaStop = paths[`${Root}/ollama/stop`]
type OllamaModels = paths[`${Root}/ollama/models`]
type Pulls = paths[`${Root}/ollama/pulls`]
type Pull = paths[`${Root}/ollama/pulls/{id}`]

// The Ollama panel: read, start, stop and remove a model answer one status.
export type OllamaGet = Assert<Equal<OllamaStatus, Ok<Ollama['get']>>>
export type OllamaStarts = Assert<
  Equal<OllamaStatus, Accepted<OllamaStart['post']>>
>
export type OllamaStops = Assert<Equal<OllamaStatus, Ok<OllamaStop['post']>>>
export type OllamaRemoves = Assert<
  Equal<OllamaStatus, Ok<OllamaModels['delete']>>
>
type OllamaKeys =
  | 'installed'
  | 'state'
  | 'message'
  | 'endpoint'
  | 'models'
  | 'model_sizes'
  | 'models_error'
  | 'runtime'
export type OllamaFields = Assert<Equal<keyof OllamaStatus, OllamaKeys>>

// A model download: start, read and cancel answer one progress.
export type PullStarts = Assert<Equal<OllamaPull, Accepted<Pulls['post']>>>
export type PullReads = Assert<Equal<OllamaPull, Ok<Pull['get']>>>
export type PullCancels = Assert<Equal<OllamaPull, Ok<Pull['delete']>>>
type PullKeys =
  'id' | 'model' | 'state' | 'status' | 'completed' | 'total' | 'error'
export type PullFields = Assert<Equal<keyof OllamaPull, PullKeys>>

// The tool version pins and the tool instances a person has signed in to.
export type PinFields = Assert<
  Equal<
    keyof ToolVersionPin,
    'driver' | 'version' | 'workspace_ref' | 'agent_ref' | 'organization'
  >
>
type SnapshotKeys =
  | 'instance'
  | 'driver'
  | 'default'
  | 'config_dir'
  | 'state'
  | 'installed'
  | 'version'
  | 'auth_method'
  | 'plan'
  | 'email'
  | 'limits'
  | 'models'
  | 'notes'
  | 'next_command'
  | 'checked_at'
  | 'source'
  | 'stale'
  | 'error'
export type SnapshotFields = Assert<Equal<keyof ProviderSnapshot, SnapshotKeys>>
// The pins and providers calls read the generated body, wrapper included: a field the
// engine renames in it (`refreshing`) fails here, not in the panel that polls on it.
type Pins = paths[`${Root}/pins`]
type Providers = paths[`${Root}/providers`]
type Answer<F extends (...args: never[]) => Promise<unknown>> = Awaited<
  ReturnType<F>
>
export type PinsCall = Assert<
  Equal<Answer<typeof agentToolsApi.pins>, Ok<Pins['get']>>
>
export type ProvidersCall = Assert<
  Equal<Answer<typeof agentToolsApi.providers>, Ok<Providers['get']>>
>
export type ProvidersBodyFields = Assert<
  Equal<keyof Ok<Providers['get']>, 'providers' | 'refreshing'>
>
export type LimitFields = Assert<
  Equal<keyof ProviderLimit, 'label' | 'percent' | 'resets_at' | 'severity'>
>

// KNOWN DIVERGENCES, pinned and not hidden. Each line is green while the type and the
// generated body differ and turns RED ("Unused '@ts-expect-error' directive") the day
// they agree: convert the type, delete the directive and its web/dto-census-baseline.txt
// entry in the same change.
// - ToolJob lacks `created_at`, `updated_at` and `plan_digest`, which the body requires.
// - ModelServerStatus types `kind` as a string; the body closes it to llama-cpp | vllm.
type Job = paths[`${Root}/jobs/{id}`]
type Srv = paths[`${Root}/model-servers/{kind}/start`]
// @ts-expect-error ToolJob still diverges from the generated job body
export type JobDiverges = Assert<Equal<ToolJob, Ok<Job['get']>>>
// @ts-expect-error ModelServerStatus.kind is still an open string
export type SrvDiverges = Assert<Equal<Server, Accepted<Srv['post']>>>
