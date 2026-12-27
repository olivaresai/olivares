// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { ReactNode } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { act, render, renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createTestQueryClient } from '@/test/intel'
import { PROXY_REFUSED, proxyRefusal } from '@/test/proxy-refusal'
import { ApiError } from '@/lib/api/errors'
import { createStepUpOwner, useStepUpStore } from '@/stores/step-up'
import { useTenantStore } from '@/stores/tenant'
import {
  reportEditionRefusal,
  usePrivilegedMutation,
} from './use-privileged-mutation'

// Capture toast calls without rendering the real sonner surface.
const toast = vi.hoisted(() => ({
  success: vi.fn(),
  error: vi.fn(),
  warning: vi.fn(),
  info: vi.fn(),
}))
vi.mock('@/components/ui/toaster', () => ({ toast }))

// Whoever reads the toast: the edition line's second sentence follows the license tab's gate.
const auth = vi.hoisted(() => ({ isSuperadmin: true }))
vi.mock('@/lib/auth/context', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/auth/context')>()),
  useAuth: () => ({ isSuperadmin: auth.isSuperadmin }),
}))

function makeWrapper(qc: QueryClient) {
  return ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={qc}>{children}</QueryClientProvider>
  )
}

describe('usePrivilegedMutation (confirm → mutate → invalidate → toast → done)', () => {
  beforeEach(() => {
    toast.success.mockClear()
    toast.error.mockClear()
    toast.warning.mockClear()
    toast.info.mockClear()
    useStepUpStore.setState({ request: null })
    useTenantStore.setState({ activeTenant: null })
  })

  it('invalidates the affected keys, toasts success and calls onDone', async () => {
    const qc = createTestQueryClient()
    const invalidate = vi.spyOn(qc, 'invalidateQueries')
    const onDone = vi.fn()
    const { result } = renderHook(
      () =>
        usePrivilegedMutation<number, number>({
          mutationFn: async (v) => v + 1,
          invalidateKeys: [['servers', 't1']],
          successMessage: 'Saved',
          onDone,
        }),
      { wrapper: makeWrapper(qc) },
    )

    result.current.mutate(1)

    await waitFor(() =>
      expect(toast.success).toHaveBeenCalledWith('Saved', undefined),
    )
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ['servers', 't1'] })
    expect(onDone).toHaveBeenCalledWith(2, 1)
    expect(toast.error).not.toHaveBeenCalled()
  })

  it('keeps feature variables and stable public mutate functions across the execution envelope', async () => {
    const qc = createTestQueryClient()
    const onSuccess = vi.fn()
    const onSettled = vi.fn()
    const input = { name: 'current-action' }
    const { result, rerender } = renderHook(
      () =>
        usePrivilegedMutation({
          mutationFn: async (vars: typeof input) => vars.name,
          successMessage: 'Saved',
        }),
      { wrapper: makeWrapper(qc) },
    )
    const mutate = result.current.mutate
    const mutateAsync = result.current.mutateAsync
    rerender()
    expect(result.current.mutate).toBe(mutate)
    expect(result.current.mutateAsync).toBe(mutateAsync)
    await act(async () => {
      expect(
        await result.current.mutateAsync(input, { onSuccess, onSettled }),
      ).toBe('current-action')
    })
    await waitFor(() => expect(result.current.variables).toBe(input))
    expect(onSuccess).toHaveBeenCalledWith(
      'current-action',
      input,
      expect.objectContaining({ resumed: false }),
      expect.objectContaining({ client: qc }),
    )
    expect(onSettled).toHaveBeenCalledWith(
      'current-action',
      null,
      input,
      expect.objectContaining({ resumed: false }),
      expect.objectContaining({ client: qc }),
    )
  })

  it('treats a 403 as a calm "not authorized" warning, not an error', async () => {
    const qc = createTestQueryClient()
    const { result } = renderHook(
      () =>
        usePrivilegedMutation({
          mutationFn: async () => {
            throw new ApiError(403, 'forbidden', 'nope')
          },
          successMessage: 'unused',
        }),
      { wrapper: makeWrapper(qc) },
    )

    result.current.mutate(undefined)

    await waitFor(() => expect(toast.warning).toHaveBeenCalledOnce())
    expect(toast.error).not.toHaveBeenCalled()
    expect(toast.success).not.toHaveBeenCalled()
  })

  // A role refusal says what it refused, by the case the engine names
  // with its remedy key, never «your role can't perform this action».
  it.each([
    [
      'role_ceiling',
      'Ask someone whose role is at least the one you are granting to make this change.',
      'You cannot give a role above your own.',
    ],
    [
      'role_ceiling_person_above',
      "Ask someone whose role is at least that person's to make this change.",
      "This person's role is above yours, so your role cannot make this change.",
    ],
    [
      'role_ceiling_group_above',
      'Ask someone whose role is at least the one this group gives to make this change.',
      'This group gives a role above yours, so your role cannot make this change.',
    ],
    [
      'role_ceiling_directory',
      'Ask an owner of the organization to make this change.',
      "The organization's directory gives this person their role, so only an owner can make this change.",
    ],
  ])('says what a role refusal refused (%s)', async (key, remedy, sentence) => {
    const qc = createTestQueryClient()
    const { result } = renderHook(
      () =>
        usePrivilegedMutation({
          mutationFn: async () => {
            throw new ApiError(403, 'role_ceiling', 'engine text', undefined, {
              remedy,
              remedy_key: key,
            })
          },
          successMessage: 'unused',
        }),
      { wrapper: makeWrapper(qc) },
    )
    result.current.mutate(undefined)
    await waitFor(() =>
      expect(toast.warning).toHaveBeenCalledWith(sentence, {
        description: remedy,
      }),
    )
    expect(toast.warning).not.toHaveBeenCalledWith(
      "Not authorized — your role can't perform this action.",
    )
    expect(toast.error).not.toHaveBeenCalled()
  })

  // The engine answers the role refusal's own code when the reverse proxy in front of it hides
  // the address the browser opened: neither the role nor the person is the cause.
  it('says the reverse proxy refused a write, never the role', async () => {
    const qc = createTestQueryClient()
    const failure = proxyRefusal()
    const { result } = renderHook(
      () =>
        usePrivilegedMutation({
          mutationFn: async () => {
            throw failure
          },
          successMessage: 'unused',
        }),
      { wrapper: makeWrapper(qc) },
    )
    result.current.mutate(undefined)
    await waitFor(() =>
      expect(toast.warning).toHaveBeenCalledWith(PROXY_REFUSED, {
        description: failure.detailString('remedy'),
      }),
    )
    expect(toast.error).not.toHaveBeenCalled()
  })

  // A 403 with a reason of its own (a folder the engine cannot
  // write) is said in the engine's words, with its remedy, never as a role refusal.
  it('says the engine reason of a 403 that is not the role refusal', async () => {
    const qc = createTestQueryClient()
    const reason =
      'The folder /srv/x is not writable by the engine user (UID 999). Grant this user write and search access to the folder, or choose another folder.'
    const { result } = renderHook(
      () =>
        usePrivilegedMutation({
          mutationFn: async () => {
            throw new ApiError(403, 'folder_not_writable', reason)
          },
          successMessage: 'unused',
        }),
      { wrapper: makeWrapper(qc) },
    )
    result.current.mutate(undefined)
    await waitFor(() =>
      expect(toast.warning).toHaveBeenCalledWith(reason, undefined),
    )
    expect(toast.warning).not.toHaveBeenCalledWith(
      "Not authorized — your role can't perform this action.",
    )
    expect(toast.error).not.toHaveBeenCalled()
  })

  it('names tenant admission instead of suggesting a permission retry', async () => {
    const qc = createTestQueryClient()
    const request = vi.fn(async () => {
      throw new ApiError(
        403,
        'tenant_admission_required',
        'requires tenant admission',
      )
    })
    const { result } = renderHook(
      () =>
        usePrivilegedMutation({
          mutationFn: request,
          successMessage: 'unused',
        }),
      { wrapper: makeWrapper(qc) },
    )
    result.current.mutate(undefined)
    await waitFor(() =>
      expect(toast.warning).toHaveBeenCalledWith('Tenant admission required', {
        description:
          'Sign in with a tenant-admitted directory identity. Global bootstrap authority cannot operate workspace communications.',
      }),
    )
    expect(request).toHaveBeenCalledTimes(1)
    expect(useStepUpStore.getState().request).toBeNull()
    expect(toast.error).not.toHaveBeenCalled()
  })

  it('shows the licence refusal text instead of a role refusal', async () => {
    const qc = createTestQueryClient()
    const refusal =
      'the "reporting" add-on is required for reporting.posture; reading, verifying and exporting your data are unaffected'
    const request = vi.fn(async () => {
      throw new ApiError(403, 'addon_requires_license', refusal)
    })
    const { result } = renderHook(
      () =>
        usePrivilegedMutation({
          mutationFn: request,
          successMessage: 'unused',
        }),
      { wrapper: makeWrapper(qc) },
    )
    result.current.mutate(undefined)
    await waitFor(() => expect(toast.warning).toHaveBeenCalledWith(refusal))
    expect(toast.warning).not.toHaveBeenCalledWith(
      "Not authorized — your role can't perform this action.",
    )
    expect(useStepUpStore.getState().request).toBeNull()
    expect(toast.error).not.toHaveBeenCalled()
  })

  // THE defect this suite exists for: the engine answers 403 with TWO different
  // codes and the hook branched on the STATUS, so an assurance demand was reported
  // as "your role can't perform this action" — an accusation against an operator
  // who holds the role, sending them to ask for a permission they already have.
  it('routes a step_up_required 403 to the ceremony, never to the role toast', async () => {
    const qc = createTestQueryClient()
    const { result } = renderHook(
      () =>
        usePrivilegedMutation({
          mutationFn: async () => {
            throw new ApiError(403, 'step_up_required', 'step-up required')
          },
          successMessage: 'unused',
          stepUpAction: 'console',
        }),
      { wrapper: makeWrapper(qc) },
    )

    result.current.mutate(undefined)

    await waitFor(() =>
      expect(useStepUpStore.getState().request).not.toBeNull(),
    )
    expect(useStepUpStore.getState().request?.action).toBe('console')
    // The lie is the assertion: no toast may claim this was a role problem, and
    // no generic red error either.
    expect(toast.warning).not.toHaveBeenCalled()
    expect(toast.error).not.toHaveBeenCalled()
  })

  // The non-firing direction. Without this, a hook that opened the ceremony for
  // EVERY 403 would pass the test above while destroying the role case — a
  // control that fires for everything measures nothing.
  it('leaves a plain forbidden 403 on the role toast and opens no ceremony', async () => {
    const qc = createTestQueryClient()
    const { result } = renderHook(
      () =>
        usePrivilegedMutation({
          mutationFn: async () => {
            throw new ApiError(403, 'forbidden', 'nope')
          },
          successMessage: 'unused',
        }),
      { wrapper: makeWrapper(qc) },
    )

    result.current.mutate(undefined)

    await waitFor(() => expect(toast.warning).toHaveBeenCalledOnce())
    expect(useStepUpStore.getState().request).toBeNull()
  })

  it('resumes the refused call once the backend has elevated the session', async () => {
    const qc = createTestQueryClient()
    const mutationFn = vi
      .fn<(v: number) => Promise<string>>()
      .mockRejectedValueOnce(
        new ApiError(403, 'step_up_required', 'step-up required'),
      )
      .mockResolvedValueOnce('ok')
    const { result } = renderHook(
      () =>
        usePrivilegedMutation<number, string>({
          mutationFn,
          successMessage: 'Saved',
        }),
      { wrapper: makeWrapper(qc) },
    )

    result.current.mutate(7)

    await waitFor(() =>
      expect(useStepUpStore.getState().request).not.toBeNull(),
    )
    // What the host does when the ceremony succeeds.
    useStepUpStore.getState().request?.retry?.()

    await waitFor(() => expect(toast.success).toHaveBeenCalledOnce())
    // Resumed with the SAME variables — the operator does not refill the form.
    // (react-query passes its own context as a second argument; only the vars
    // are ours to assert.)
    expect(mutationFn).toHaveBeenCalledTimes(2)
    expect(mutationFn.mock.calls[0][0]).toBe(7)
    expect(mutationFn.mock.calls[1][0]).toBe(7)
  })

  it('does NOT resume in another organization — the ceremony takes time, and the selector stays open', async () => {
    // The review identified this tenant boundary. Resuming keeps only `vars`: if an
    // operator switches organizations during step-up, calling again here would apply the old
    // request to the new organization. `mutations.retry` is false, but cannot protect this
    // path because resumption creates a new call rather than a mutation retry.
    useTenantStore.setState({ activeTenant: 'org-A' })
    const qc = createTestQueryClient()
    const mutationFn = vi
      .fn<(v: number) => Promise<string>>()
      .mockRejectedValueOnce(
        new ApiError(403, 'step_up_required', 'step-up required'),
      )
      .mockResolvedValueOnce('ok')
    const { result } = renderHook(
      () =>
        usePrivilegedMutation<number, string>({
          mutationFn,
          successMessage: 'Saved',
        }),
      { wrapper: makeWrapper(qc) },
    )

    result.current.mutate(7)
    await waitFor(() =>
      expect(useStepUpStore.getState().request).not.toBeNull(),
    )
    // The operator switches organization WHILE the ceremony is open.
    const capturedRetry = useStepUpStore.getState().request?.retry
    useTenantStore.setState({ activeTenant: 'org-B' })
    useTenantStore.setState({ activeTenant: 'org-A' })
    capturedRetry?.()

    // Retirement is sticky and removes the stale modal; the captured thunk has no authority.
    expect(useStepUpStore.getState().request).toBeNull()
    // Bound: the first call DID happen (that is, the case reached the ceremony) …
    expect(mutationFn.mock.calls[0][0]).toBe(7)
    // … y no hubo segunda.
    expect(mutationFn).toHaveBeenCalledTimes(1)
    expect(toast.success).not.toHaveBeenCalled()
  })

  it('COUNTERFACTUAL · with the SAME organization the resumption still works', async () => {
    useTenantStore.setState({ activeTenant: 'org-A' })
    const qc = createTestQueryClient()
    const mutationFn = vi
      .fn<(v: number) => Promise<string>>()
      .mockRejectedValueOnce(
        new ApiError(403, 'step_up_required', 'step-up required'),
      )
      .mockResolvedValueOnce('ok')
    const { result } = renderHook(
      () =>
        usePrivilegedMutation<number, string>({
          mutationFn,
          successMessage: 'Saved',
        }),
      { wrapper: makeWrapper(qc) },
    )

    result.current.mutate(7)
    await waitFor(() =>
      expect(useStepUpStore.getState().request).not.toBeNull(),
    )
    useStepUpStore.getState().request?.retry?.()

    await waitFor(() => expect(toast.success).toHaveBeenCalledOnce())
    expect(mutationFn).toHaveBeenCalledTimes(2)
  })

  it('spends the automatic resume once, so a still-refusing engine cannot loop', async () => {
    const qc = createTestQueryClient()
    const mutationFn = vi
      .fn<(v: void) => Promise<string>>()
      .mockRejectedValue(
        new ApiError(403, 'step_up_required', 'step-up required'),
      )
    const { result } = renderHook(
      () =>
        usePrivilegedMutation<void, string>({
          mutationFn,
          successMessage: 'unused',
        }),
      { wrapper: makeWrapper(qc) },
    )

    result.current.mutate(undefined)
    await waitFor(() =>
      expect(useStepUpStore.getState().request).not.toBeNull(),
    )
    const first = useStepUpStore.getState().request
    expect(first?.retry).toBeDefined()
    first?.retry?.()

    // Second refusal: the ceremony opens again (the operator is told), but the
    // automatic resume is spent — nothing re-fires on its own.
    await waitFor(() =>
      expect(useStepUpStore.getState().request).not.toBeNull(),
    )
    expect(useStepUpStore.getState().request?.retry).toBeUndefined()
    expect(mutationFn).toHaveBeenCalledTimes(2)
  })

  //-CX-02 (Codex sol max): the resume budget belonged to the HOOK, not to the
  // action. Once one action had spent its resume, every LATER action from the same
  // component was refused a retry — the operator completed a ceremony and the
  // panel simply closed.
  it('gives a NEW action its own resume budget after an earlier one spent theirs', async () => {
    const qc = createTestQueryClient()
    const mutationFn = vi
      .fn<(v: number) => Promise<string>>()
      .mockRejectedValue(
        new ApiError(403, 'step_up_required', 'step-up required'),
      )
    const { result } = renderHook(
      () =>
        usePrivilegedMutation<number, string>({
          mutationFn,
          successMessage: 'ok',
        }),
      { wrapper: makeWrapper(qc) },
    )

    // Action 1 burns its automatic resume: refuse, resume, refuse again.
    result.current.mutate(1)
    await waitFor(() =>
      expect(useStepUpStore.getState().request?.retry).toBeDefined(),
    )
    const first = useStepUpStore.getState().request
    first?.retry?.()
    await waitFor(() =>
      expect(useStepUpStore.getState().request).not.toBeNull(),
    )
    expect(useStepUpStore.getState().request?.retry).toBeUndefined()
    useStepUpStore.setState({ request: null })

    // Action 2 is a fresh operator-initiated action. It must be resumable.
    result.current.mutate(2)
    await waitFor(() =>
      expect(useStepUpStore.getState().request).not.toBeNull(),
    )
    expect(useStepUpStore.getState().request?.retry).toBeDefined()
  })

  //-CX-03 (Codex sol max): a second demand arriving while a ceremony is open
  // was dropped on the floor — no panel, no toast, no retry. The action vanished.
  it('says so when a second demand cannot open its own ceremony', async () => {
    const qc = createTestQueryClient()
    const { result } = renderHook(
      () =>
        usePrivilegedMutation({
          mutationFn: async () => {
            throw new ApiError(403, 'step_up_required', 'step-up required')
          },
          successMessage: 'unused',
        }),
      { wrapper: makeWrapper(qc) },
    )

    // A ceremony from some OTHER action is already on screen.
    useStepUpStore
      .getState()
      .require({ action: 'other', owner: createStepUpOwner(qc) })

    result.current.mutate(undefined)

    await waitFor(() => expect(toast.warning).toHaveBeenCalledOnce())
    // The one on screen is untouched — swapping it would strand its retry.
    expect(useStepUpStore.getState().request?.action).toBe('other')
    expect(toast.error).not.toHaveBeenCalled()
  })

  it('surfaces the engine message on a real failure', async () => {
    const qc = createTestQueryClient()
    const { result } = renderHook(
      () =>
        usePrivilegedMutation({
          mutationFn: async () => {
            throw new ApiError(409, 'conflict', 'already exists')
          },
          successMessage: 'unused',
        }),
      { wrapper: makeWrapper(qc) },
    )

    result.current.mutate(undefined)

    await waitFor(() => expect(toast.error).toHaveBeenCalledOnce())
    expect(toast.error).toHaveBeenCalledWith(expect.any(String), {
      description: 'already exists',
    })
    expect(toast.warning).not.toHaveBeenCalled()
  })

  it('lets a feature claim an error it renders itself', async () => {
    const qc = createTestQueryClient()
    const claimed = vi.fn().mockReturnValue(true)
    const { result } = renderHook(
      () =>
        usePrivilegedMutation({
          mutationFn: async () => {
            throw new ApiError(409, 'pin_version_conflict', 'moved')
          },
          successMessage: 'unused',
          onError: claimed,
        }),
      { wrapper: makeWrapper(qc) },
    )

    result.current.mutate(undefined)

    await waitFor(() => expect(claimed).toHaveBeenCalledOnce())
    // The feature is rendering its own explanation; a generic red toast on top of it
    // would contradict the panel the operator is reading.
    expect(toast.error).not.toHaveBeenCalled()
    expect(toast.warning).not.toHaveBeenCalled()
  })

  it('NEVER lets a feature swallow the STEP-UP demand either', async () => {
    // Step-up is a 403 WITH a ceremony behind it. If the feature's callback is
    // consulted before resolving it, a `() => true` silences it and the operator sees the
    // privileged action do nothing — which is the defect closed.
    toast.warning.mockClear()
    toast.error.mockClear()
    const claimsEverything = vi.fn().mockReturnValue(true)
    const { result } = renderHook(
      () =>
        usePrivilegedMutation({
          mutationFn: async () => {
            throw new ApiError(403, 'step_up_required', 'step-up required')
          },
          successMessage: 'unused',
          stepUpAction: 'console',
          onError: claimsEverything,
        }),
      { wrapper: makeWrapper(createTestQueryClient()) },
    )
    result.current.mutate(undefined)
    // POSITIVE ANCHOR FIRST. A `waitFor(() => expect(x).not.toHaveBeenCalled())`
    // is satisfied on the FIRST tick, before the mutation even fails: the
    // assertion would be vacuous and the cell would pass with the defect in place. It waits for
    // the ceremony to EXIST and only then asserts that the callback did not see it.
    await waitFor(() =>
      expect(useStepUpStore.getState().request).not.toBeNull(),
    )
    expect(claimsEverything).not.toHaveBeenCalled()
  })

  it('NEVER lets a feature swallow the authorization boundary', async () => {
    // The pathological caller: claims everything. A 401/403 must still surface, or an
    // operator sees a privileged action quietly do nothing when the answer was "you may
    // not" — and the shared hook is where that has to be unreachable, because the option
    // is new and nothing else can stop a `() => true` written in a hurry.
    for (const [status, code] of [
      [403, 'forbidden'],
      [401, 'unauthenticated'],
    ] as const) {
      toast.warning.mockClear()
      toast.error.mockClear()
      const claimsEverything = vi.fn().mockReturnValue(true)
      const { result } = renderHook(
        () =>
          usePrivilegedMutation({
            mutationFn: async () => {
              throw new ApiError(status, code, 'nope')
            },
            successMessage: 'unused',
            onError: claimsEverything,
          }),
        { wrapper: makeWrapper(createTestQueryClient()) },
      )

      result.current.mutate(undefined)

      await waitFor(() => expect(toast.warning).toHaveBeenCalledOnce())
      expect(toast.error).not.toHaveBeenCalled()
      // Not merely "the toast appeared": the callback must never have been consulted,
      // which is what makes the boundary non-delegable rather than merely defended.
      expect(claimsEverything).not.toHaveBeenCalled()
    }
  })
})

