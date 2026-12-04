// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

/** Whisper reads 16 kHz mono samples. */
const SAMPLE_RATE = 16_000

export type Capture = {
  /** Stop recording and return the take as 16 kHz mono samples. */
  stop: () => Promise<Float32Array>
  /** Stop recording and drop the take. */
  cancel: () => void
}

/** Whether this browser can record the microphone and run the recognizer at all. */
export function canCapture(): boolean {
  return (
    typeof navigator !== 'undefined' &&
    typeof navigator.mediaDevices?.getUserMedia === 'function' &&
    typeof MediaRecorder !== 'undefined' &&
    typeof AudioContext !== 'undefined' &&
    typeof Worker !== 'undefined' &&
    typeof WebAssembly !== 'undefined'
  )
}

/**
 * Start recording the microphone. The browser asks for permission here; a refusal rejects
 * with the browser's NotAllowedError. `onInterrupt` runs when the browser ends the take by
 * itself: with the recorder's error, or with none when the microphone went away.
 */
export async function startCapture(
  onInterrupt: (error?: Error) => void,
  onLevel?: (level: number) => void,
): Promise<Capture> {
  const stream = await navigator.mediaDevices.getUserMedia({ audio: true })
  let levelTimer: ReturnType<typeof setInterval> | null = null
  let meterContext: AudioContext | null = null
  const stopMeter = () => {
    if (levelTimer !== null) {
      clearInterval(levelTimer)
      levelTimer = null
    }
    if (meterContext) {
      void meterContext.close().catch(() => undefined)
      meterContext = null
    }
  }
  const release = () => {
    stopMeter()
    stream.getTracks().forEach((track) => track.stop())
  }
  const chunks: Blob[] = []
  let recorder: MediaRecorder
  try {
    recorder = new MediaRecorder(stream)
    recorder.ondataavailable = (event) => chunks.push(event.data)
    recorder.start()
  } catch (error) {
    // A recorder that cannot take the track must not leave the microphone open.
    release()
    throw error
  }
  if (onLevel && typeof AudioContext !== 'undefined') {
    try {
      const ctx = new AudioContext()
      if (
        typeof ctx.createMediaStreamSource === 'function' &&
        typeof ctx.createAnalyser === 'function'
      ) {
        const source = ctx.createMediaStreamSource(stream)
        const analyser = ctx.createAnalyser()
        analyser.fftSize = 256
        source.connect(analyser)
        const samples = new Uint8Array(analyser.fftSize)
        meterContext = ctx
        levelTimer = setInterval(() => {
          analyser.getByteTimeDomainData(samples)
          let sum = 0
          for (let i = 0; i < samples.length; i++) {
            const v = (samples[i]! - 128) / 128
            sum += v * v
          }
          const rms = Math.sqrt(sum / samples.length)
          onLevel(Math.min(1, rms * 4))
        }, 65)
      } else {
        void ctx.close().catch(() => undefined)
      }
    } catch {
      // Metering is optional visual feedback; never fail recording over it.
    }
  }
  let ended = false
  recorder.onerror = (event) => {
    if (ended) return
    ended = true
    release()
    const { error } = event as ErrorEvent
    onInterrupt(
      error instanceof Error ? error : new Error('the recorder failed'),
    )
  }
  recorder.onstop = () => {
    if (ended) return
    ended = true
    release()
    onInterrupt()
  }
  return {
    stop: () =>
      new Promise<Float32Array>((resolve, reject) => {
        ended = true
        const finish = () => {
          release()
          decode(new Blob(chunks)).then(resolve, reject)
        }
        // A recorder the browser already ended keeps what it heard.
        if (recorder.state === 'inactive') return finish()
        recorder.onstop = finish
        recorder.stop()
      }),
    cancel: () => {
      ended = true
      recorder.onstop = null
      if (recorder.state !== 'inactive') recorder.stop()
      release()
    },
  }
}

/** Decode the recorder's compressed take; the context resamples it to its own rate. */
async function decode(take: Blob): Promise<Float32Array> {
  if (take.size === 0) throw new Error('the microphone recorded nothing')
  const context = new AudioContext({ sampleRate: SAMPLE_RATE })
  try {
    const audio = await context.decodeAudioData(await take.arrayBuffer())
    return audio.getChannelData(0).slice()
  } finally {
    void context.close().catch(() => undefined)
  }
}
