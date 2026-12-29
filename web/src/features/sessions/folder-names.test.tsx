// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A FOLDER IS CALLED BY ITS NAME: the one rule every surface that names a session by its
// folder takes its words from, and the reads it takes them from.
import { renderHook, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { QueryClientProvider } from '@tanstack/react-query'
import { agentOpsApi } from '@/lib/api/sessions/api'
import type { WorkspaceDTO } from '@/lib/api/sessions/types'
import { AuthContext } from '@/lib/auth/context'
import i18n, { LANGUAGE_CODES } from '@/lib/i18n'
import { withEveryLanguage } from '@/test/languages'
import { createTestQueryClient, mockAuth } from '@/test/intel'
import { namedRunFolder } from './folder'
import {
  FOLDER_READ,
  folderNamesOf,
  registeredFolderName,
  sessionFolderRefs,
  useFolderNames,
  useListedFolderNames,
} from './folder-names'

withEveryLanguage()

const ME = '0b6f6c1e-9d2a-4f3b-8c7d-5e4a3b2c1d0f'
const ANA = '7a1e2b3c-4d5e-4f60-8a9b-0c1d2e3f4a5b'
const WORDS = { myFiles: 'My files', personal: 'Personal folder' }

function folder(over: Partial<WorkspaceDTO>): WorkspaceDTO {
  return {
    workspace_ref: 'ws-1',
    root_path: '/srv/work/billing-api',
    mount_mode: 'rw',
    max_read_bytes: 0,
    dlp_mode: 'off',
    state: 'active',
    ...over,
  }
}

const mine = folder({
  workspace_ref: 'ws-mine',
  name: 'My files',
  personal: true,
  root_path: `/var/lib/olivares/personal/tenant-1/${ME}`,
})
const anas = folder({
  workspace_ref: 'ws-ana',
  name: 'My files',
  personal: true,
  root_path: `/var/lib/olivares/personal/tenant-1/${ANA}`,
})
const billing = folder({
  workspace_ref: 'ws-billing',
  name: 'Billing service',
  root_path: '/srv/work/billing-api',
})
const unnamed = folder({
  workspace_ref: 'ws-shop',
  root_path: '/srv/work/shop/',
})

describe('a registered folder’s name', () => {
  it('is «My files» in the reader’s words for their own folder, never their account id', () => {
    expect(registeredFolderName(mine, ME, WORDS)).toBe('My files')
  })

  it('is «Personal folder» for another person’s folder: never «My files», never their id', () => {
    expect(registeredFolderName(anas, ME, WORDS)).toBe('Personal folder')
    // A reader whose id is not known yet cannot own it either.
    expect(registeredFolderName(mine, undefined, WORDS)).toBe('Personal folder')
  })

  it('is the name it was registered under, else its directory’s last name', () => {
    expect(registeredFolderName(billing, ME, WORDS)).toBe('Billing service')
    expect(registeredFolderName(unnamed, ME, WORDS)).toBe('shop')
    expect(registeredFolderName({ ...unnamed, name: '   ' }, ME, WORDS)).toBe(
      'shop',
    )
  })

  it('is the directory’s name for a folder registered under its own path', () => {
    expect(
      registeredFolderName(
        { ...billing, name: '/srv/work/billing-api' },
        ME,
        WORDS,
      ),
    ).toBe('billing-api')
  })

  it('names every listed folder by its ref', () => {
    const names = folderNamesOf([mine, anas, billing, unnamed], ME, WORDS)
    expect([...names.entries()]).toEqual(
      expect.arrayContaining([
        ['ws-mine', 'My files'],
        ['ws-ana', 'Personal folder'],
        ['ws-billing', 'Billing service'],
        ['ws-shop', 'shop'],
      ]),
    )
  })
})

describe('a run’s folder', () => {
  const names = folderNamesOf([mine, billing], ME, WORDS)

  it('is its registered folder’s name when the caller holds the names', () => {
    expect(
      namedRunFolder(
        {
          run_ref: 'run-1',
          workspace_ref: 'ws-mine',
          workspace_path: mine.root_path,
        },
        names,
      ),
    ).toBe('My files')
  })

  // A person with oversight sees the session and may not read the folder: the engine gives no
  // name, and the directory is the other person's account id.
  it('is a personal folder where the folder itself could not be read, never the account id', () => {
    const run = (owner: string) => ({
      run_ref: 'run-3',
      workspace_ref: 'ws-unread',
      workspace_path: `/var/lib/olivares/personal/tenant-1/${owner}`,
      acts_for: { kind: 'user' as const, user_id: owner },
    })
    expect(namedRunFolder(run(ANA), names)).toBe('Personal folder')
    expect(namedRunFolder(run(ME), names)).toBe('My files')
  })

  it('is its directory’s last name without them, and nothing for the run’s own folder', () => {
    expect(
      namedRunFolder({
        run_ref: 'run-1',
        workspace_ref: 'ws-mine',
        workspace_path: mine.root_path,
      }),
    ).toBe(ME)
    expect(
      namedRunFolder(
        {
          run_ref: 'run-2',
          workspace_ref: 'ws-gone',
          workspace_path: '/srv/runs/run-2',
        },
        names,
      ),
    ).toBeNull()
  })
})

describe('useFolderNames', () => {
  afterEach(() => vi.restoreAllMocks())

  function wrapper(can: (permission: string) => boolean) {
    const client = createTestQueryClient()
    const auth = mockAuth({
      can,
      principal: { user_id: ME } as never,
    })
    return ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={client}>
        <AuthContext.Provider value={auth}>{children}</AuthContext.Provider>
      </QueryClientProvider>
    )
  }

  const byRef = new Map([mine, anas, billing].map((w) => [w.workspace_ref, w]))

  it('reads only the folders it is asked for, once each, and names them for the reader', async () => {
    const one = vi
      .spyOn(agentOpsApi, 'getWorkspace')
      .mockImplementation(async (ref) => byRef.get(ref)!)
    const list = vi.spyOn(agentOpsApi, 'listWorkspaces')
    const { result } = renderHook(
      () =>
        useFolderNames(['ws-mine', 'ws-ana', 'ws-billing', 'ws-mine', null]),
      { wrapper: wrapper(() => true) },
    )
    await waitFor(() =>
      expect(result.current.get('ws-billing')).toBe('Billing service'),
    )
    expect(one).toHaveBeenCalledTimes(3)
    expect(list).not.toHaveBeenCalled()
    expect(result.current.get('ws-mine')).toBe('My files')
    expect(result.current.get('ws-ana')).toBe('Personal folder')
    expect(result.current.get('ws-billing')).toBe('Billing service')
  })

  it('names nothing it could not read, so the caller keeps the directory’s name', async () => {
    vi.spyOn(agentOpsApi, 'getWorkspace').mockRejectedValue(
      new Error('not found'),
    )
    const { result } = renderHook(() => useFolderNames(['ws-gone']), {
      wrapper: wrapper(() => true),
    })
    await waitFor(() =>
      expect(agentOpsApi.getWorkspace).toHaveBeenCalledTimes(1),
    )
    expect(result.current.get('ws-gone')).toBeUndefined()
  })

  it('asks nothing of a person who may not read folders, and names nothing', () => {
    const one = vi.spyOn(agentOpsApi, 'getWorkspace')
    const { result } = renderHook(() => useFolderNames(['ws-mine']), {
      wrapper: wrapper((permission) => permission !== FOLDER_READ),
    })
    expect(one).not.toHaveBeenCalled()
    expect(result.current.get('ws-mine')).toBeUndefined()
  })

  it('names the Sessions page’s rows from the page of the folder list it reads', async () => {
    const list = vi
      .spyOn(agentOpsApi, 'listWorkspaces')
      .mockResolvedValue({ items: [mine, anas, billing], has_more: false })
    const { result } = renderHook(() => useListedFolderNames(200), {
      wrapper: wrapper(() => true),
    })
    await waitFor(() =>
      expect(result.current.get('ws-billing')).toBe('Billing service'),
    )
    expect(list).toHaveBeenCalledWith(
      { limit: 200 },
      expect.objectContaining({ tenant: 'demo' }),
    )
    expect(result.current.get('ws-mine')).toBe('My files')
    expect(result.current.get('ws-ana')).toBe('Personal folder')
  })

  it('collects each folder the shown sessions work in, once', () => {
    const session = (refs: (string | undefined)[]) =>
      ({ runs: refs.map((workspace_ref) => ({ workspace_ref })) }) as never
    expect(
      sessionFolderRefs([
        session(['ws-mine', 'ws-billing']),
        session(['ws-mine', undefined]),
      ]),
    ).toEqual(['ws-mine', 'ws-billing'])
  })

  it('says «My files» and «Personal folder» in every console language', () => {
    for (const lang of LANGUAGE_CODES) {
      const tl = i18n.getFixedT(lang, 'sessions')
      const myFiles = tl('folder.myFiles')
      const personal = tl('folder.personal')
      expect(myFiles, lang).not.toBe('folder.myFiles')
      expect(personal, lang).not.toBe('folder.personal')
      expect(myFiles, lang).not.toBe(personal)
      if (lang !== 'en') {
        expect(myFiles, lang).not.toBe('My files')
        expect(personal, lang).not.toBe('Personal folder')
      }
    }
  })
})