// AN EDITION MATTER IS NOT A ROLE REFUSAL. A write to a capability above this edition is
// told the one edition line, in the calm toast, with the edition's whole name: never «not
// authorized» (which sends a person to ask for a role that would change nothing) and never
// a red error, a status, a code or a capability key.
describe('usePrivilegedMutation: a write refused by edition', () => {
  const RAW =
    /\b501\b|\b403\b|business_required|edition_required|addon_requires_license|raw:|\bsso\b/
  const WAYS_ON =
    'Add a license in Settings > Edition, or see olivares.ai/pricing.'

  beforeEach(() => {
    toast.success.mockClear()
    toast.error.mockClear()
    toast.warning.mockClear()
    toast.info.mockClear()
    useStepUpStore.setState({ request: null })
    auth.isSuperadmin = true
  })

  function refusedWrite(
    status: number,
    code: string,
    details: Record<string, unknown> = {},
  ) {
    const { result } = renderHook(
      () =>
        usePrivilegedMutation({
          mutationFn: async () => {
            throw new ApiError(
              status,
              code,
              `raw: ${status} ${code}`,
              'req-1',
              details,
            )
          },
          successMessage: 'unused',
        }),
      { wrapper: makeWrapper(createTestQueryClient()) },
    )
    result.current.mutate(undefined)
  }

  it.each([
    [
      '403 edition_required',
      403,
      'edition_required',
      { edition: 'engineer', capability: 'skills' },
      'Skills are part of Olivares AI Engineer.',
    ],
    [
      '501 business_required naming no edition',
      501,
      'business_required',
      {},
      'This is part of Olivares AI Business.',
    ],
    [
      '501 business_required naming its edition, as the engine answers now',
      501,
      'business_required',
      { edition: 'business' },
      'This is part of Olivares AI Business.',
    ],
    [
      '403 addon_requires_license naming its edition',
      403,
      'addon_requires_license',
      { edition: 'business' },
      'This is part of Olivares AI Business.',
    ],
    [
      '501 departments_unavailable, an older code that names its edition',
      501,
      'departments_unavailable',
      { edition: 'business' },
      'This is part of Olivares AI Business.',
    ],
  ])(
    '%s: the one edition line, calm',
    async (_, status, code, details, lead) => {
      refusedWrite(status, code, details)
      await waitFor(() => expect(toast.info).toHaveBeenCalledOnce())
      const { container } = render(<>{toast.info.mock.calls[0][0]}</>)
      expect(container).toHaveTextContent(`${lead} ${WAYS_ON}`)
      expect(container.textContent).not.toMatch(RAW)
      expect(toast.warning).not.toHaveBeenCalled()
      expect(toast.error).not.toHaveBeenCalled()
      expect(useStepUpStore.getState().request).toBeNull()
    },
  )

  // Whoever cannot add a license (the license tab's gate) is asked to ask an administrator.
  it('a member is told to ask an administrator, never to add a license', async () => {
    auth.isSuperadmin = false
    refusedWrite(403, 'edition_required', {
      edition: 'engineer',
      capability: 'skills',
    })
    await waitFor(() => expect(toast.info).toHaveBeenCalledOnce())
    const { container } = render(<>{toast.info.mock.calls[0][0]}</>)
    expect(container).toHaveTextContent(
      'Skills are part of Olivares AI Engineer. Ask an administrator.',
    )
    expect(container.textContent).not.toMatch(/Add a license|pricing/)
    expect(container.querySelector('a')).toBeNull()
  })

  it('an add-on refusal naming no edition keeps the engine sentence, as today', async () => {
    refusedWrite(403, 'addon_requires_license')
    await waitFor(() =>
      expect(toast.warning).toHaveBeenCalledWith(
        'raw: 403 addon_requires_license',
      ),
    )
    expect(toast.info).not.toHaveBeenCalled()
    expect(toast.error).not.toHaveBeenCalled()
  })

  it('an ordinary 403 is still «not authorized», and no edition line', async () => {
    refusedWrite(403, 'forbidden')
    await waitFor(() =>
      expect(toast.warning).toHaveBeenCalledWith(
        "Not authorized — your role can't perform this action.",
      ),
    )
    expect(toast.info).not.toHaveBeenCalled()
    expect(toast.error).not.toHaveBeenCalled()
  })

  it('any other 501 is still the failure it was', async () => {
    refusedWrite(501, 'not_implemented')
    await waitFor(() => expect(toast.error).toHaveBeenCalledOnce())
    expect(toast.info).not.toHaveBeenCalled()
  })
})

