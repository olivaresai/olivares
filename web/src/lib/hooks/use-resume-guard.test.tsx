// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repo root.
//
// ⛔ THE RETRY CANNOT RUN THE WRITE OF A DEAD FORM.
//
// The resume callback does not stay in the component: `useFailedActionReporter` puts it in a
// GLOBAL store (`use-privileged-mutation.ts:33-46`) and the host lives alongside the whole application
// (`app/providers.tsx:45-55`). Closing the dialog or navigating **unmounts the form but not the
// host**, so when the ceremony finishes the action the operator already abandoned would run.
//
// And it is not a harmless `setState`: `useMutation` keeps a callback that calls `observer.mutate`, and
// `MutationObserver.mutate` builds and runs a new `Mutation` even if it has lost its
// listeners — **the write goes out**. The Codex `sol max` adversarial cross-check measured it on the internals of
// query-core, not by deduction.
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useEffect, useState } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const toast = vi.hoisted(() => ({
  success: vi.fn(),
  error: vi.fn(),
  warning: vi.fn(),
}))
vi.mock('@/components/ui/toaster', () => ({ toast, Toaster: () => null }))

import { useResumeGuard } from './use-resume-guard'

/** The form SIGNALS with its retry already wrapped; whoever stores it is the test. */
type AlPublicar = (envuelto: () => void) => void

/**
 * ⛔ The form SIGNALS from an EFFECT calling a prop; it does not assign a module variable
 * from its body nor mutate a props object. `react-hooks` rejects both earlier forms
 * —«Cannot reassign variables declared outside of the component/hook» and `immutability`— and the
 * first one also made TypeScript narrow the variable to `null` at the call site.
 * This one reproduces what happens in production —someone external keeps the callback and invokes it
 * later— without fighting either tool.
 */
function Formulario({
  alReintentar,
  alPublicar,
}: {
  alReintentar: () => void
  alPublicar: AlPublicar
}) {
  const guardar = useResumeGuard()
  const envuelto = guardar(alReintentar)
  useEffect(() => {
    alPublicar(envuelto)
  }, [alPublicar, envuelto])
  return <p>formulario vivo</p>
}

/** The host outlives the form: exactly the production topology. */
function Anfitrion({
  alReintentar,
  alPublicar,
}: {
  alReintentar: () => void
  alPublicar: AlPublicar
}) {
  const [montado, setMontado] = useState(true)
  return (
    <>
      {montado && (
        <Formulario alReintentar={alReintentar} alPublicar={alPublicar} />
      )}
      <button type="button" onClick={() => setMontado(false)}>
        cerrar
      </button>
    </>
  )
}

describe('useResumeGuard', () => {
  // The variable lives in the TEST and the callback assigns it: nobody writes from the body of a
  // component (react-hooks forbids it) nor mutates a props object (`immutability`).
  let envuelto: (() => void) | null = null
  const publicar: AlPublicar = (fn) => {
    envuelto = fn
  }
  beforeEach(() => {
    envuelto = null
    vi.clearAllMocks()
  })

  it('con el formulario MONTADO, el reintento corre', () => {
    const reintento = vi.fn()
    render(<Anfitrion alReintentar={reintento} alPublicar={publicar} />)

    // Positive anchor: if the form had not mounted, what is below would say nothing.
    expect(screen.getByText('formulario vivo')).toBeInTheDocument()
    expect(envuelto).toBeTypeOf('function')

    envuelto?.()
    expect(reintento).toHaveBeenCalledTimes(1)
    expect(toast.warning).not.toHaveBeenCalled()
  })

  it('⛔ y DESMONTADO no ejecuta nada — pero lo dice', async () => {
    const user = userEvent.setup()
    const reintento = vi.fn()
    render(<Anfitrion alReintentar={reintento} alPublicar={publicar} />)
    expect(envuelto).toBeTypeOf('function')

    await user.click(screen.getByRole('button', { name: 'cerrar' }))
    expect(screen.queryByText('formulario vivo')).toBeNull()

    envuelto?.()
    // La escritura NO sale…
    expect(reintento).not.toHaveBeenCalled()
    // …and it does not stay silent: the panel just promised «the action resumes», so staying mute
    // would be swapping one broken promise for another.
    expect(toast.warning).toHaveBeenCalledTimes(1)
  })

  it('y el aviso usa una cadena traducida, no una clave cruda', async () => {
    // ⛔ Without this, the notice could render `privileged.stepUp.abandonedToast` literally in all seven
    //    languages and the cell above would stay green: it only counts calls, not content.
    const user = userEvent.setup()
    render(<Anfitrion alReintentar={vi.fn()} alPublicar={publicar} />)
    await user.click(screen.getByRole('button', { name: 'cerrar' }))
    envuelto?.()

    const [[texto]] = toast.warning.mock.calls as unknown as string[][]
    expect(texto).toBeTypeOf('string')
    expect(texto).not.toMatch(/^[\w.]+\.[\w.]+$/)
    expect(texto.length).toBeGreaterThan(10)
  })
})
