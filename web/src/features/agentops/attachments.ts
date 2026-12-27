// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE IMAGES A PERSON ATTACHES TO A MESSAGE, from paste, drop or the picker to
// the ids the message is sent with.
//
// Each image is stored with the session the moment it is attached, not when the message
// is sent: whatever the engine refuses (a type, a size, a tool that takes no images) is
// said then, before anything is sent, and Send only ever carries images the engine holds.
import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from '@/components/ui/toaster'
import type { TenantRequestOptions } from '@/lib/api/client'
import { ApiError } from '@/lib/api/errors'
import { useAuth } from '@/lib/auth/context'
import { agentOpsApi } from '@/lib/api/sessions/api'
import './i18n'

/** Document extensions and MIME types accepted by the engine. */
const DOCUMENT_MEDIA_TYPES: Record<string, string> = {
  pdf: 'application/pdf',
  docx: 'application/vnd.openxmlformats-officedocument.wordprocessingml.document',
  xlsx: 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet',
  pptx: 'application/vnd.openxmlformats-officedocument.presentationml.presentation',
  csv: 'text/csv',
  json: 'application/json',
  xml: 'application/xml',
  html: 'text/html',
  htm: 'text/html',
  epub: 'application/epub+zip',
  zip: 'application/zip',
}
export const ATTACH_TYPES = [
  'image/png',
  'image/jpeg',
  'image/webp',
  'image/gif',
  ...Object.values(DOCUMENT_MEDIA_TYPES),
] as const

/** An image keeps its own type; MIME metadata can be empty or generic for an Office file
 * on a person's OS, and only then does the extension decide. */
function attachmentMediaType(file: File): string {
  if (
    file.type.startsWith('image/') ||
    (ATTACH_TYPES as readonly string[]).includes(file.type)
  )
    return file.type
  return (
    DOCUMENT_MEDIA_TYPES[file.name.toLowerCase().split('.').at(-1) ?? ''] ??
    file.type
  )
}

/** The picker's accept list, including systems without document MIME metadata. */
export const ATTACH_ACCEPT = [
  ...ATTACH_TYPES,
  ...Object.keys(DOCUMENT_MEDIA_TYPES).map((extension) => `.${extension}`),
].join(',')

/** The most images one message carries (maxTurnAttachments): what one request to the
 * model takes. */
export const MAX_ATTACHMENTS = 100

/** The largest image the tools take (maxAttachmentBytes). The engine decides; this only
 * spares a person the upload of a file it will refuse. */
export const MAX_ATTACHMENT_BYTES = 3_932_160

/** The largest document (maxDocumentBytes, the converter's input): it reaches the tool as
 * Markdown, so the image limit is not its limit. 64 MiB, the folder upload's. */
export const MAX_DOCUMENT_BYTES = 67_108_864

/** Stores one image. A node stores a few images at a time and answers the rest 429 with
 * Retry-After, so an image of a message with many waits its turn instead of being lost. */
async function uploadWhenFree(
  runRef: string,
  body: { media_type: string; data: string },
  request: TenantRequestOptions,
) {
  for (;;) {
    try {
      return await agentOpsApi.uploadAttachment(runRef, body, request)
    } catch (error) {
      if (!(error instanceof ApiError) || error.status !== 429) throw error
      const seconds = Number(error.retryAfter ?? 1)
      await new Promise((resolve) =>
        setTimeout(resolve, Number.isFinite(seconds) ? seconds * 1000 : 1000),
      )
    }
  }
}

export interface DraftImage {
  /** Local, for the list. */
  key: string
  name: string
  /** The file itself as a data URL, for the thumbnail. */
  preview: string
  /** The engine's id once it holds the image; absent while it uploads. */
  id?: string
}

/** Images and supported documents in a clipboard or drop payload, in order. An image the
 * engine does not take is kept, so it is said to be refused; other payloads stay with the
 * browser, including a pasted file path. */
export function imagesIn(data: DataTransfer | null): File[] {
  return Array.from(data?.files ?? []).filter(
    (f) =>
      f.type.startsWith('image/') ||
      (ATTACH_TYPES as readonly string[]).includes(attachmentMediaType(f)),
  )
}

/** The data URL of a file or blob: the image itself as an address, with no lifetime to manage. */
export function dataUrlOf(file: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onerror = () => reject(reader.error ?? new Error('read failed'))
    reader.onload = () => resolve(String(reader.result))
    reader.readAsDataURL(file)
  })
}

/**
 * The draft's images for one session. Switching session drops them (their ids belong
 * to the session that stored them: the composer is a new instance per session, or its
 * run changes); an upload that finishes after the switch is said to have not been added.
 */