describe('usePrivilegedMutation: host SELinux folder refusal (folder_selinux_denied)', () => {
  beforeEach(() => {
    toast.success.mockClear()
    toast.error.mockClear()
    toast.warning.mockClear()
    toast.info.mockClear()
    useStepUpStore.setState({ request: null })
  })

  const selinux403 = () =>
    new ApiError(
      403,
      'folder_selinux_denied',
      'SELinux denies access to /srv/proj',
      'req-selinux-1',
      {
        folder: '/srv/proj',
        selinux_type: 'var_t',
        required_type: 'olivares_workspace_t',
        command:
          "sudo semanage fcontext -a -t olivares_workspace_t '/srv/proj(/.*)?' && sudo restorecon -Rv /srv/proj",
        action: 'add',
      },
    )

  it('lets the dialog claim 403 folder_selinux_denied inline instead of showing "not authorized"', async () => {
    const claimed = vi.fn().mockReturnValue(true)
    const { result } = renderHook(
      () =>
        usePrivilegedMutation({
          mutationFn: async () => {
            throw selinux403()
          },
          successMessage: 'unused',
          onError: claimed,
        }),
      { wrapper: makeWrapper(createTestQueryClient()) },
    )
    result.current.mutate(undefined)
    await waitFor(() => expect(claimed).toHaveBeenCalledOnce())
    expect(toast.warning).not.toHaveBeenCalled()
    expect(toast.error).not.toHaveBeenCalled()
  })

  it('shows a localized SELinux toast with the labeling command when no inline handler claims it', async () => {
    const { result } = renderHook(
      () =>
        usePrivilegedMutation({
          mutationFn: async () => {
            throw selinux403()
          },
          successMessage: 'unused',
        }),
      { wrapper: makeWrapper(createTestQueryClient()) },
    )
    result.current.mutate(undefined)
    await waitFor(() => expect(toast.warning).toHaveBeenCalledOnce())
    const [title, opts] = toast.warning.mock.calls[0] as [
      string,
      { description?: string },
    ]
    expect(title).toBe('SELinux blocks access to this folder')
    expect(opts?.description).toContain('/srv/proj')
    expect(opts?.description).toContain('var_t')
    expect(opts?.description).toContain('olivares_workspace_t')
    expect(opts?.description).toContain('semanage fcontext')
    expect(opts?.description).toContain('restorecon')
    expect(title).not.toMatch(/not authorized/i)
    expect(toast.error).not.toHaveBeenCalled()
  })
})

