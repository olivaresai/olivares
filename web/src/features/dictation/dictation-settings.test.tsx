// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
//
// Voice › Dictation, and the composer's microphone following it: the microphone shown or
// not, the language the take is transcribed in, the keys held to talk (chosen, refused
// without a modifier, removed), and a take to try it. The microphone and the recognizer
// are faked; the choices go through the person's own preference store.
import axe from 'axe-core'
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createRef } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { DictateButton } from './dictate-button'
import { DictationSettings } from './dictation-settings'
import {
  DICTATION_DEFAULTS,
  holdKeyChord,
  useDictationSettings,
} from './settings'
import './i18n'

const mic = vi.hoisted(() => ({
  canCapture: vi.fn(() => true),
  startCapture: vi.fn(),
}))
vi.mock('./capture', () => mic)
const asr = vi.hoisted(() => ({
  loadRecognizer: vi.fn(),
  transcribe: vi.fn(),
}))
vi.mock('./recognizer', () => asr)
vi.mock('@/components/ui/toaster', () => ({
  toast: { error: vi.fn(), info: vi.fn() },
}))

const audio = new Float32Array(16_000 * 2)
let capture: {
  stop: ReturnType<typeof vi.fn>
  cancel: ReturnType<typeof vi.fn>
}

beforeEach(() => {
  useDictationSettings.setState(DICTATION_DEFAULTS)
  capture = { stop: vi.fn().mockResolvedValue(audio), cancel: vi.fn() }
  mic.canCapture.mockReturnValue(true)
  mic.startCapture.mockReset().mockResolvedValue(capture)
  asr.loadRecognizer.mockReset().mockResolvedValue(undefined)
  asr.transcribe.mockReset().mockResolvedValue(' Bon dia. ')
})