export function useImageDraft(
  runRef: string,
  documentUnavailableReason?: string,
) {
  const { t } = useTranslation('agentops')
  // The tenant the image was added in: its upload and every 429 retry go there.
  const { activeTenant: tenant } = useAuth()
  const [owned, setOwned] = useState<{ runRef: string; images: DraftImage[] }>({
    runRef,
    images: [],
  })
  const images = owned.runRef === runRef ? owned.images : []
  // Uploads in flight, by session: one session's wait is not another's. `add` reads the
  // count the moment it runs (state is a render behind); the screen reads the state.
  const inflight = useRef(new Map<string, number>())
  const [waiting, setWaiting] = useState<Record<string, number>>({})
  const uploading = (waiting[runRef] ?? 0) > 0
  const track = useCallback((run: string, delta: number) => {
    const n = (inflight.current.get(run) ?? 0) + delta
    inflight.current.set(run, n)
    setWaiting((w) => ({ ...w, [run]: n }))
  }, [])
  const latest = useRef(images)
  const currentRun = useRef(runRef)
  const counter = useRef(0)
  useEffect(() => {
    latest.current = images
    currentRun.current = runRef
  })
  // The composer is a new instance per session: an upload that outlives this one has
  // nowhere to be added.
  const mounted = useRef(true)
  useEffect(() => {
    mounted.current = true
    return () => {
      mounted.current = false
    }
  }, [])

  const update = useCallback(
    (fn: (list: DraftImage[]) => DraftImage[]) =>
      setOwned((prev) => ({
        runRef,
        images: fn(prev.runRef === runRef ? prev.images : []),
      })),
    [runRef],
  )

  const add = useCallback(
    (files: File[]) => {
      for (const file of files) {
        const name = file.name || t('attach.pasted')
        const refuse = (reason: string) =>
          toast.error(t('attach.failed', { name, reason }))
        const mediaType = attachmentMediaType(file)
        if (!(ATTACH_TYPES as readonly string[]).includes(mediaType)) {
          refuse(t('attach.notImage'))
          continue
        }
        if (!mediaType.startsWith('image/') && documentUnavailableReason) {
          refuse(documentUnavailableReason)
          continue
        }
        const limit = mediaType.startsWith('image/')
          ? MAX_ATTACHMENT_BYTES
          : MAX_DOCUMENT_BYTES
        if (file.size > limit) {
          refuse(
            t('attach.tooLarge', {
              size: (file.size / 2 ** 20).toFixed(1),
              limit: (limit / 2 ** 20).toFixed(1),
            }),
          )
          continue
        }
        const inFlight = inflight.current.get(runRef) ?? 0
        if (latest.current.length + inFlight >= MAX_ATTACHMENTS) {
          refuse(t('attach.tooMany', { count: MAX_ATTACHMENTS }))
          continue
        }
        const key = `${runRef}:${counter.current++}`
        track(runRef, 1)
        void (async () => {
          try {
            // One read gives both the thumbnail address and the bytes to upload.
            const preview = await dataUrlOf(file)
            const stored = await uploadWhenFree(
              runRef,
              {
                media_type: mediaType,
                data: preview.slice(preview.indexOf(',') + 1),
              },
              { tenant },
            )
            if (!mounted.current || currentRun.current !== runRef) {
              // The person moved to another session meanwhile: this image belongs to
              // the first, and is not added to the second's message.
              refuse(t('attach.movedOn'))
              return
            }
            update((list) => [...list, { key, name, preview, id: stored.id }])
          } catch (error) {
            refuse(
              error instanceof ApiError ? error.message : t('attach.notStored'),
            )
          } finally {
            track(runRef, -1)
          }
        })()
      }
    },
    [documentUnavailableReason, runRef, t, tenant, track, update],
  )

  const remove = useCallback(
    (key: string) => update((list) => list.filter((i) => i.key !== key)),
    [update],
  )

  /** After a send: the images that went with the message leave the draft. One attached
   * while the message was being sent is a part of the next message and stays. */
  const discard = useCallback(
    (ids: readonly string[]) =>
      update((list) => list.filter((i) => !(i.id && ids.includes(i.id)))),
    [update],
  )

  /** Puts back the files of a draft set aside, by their ids, and reads each again from the
   * engine for its thumbnail. They take new list keys, so they cannot collide with one
   * attached since. A session keeps only its newest images (one request to the model
   * takes them all), so the engine may have let one go: that one leaves the draft, and
   * the names of those are what this resolves to. */
  const restore = useCallback(
    async (files: readonly { id: string; name: string }[]) => {
      const back = files
        .filter((f) => !latest.current.some((c) => c.id === f.id))
        .map((f) => ({
          key: `${runRef}:${counter.current++}`,
          name: f.name,
          id: f.id,
          preview: '',
        }))
      update((list) => [...list, ...back])
      const here = () => mounted.current && currentRun.current === runRef
      const gone = await Promise.all(
        back.map(async (image) => {
          try {
            const preview = await dataUrlOf(
              await agentOpsApi.attachmentImage(runRef, image.id),
            )
            if (here())
              update((list) =>
                list.map((i) => (i.key === image.key ? { ...i, preview } : i)),
              )
            return []
          } catch (error) {
            // Only the engine's 404 says the file is gone; any other failure keeps it
            // by name, and the send says what the engine answers.
            if (!(error instanceof ApiError && error.isNotFound)) return []
            if (here())
              update((list) => list.filter((i) => i.key !== image.key))
            return [image.name]
          }
        }),
      )
      return gone.flat()
    },
    [runRef, update],
  )

  return {
    images,
    ids: images.flatMap((i) => (i.id ? [i.id] : [])),
    uploading,
    add,
    remove,
    discard,
    restore,
  }
}