// A WRITE OUTSIDE THE HELPER says an edition refusal as the helper does, and only that: the
// function says whether it did, so every other failure keeps the words its view had.
describe('reportEditionRefusal', () => {
  beforeEach(() => {
    toast.success.mockClear()
    toast.error.mockClear()
    toast.warning.mockClear()
    toast.info.mockClear()
    auth.isSuperadmin = true
  })

  it('says an edition refusal as the calm edition line, and that it did', () => {
    const refused = new ApiError(403, 'edition_required', 'raw: 403', 'r', {
      edition: 'engineer',
      capability: 'skills',
    })
    expect(reportEditionRefusal(refused)).toBe(true)
    expect(toast.info).toHaveBeenCalledOnce()
    const { container } = render(<>{toast.info.mock.calls[0][0]}</>)
    expect(container).toHaveTextContent(
      'Skills are part of Olivares AI Engineer.',
    )
    expect(toast.error).not.toHaveBeenCalled()
    expect(toast.warning).not.toHaveBeenCalled()
  })

  it('an add-on refusal that names no edition keeps the engine’s sentence, calm', () => {
    const refused = new ApiError(
      403,
      'addon_requires_license',
      'The add-on lapsed; reads and exports are unaffected.',
    )
    expect(reportEditionRefusal(refused)).toBe(true)
    expect(toast.warning).toHaveBeenCalledWith(
      'The add-on lapsed; reads and exports are unaffected.',
    )
    expect(toast.error).not.toHaveBeenCalled()
  })

  it('leaves every other failure to its caller and says nothing', () => {
    for (const err of [
      new ApiError(403, 'forbidden', 'policy p-7 refuses this'),
      new ApiError(501, 'not_implemented', 'not in this build'),
      new ApiError(500, 'internal', 'the store is down'),
      new Error('offline'),
    ])
      expect(reportEditionRefusal(err)).toBe(false)
    expect(toast.info).not.toHaveBeenCalled()
    expect(toast.warning).not.toHaveBeenCalled()
    expect(toast.error).not.toHaveBeenCalled()
  })
})