describe('Voice › Dictation', () => {
  it('draws the four settings as one boxed list, with no picker for the one model', async () => {
    const { container } = render(<DictationSettings />)
    expect(
      screen.getByRole('switch', { name: 'Dictation in the message box' }),
    ).toBeChecked()
    expect(screen.getByText('Speech model')).toBeInTheDocument()
    expect(
      screen.getByText(/Whisper tiny · runs in this browser · \d+(\.\d)? MiB/),
    ).toBeInTheDocument()
    expect(
      screen.getByRole('combobox', { name: 'Language' }),
    ).toHaveTextContent('Same as the console (English)')
    expect(screen.getByText('Hold to talk')).toBeInTheDocument()
    expect(screen.getByText(/Not set/)).toBeInTheDocument()
    expect(screen.getAllByRole('combobox')).toHaveLength(1)
    expect(container.textContent).not.toMatch(/control|restart/i)
    const results = await axe.run(container, {
      rules: { region: { enabled: false } },
    })
    expect(results.violations).toEqual([])
  })

  it('turns the composer microphone off and on', async () => {
    render(
      <>
        <DictationSettings />
        <DictateButton onText={vi.fn()} />
      </>,
    )
    expect(screen.getByRole('button', { name: 'Dictate' })).toBeInTheDocument()
    await userEvent.click(
      screen.getByRole('switch', { name: 'Dictation in the message box' }),
    )
    expect(useDictationSettings.getState().enabled).toBe(false)
    expect(
      screen.queryByRole('button', { name: 'Dictate' }),
    ).not.toBeInTheDocument()
  })

  it("transcribes in the language the person chose instead of the console's", async () => {
    useDictationSettings.getState().setLanguage('ca')
    const onText = vi.fn()
    render(<DictateButton onText={onText} />)
    const dictate = screen.getByRole('button', { name: 'Dictate' })
    await userEvent.click(dictate)
    await userEvent.click(dictate)
    await waitFor(() =>
      expect(asr.transcribe).toHaveBeenCalledWith(audio, 'ca'),
    )
    expect(onText).toHaveBeenCalledWith('Bon dia.')
  })

  it('keeps no language Whisper does not know', () => {
    useDictationSettings.getState().setLanguage('xx')
    expect(useDictationSettings.getState().language).toBe('')
  })

  it('records the keys to hold, refuses a key without a modifier, and removes them', async () => {
    render(<DictationSettings />)
    await userEvent.click(screen.getByRole('button', { name: 'Choose keys' }))
    expect(
      screen.getByText(/Press the keys you want to hold/),
    ).toBeInTheDocument()

    fireEvent.keyDown(document, { key: 'a' })
    expect(
      screen.getByText(/with a key, or a function key/),
    ).toBeInTheDocument()
    expect(useDictationSettings.getState().holdKeys).toBe('')

    fireEvent.keyDown(document, { key: ' ', ctrlKey: true, shiftKey: true })
    expect(useDictationSettings.getState().holdKeys).toBe('Mod+Shift+Space')
    expect(
      screen.getByText(/Hold these keys while you speak/),
    ).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Change' })).toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: 'Remove' }))
    expect(useDictationSettings.getState().holdKeys).toBe('')
    expect(screen.getByText(/Not set/)).toBeInTheDocument()
  })

  it('accepts a modifier chord or a function key, never a bare key', () => {
    expect(holdKeyChord('Mod+Shift+Space')).not.toBeNull()
    expect(holdKeyChord('Alt+m')).not.toBeNull()
    expect(holdKeyChord('F8')).not.toBeNull()
    expect(holdKeyChord('Space')).toBeNull()
    expect(holdKeyChord('m')).toBeNull()
  })

  it('talks while the keys are held in the message field, and stops when they are let go', async () => {
    useDictationSettings.getState().setHoldKeys('Mod+Shift+Space')
    const onText = vi.fn()
    const field = createRef<HTMLTextAreaElement>()
    render(
      <>
        <textarea ref={field} aria-label="Message" />
        <DictateButton field={field} onText={onText} />
      </>,
    )
    field.current!.focus()
    const down = fireEvent.keyDown(field.current!, {
      key: ' ',
      ctrlKey: true,
      shiftKey: true,
    })
    // The space of the chord is not typed into the message.
    expect(down).toBe(false)
    await waitFor(() => expect(mic.startCapture).toHaveBeenCalledOnce())
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Dictate' })).toHaveAttribute(
        'aria-pressed',
        'true',
      ),
    )
    // Held: the key repeats, and nothing more starts.
    fireEvent.keyDown(field.current!, {
      key: ' ',
      ctrlKey: true,
      shiftKey: true,
      repeat: true,
    })
    expect(mic.startCapture).toHaveBeenCalledOnce()

    fireEvent.keyUp(field.current!, { key: ' ', ctrlKey: true, shiftKey: true })
    await waitFor(() => expect(capture.stop).toHaveBeenCalledOnce())
    await waitFor(() => expect(onText).toHaveBeenCalledWith('Bon dia.'))
  })

  it('does not take the keys from another field', async () => {
    useDictationSettings.getState().setHoldKeys('Mod+Shift+Space')
    render(
      <>
        <input aria-label="Search" />
        <DictateButton onText={vi.fn()} />
      </>,
    )
    const other = screen.getByRole('textbox', { name: 'Search' })
    other.focus()
    fireEvent.keyDown(other, { key: ' ', ctrlKey: true, shiftKey: true })
    await act(async () => {})
    expect(mic.startCapture).not.toHaveBeenCalled()
  })

  it('tries a take and says what it heard and how long it took', async () => {
    render(<DictationSettings />)
    const section = screen.getByRole('region', { name: 'Try it' })
    await userEvent.click(
      within(section).getByRole('button', { name: 'Record' }),
    )
    await waitFor(() =>
      expect(
        within(section).getByRole('button', { name: 'Stop' }),
      ).toBeInTheDocument(),
    )
    await userEvent.click(within(section).getByRole('button', { name: 'Stop' }))
    expect(await within(section).findByText('«Bon dia.»')).toBeInTheDocument()
    expect(
      within(section).getByText(/^2s of audio · transcribed in/),
    ).toBeInTheDocument()
    expect(asr.transcribe).toHaveBeenCalledWith(audio, 'en')
  })
})
