// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Compile-only: `tsc -b` runs this file and nothing executes it. It pins the tool sign-in
// types the console reads to the generated OpenAPI contract (openapi.gen.ts), so a field the
// engine renames or drops fails `pnpm --dir web run typecheck` here instead of at runtime.
import type { paths } from '@/lib/api/openapi.gen'
import type {
  ownSignInApi,
  SignInFlow,
  SignInMethod,
  SignInStatus,
  SignInTool,
  signInApi,
  ToolKey,
} from './api'

type Equal<A, B> =
  (<T>() => T extends A ? 1 : 2) extends <T>() => T extends B ? 1 : 2
    ? true
    : false
type Assert<T extends true> = T

type Ok<Op extends { responses: { 200: { content: object } } }> =
  Op['responses'][200]['content'] extends { 'application/json': infer B }
    ? B
    : never
type Accepted<Op extends { responses: { 202: { content: object } } }> =
  Op['responses'][202]['content'] extends { 'application/json': infer B }
    ? B
    : never
type Answer<F extends (...args: never[]) => Promise<unknown>> = Awaited<
  ReturnType<F>
>

type OperatorSignIn = paths['/v1/m/agenttools/sign-in']
type OperatorSignInFlow = paths['/v1/m/agenttools/sign-in/{id}']
type OperatorSignInCode = paths['/v1/m/agenttools/sign-in/{id}/code']
type OwnSignIn = paths['/v1/m/sessions/provider-accounts/{ref}/sign-in']
type OwnSignInFlow =
  paths['/v1/m/sessions/provider-accounts/{ref}/sign-in/{id}']
type OwnSignInCode =
  paths['/v1/m/sessions/provider-accounts/{ref}/sign-in/{id}/code']

type OwnTransport = ReturnType<typeof ownSignInApi>

// Driver enum and subset.
export type SignInToolMatches = Assert<
  Equal<SignInTool, OperatorSignIn['get']['parameters']['query']['driver']>
>
export type ToolKeySubset = Assert<
  Equal<ToolKey, Extract<SignInTool, 'claude' | 'antigravity' | 'opencode'>>
>
// Every first-hour tool is a sign-in driver the engine publishes, so Extract drops none.
export type ToolKeyAllPublished = Assert<
  Equal<ToolKey, 'claude' | 'antigravity' | 'opencode'>
>

// Shared sign-in status, method and flow shapes across operator and personal routes.
export type StatusMatchesOperator = Assert<
  Equal<SignInStatus, Ok<OperatorSignIn['get']>>
>
export type StatusMatchesOwn = Assert<Equal<SignInStatus, Ok<OwnSignIn['get']>>>
export type MethodMatchesStatus = Assert<
  Equal<SignInMethod, NonNullable<SignInStatus['methods']>[number]>
>
export type FlowMatchesStatusPending = Assert<
  Equal<SignInFlow, NonNullable<SignInStatus['pending']>>
>
export type FlowMatchesOperatorStart = Assert<
  Equal<SignInFlow, Accepted<OperatorSignIn['post']>>
>
export type FlowMatchesOperatorGet = Assert<
  Equal<SignInFlow, Ok<OperatorSignInFlow['get']>>
>
export type FlowMatchesOperatorCode = Assert<
  Equal<SignInFlow, Accepted<OperatorSignInCode['post']>>
>
export type FlowMatchesOwnStart = Assert<
  Equal<SignInFlow, Accepted<OwnSignIn['post']>>
>
export type FlowMatchesOwnGet = Assert<
  Equal<SignInFlow, Ok<OwnSignInFlow['get']>>
>
export type FlowMatchesOwnCode = Assert<
  Equal<SignInFlow, Accepted<OwnSignInCode['post']>>
>

// Transport return types match the generated responses.
export type OperatorStatusCall = Assert<
  Equal<Answer<typeof signInApi.status>, Ok<OperatorSignIn['get']>>
>
export type OperatorStartCall = Assert<
  Equal<Answer<typeof signInApi.start>, Accepted<OperatorSignIn['post']>>
>
export type OperatorGetCall = Assert<
  Equal<Answer<typeof signInApi.get>, Ok<OperatorSignInFlow['get']>>
>
export type OperatorCodeCall = Assert<
  Equal<Answer<typeof signInApi.code>, Accepted<OperatorSignInCode['post']>>
>
export type OperatorCancelCall = Assert<
  Equal<Answer<typeof signInApi.cancel>, Ok<OperatorSignInFlow['delete']>>
>
export type OwnStatusCall = Assert<
  Equal<Answer<OwnTransport['status']>, Ok<OwnSignIn['get']>>
>
export type OwnStartCall = Assert<
  Equal<Answer<OwnTransport['start']>, Accepted<OwnSignIn['post']>>
>
export type OwnGetCall = Assert<
  Equal<Answer<OwnTransport['get']>, Ok<OwnSignInFlow['get']>>
>
export type OwnCodeCall = Assert<
  Equal<Answer<OwnTransport['code']>, Accepted<OwnSignInCode['post']>>
>
export type OwnCancelCall = Assert<
  Equal<Answer<OwnTransport['cancel']>, Ok<OwnSignInFlow['delete']>>
>
