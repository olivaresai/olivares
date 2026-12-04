// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
//
// Speech to text inside the browser: OpenAI Whisper tiny (multilingual) on ONNX Runtime Web,
// through Transformers.js. The audio never leaves this worker. Everything it loads, the
// runtime and the model, comes from the engine's own origin (see vite.config.ts): no Hugging
// Face, no CDN, at any time.
import {
  env,
  pipeline,
  type AutomaticSpeechRecognitionPipeline,
} from '@huggingface/transformers'
import ortMjs from 'onnxruntime-web/ort-wasm-simd-threaded.asyncify.mjs?url'
import ortWasm from 'onnxruntime-web/ort-wasm-simd-threaded.asyncify.wasm?url'
import { fetchVoiceAsset } from './voice-asset'
import model from './whisper-model.json'

export type WhisperModel = 'whisper-tiny' | 'whisper-base'

export type Job =
  | { type: 'load'; model?: WhisperModel }
  | {
      type: 'transcribe'
      audio: Float32Array
      language: string
      model?: WhisperModel
    }
export type Request = Job & { id: number }
export type Reply =
  | { id: number; text: string; error?: undefined }
  | { id: number; error: string }

/** Local directory under `/assets/voice/` for the optional higher-accuracy base model. */
const WHISPER_BASE_ID = 'whisper-base'

function modelIdFor(choice?: WhisperModel): string {
  return choice === 'whisper-base' ? WHISPER_BASE_ID : model.revision
}

env.allowRemoteModels = false
env.allowLocalModels = true
// The model is served at /assets/voice/<revision>/<file>; its id is its revision.
env.localModelPath = '/assets/voice/'
// The runtime imports its glue by URL (the library's own cache would import a blob:, which
// this worker's policy refuses) and takes its WebAssembly from runtimeBinary below.
env.useWasmCache = false
env.backends.onnx.wasm!.wasmPaths = { mjs: ortMjs, wasm: ortWasm }

/**
 * The runtime's 27 MB of WebAssembly, kept in the Cache API beside the model: the HTTP cache
 * refuses an entry that large, so a take with no network would find nothing. The entry is
 * keyed by the content-hashed URL, and an upgrade drops the previous one. The cache is a
 * convenience: where the browser refuses it (a private window, a full disk) the fetched bytes
 * serve all the same.
 */
async function runtimeBinary(): Promise<ArrayBuffer> {
  const url = new URL(ortWasm, self.location.href).href
  const cache =
    typeof caches === 'undefined'
      ? null
      : await caches.open('olivares-dictation-runtime').catch(() => null)
  const cached = await cache?.match(url).catch(() => undefined)
  if (cached) return cached.arrayBuffer()
  const response = await fetchVoiceAsset(url)
  if (!response.ok) throw new Error(`${url} answered ${response.status}`)
  if (cache) {
    await cache.put(url, response.clone()).catch(() => undefined)
    for (const old of await cache.keys().catch(() => []))
      if (old.url !== url) await cache.delete(old).catch(() => false)
  }
  return response.arrayBuffer()
}

type Device = 'webgpu' | 'wasm'
type Recognizer = {
  modelId: string
  device: Device
  run: AutomaticSpeechRecognitionPipeline
}

/** Below this peak a take is silence; Whisper would invent words for it. */
const SILENCE = 0.01

let recognizer: Promise<Recognizer> | null = null
let activeModelId: string | null = null
/** Set once WebGPU fails here, to load or to run: from then on the CPU runs the model. */
let gpuFailed = false

async function load(modelId: string): Promise<Recognizer> {
  env.backends.onnx.wasm!.wasmBinary ??= await runtimeBinary()
  const open = async (device: Device) => ({
    modelId,
    device,
    run: await pipeline('automatic-speech-recognition', modelId, {
      device,
      dtype: 'q8',
    }),
  })
  const gpu = (navigator as { gpu?: { requestAdapter(): Promise<unknown> } })
    .gpu
  if (!gpuFailed && gpu && (await gpu.requestAdapter().catch(() => null))) {
    try {
      return await open('webgpu')
    } catch (error) {
      gpuFailed = true
      console.warn(
        'dictation: WebGPU could not load the model; using WASM',
        error,
      )
    }
  }
  return open('wasm')
}

async function ensureModel(modelId: string): Promise<Recognizer> {
  if (recognizer && activeModelId !== modelId) {
    const previous = recognizer
    recognizer = null
    activeModelId = null
    void previous.then((r) => r.run.dispose?.()).catch(() => undefined)
  }
  if (!recognizer) {
    activeModelId = modelId
    const loading = load(modelId).catch((error: unknown) => {
      if (recognizer === loading) {
        recognizer = null
        activeModelId = null
      }
      throw error
    })
    recognizer = loading
  }
  return recognizer
}

async function transcribe(
  audio: Float32Array,
  language: string,
  choice?: WhisperModel,
): Promise<string> {
  if (!audio.some((sample) => Math.abs(sample) > SILENCE)) return ''
  const modelId = modelIdFor(choice)
  const { device, run } = await ensureModel(modelId)
  try {
    // Long takes are cut into Whisper's 30 s windows with an overlap.
    // Whisper is told the language: unasked, this library transcribes everything as English.
    const output = await run(audio, {
      language,
      task: 'transcribe',
      chunk_length_s: 30,
      stride_length_s: 5,
    })
    return (Array.isArray(output) ? output[0] : output).text
  } catch (error) {
    if (device !== 'webgpu') throw error
    gpuFailed = true
    console.warn('dictation: WebGPU failed to transcribe; using WASM', error)
    recognizer = null
    activeModelId = null
    void run.dispose?.()
    return transcribe(audio, language, choice)
  }
}

self.onmessage = async ({ data }: MessageEvent<Request>) => {
  try {
    if (data.type === 'load') {
      await ensureModel(modelIdFor(data.model))
    }
    const text =
      data.type === 'transcribe'
        ? await transcribe(data.audio, data.language, data.model)
        : ''
    self.postMessage({ id: data.id, text } satisfies Reply)
  } catch (error) {
    if (data.type === 'load') {
      recognizer = null
      activeModelId = null
    }
    self.postMessage({
      id: data.id,
      error: error instanceof Error ? error.message : String(error),
    } satisfies Reply)
  }
}
