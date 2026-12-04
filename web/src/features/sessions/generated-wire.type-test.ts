// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Compile-only: `tsc -b` runs this file and nothing executes it. It pins the conversation
// import's candidate row to the GENERATED contract (openapi.gen.ts), so a field the engine
// renames or drops fails `pnpm --dir web run typecheck` and not as a blank row in the import list.
import type { paths } from '@/lib/api/openapi.gen'
import type { Candidate } from './import-conversations'

type Equal<A, B> =
  (<T>() => T extends A ? 1 : 2) extends <T>() => T extends B ? 1 : 2
    ? true
    : false
type Assert<T extends true> = T

type Route = paths['/v1/m/sessions/conversation-candidates']
type Body = Route['get']['responses'][200]['content']['application/json']

export type CandidateIsTheBodyRow = Assert<
  Equal<Candidate, Body['items'][number]>
>
export type CandidateFields = Assert<
  Equal<
    keyof Candidate,
    'provider_profile_ref' | 'conversation_id' | 'folder' | 'title' | 'modified'
  >
>
