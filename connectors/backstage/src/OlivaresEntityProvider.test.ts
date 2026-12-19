// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  DEFAULT_TIMEOUT_MS,
  OlivaresEntityProvider,
  mapEstateToEntities,
} from './OlivaresEntityProvider';
import type { EntityProviderConnection } from '@backstage/plugin-catalog-node';

interface RecordedCall {
  url: string;
  init?: RequestInit;
}

function makeConnection(): {
  connection: EntityProviderConnection;
  mutations: Array<Parameters<EntityProviderConnection['applyMutation']>[0]>;
} {
  const mutations: Array<Parameters<EntityProviderConnection['applyMutation']>[0]> = [];
  const connection: EntityProviderConnection = {
    applyMutation: async mutation => {
      mutations.push(mutation);
    },
    refresh: async () => {},
  };
  return { connection, mutations };
}

function makeResponse(
  body: unknown,
  opts: {
    ok?: boolean;
    status?: number;
    statusText?: string;
    redirected?: boolean;
    url?: string;
    jsonError?: Error;
  } = {},
): Response {
  const status = opts.status ?? 200;
  const ok = opts.ok ?? (status >= 200 && status < 300);
  return {
    ok,
    status,
    statusText: opts.statusText ?? (ok ? 'OK' : 'Error'),
    redirected: opts.redirected ?? false,
    url: opts.url ?? '',
    json: async () => {
      if (opts.jsonError) {
        throw opts.jsonError;
      }
      return body;
    },
  } as unknown as Response;
}

test('getProviderName is stable and connect defers sync to the scheduler', async () => {
  let scheduledId = '';
  let scheduledFn: (() => Promise<void>) | undefined;
  let fetchCalled = false;

  const provider = new OlivaresEntityProvider({
    baseUrl: 'https://cp.example.com',
    schedule: {
      run: async task => {
        scheduledId = task.id;
        scheduledFn = task.fn;
      },
    },
    fetchImpl: async () => {
      fetchCalled = true;
      return makeResponse([]);
    },
  });

  assert.equal(provider.getProviderName(), 'olivares-entity-provider');

  const { connection } = makeConnection();
  await provider.connect(connection);

  assert.equal(scheduledId, 'olivares-entity-provider');
  assert.equal(typeof scheduledFn, 'function');
  assert.equal(fetchCalled, false, 'connect() must not fetch eagerly');
});

test('refresh throws if connect() has not been called', async () => {
  const provider = new OlivaresEntityProvider({
    baseUrl: 'https://cp.example.com',
    schedule: { run: async () => {} },
    fetchImpl: async () => makeResponse([]),
  });

  await assert.rejects(() => provider.refresh(), /connect\(\) must be called before refresh\(\)/);
});

test('refresh syncs agents and identities with auth, redirect:error, and full mutation', async () => {
  const calls: RecordedCall[] = [];
  const provider = new OlivaresEntityProvider({
    baseUrl: 'https://cp.example.com/',
    token: 'tok-secret-value',
    tenant: 'acme',
    schedule: { run: async () => {} },
    fetchImpl: async (input, init) => {
      const url = String(input);
      calls.push({ url, init });
      if (url.endsWith('/v1/agents')) {
        return makeResponse({
          items: [
            {
              id: 'agt-1',
              name: 'Deploy Bot',
              kind: 'autonomous',
              status: 'active',
              external_id: 'ext-1',
            },
          ],
        });
      }
      if (url.endsWith('/v1/m/governance/identities')) {
        return makeResponse({
          identities: [
            { id: 'id-1', name: 'svc-prod-db', kind: 'service-account' },
          ],
        });
      }
      return makeResponse({}, { status: 404, statusText: 'Not Found' });
    },
  });

  const { connection, mutations } = makeConnection();
  await provider.connect(connection);
  await provider.refresh();

  assert.equal(calls.length, 2);
  const urls = calls.map(c => c.url).sort();
  assert.deepEqual(urls, [
    'https://cp.example.com/v1/agents',
    'https://cp.example.com/v1/m/governance/identities',
  ]);

  for (const call of calls) {
    assert.equal(call.init?.method, 'GET');
    assert.equal(call.init?.redirect, 'error');
    assert.ok(call.init?.signal instanceof AbortSignal);
    const headers = call.init?.headers as Record<string, string>;
    assert.equal(headers.Accept, 'application/json');
    assert.equal(headers.Authorization, 'Bearer tok-secret-value');
    assert.equal(headers['X-Olivares-Tenant'], 'acme');
  }

  assert.equal(mutations.length, 1);
  const mutation = mutations[0];
  assert.equal(mutation.type, 'full');
  assert.equal(mutation.entities.length, 3);

  const kinds = mutation.entities.map(e => e.entity.kind);
  assert.deepEqual(kinds, ['System', 'Component', 'Resource']);
  assert.equal(mutation.entities[0].entity.metadata.name, 'olivares-acme');
  assert.equal(mutation.entities[1].entity.metadata.name, 'deploy-bot');
  assert.equal(
    mutation.entities[1].entity.metadata.annotations?.['olivares.ai/external-id'],
    'ext-1',
  );
  assert.equal(
    mutation.entities[1].entity.metadata.annotations?.['olivares.ai/status'],
    'active',
  );
  assert.equal(mutation.entities[2].entity.metadata.name, 'svc-prod-db');
  assert.equal(
    mutation.entities[0].locationKey,
    'olivares-provider:olivares-entity-provider',
  );

  // Minimal-data invariant: bearer token must never appear in any emitted entity.
  assert.equal(JSON.stringify(mutation).includes('tok-secret-value'), false);
});

test('getJSON aborts hung upstream requests via AbortController timeout', async () => {
  assert.equal(DEFAULT_TIMEOUT_MS, 30_000);

  const capturedSignals: AbortSignal[] = [];
  const provider = new OlivaresEntityProvider({
    baseUrl: 'https://cp.example.com',
    timeoutMs: 25,
    schedule: { run: async () => {} },
    fetchImpl: (_input, init) =>
      new Promise<Response>((_resolve, reject) => {
        const sig = init?.signal;
        if (sig) {
          capturedSignals.push(sig);
          sig.addEventListener('abort', () => {
            reject(sig.reason ?? new Error('aborted'));
          });
        }
      }),
  });

  const { connection, mutations } = makeConnection();
  await provider.connect(connection);

  await assert.rejects(() => provider.refresh(), /timed out after 25ms/);
  assert.equal(capturedSignals.length, 2);
  assert.equal(capturedSignals.some(s => s.aborted), true);
  assert.equal(mutations.length, 0);
});

test('getJSON rejects explicit 3xx redirects and cross-origin redirected responses', async () => {
  // Case 1: fetch implementation returns a raw 302 status.
  const provider302 = new OlivaresEntityProvider({
    baseUrl: 'https://cp.example.com',
    schedule: { run: async () => {} },
    fetchImpl: async () =>
      makeResponse({}, { status: 302, statusText: 'Found', ok: false }),
  });
  const c1 = makeConnection();
  await provider302.connect(c1.connection);
  await assert.rejects(() => provider302.refresh(), /redirect rejected.*302/);
  assert.equal(c1.mutations.length, 0);

  // Case 2: fetch implementation followed a cross-origin redirect despite redirect:'error'.
  const providerCrossOrigin = new OlivaresEntityProvider({
    baseUrl: 'https://cp.example.com',
    schedule: { run: async () => {} },
    fetchImpl: async () =>
      makeResponse([], {
        status: 200,
        ok: true,
        redirected: true,
        url: 'https://evil.example.net/v1/agents',
      }),
  });
  const c2 = makeConnection();
  await providerCrossOrigin.connect(c2.connection);
  await assert.rejects(() => providerCrossOrigin.refresh(), /cross-origin redirect rejected/);
  assert.equal(c2.mutations.length, 0);
});

test('refresh handles non-2xx responses without reading the body and aborts mutation', async () => {
  let jsonRead = false;
  const provider = new OlivaresEntityProvider({
    baseUrl: 'https://cp.example.com',
    schedule: { run: async () => {} },
    fetchImpl: async () =>
      ({
        ok: false,
        status: 503,
        statusText: 'Service Unavailable',
        redirected: false,
        url: 'https://cp.example.com/v1/agents',
        json: async () => {
          jsonRead = true;
          return {};
        },
      }) as unknown as Response,
  });

  const { connection, mutations } = makeConnection();
  await provider.connect(connection);

  await assert.rejects(() => provider.refresh(), /failed: 503 Service Unavailable/);
  assert.equal(jsonRead, false, 'error response body must not be read');
  assert.equal(mutations.length, 0);
});

test('refresh handles malformed JSON bodies cleanly without applying mutation', async () => {
  const provider = new OlivaresEntityProvider({
    baseUrl: 'https://cp.example.com',
    schedule: { run: async () => {} },
    fetchImpl: async () =>
      makeResponse(null, { jsonError: new SyntaxError('Unexpected token < in JSON') }),
  });

  const { connection, mutations } = makeConnection();
  await provider.connect(connection);

  await assert.rejects(() => provider.refresh(), SyntaxError);
  assert.equal(mutations.length, 0);
});

test('refresh tolerates empty, null, and unrecognized envelope shapes', async () => {
  const provider = new OlivaresEntityProvider({
    baseUrl: 'https://cp.example.com',
    schedule: { run: async () => {} },
    fetchImpl: async input => {
      if (String(input).endsWith('/v1/agents')) {
        return makeResponse(null);
      }
      return makeResponse({ unexpected: 'shape' });
    },
  });

  const { connection, mutations } = makeConnection();
  await provider.connect(connection);
  await provider.refresh();

  assert.equal(mutations.length, 1);
  assert.equal(mutations[0].type, 'full');
  // Estate System is still emitted even when both lists are empty.
  assert.equal(mutations[0].entities.length, 1);
  assert.equal(mutations[0].entities[0].entity.kind, 'System');
  assert.equal(mutations[0].entities[0].entity.metadata.name, 'olivares-estate');
});

test('refresh accepts bare arrays and { agents } / { data } envelopes', async () => {
  const provider = new OlivaresEntityProvider({
    baseUrl: 'https://cp.example.com',
    schedule: { run: async () => {} },
    fetchImpl: async input => {
      if (String(input).endsWith('/v1/agents')) {
        return makeResponse([
          { id: '1', name: 'Agent One' },
          null,
          { id: '2', name: '' },
        ]);
      }
      return makeResponse({
        data: [{ id: '3', name: 'Identity One' }],
      });
    },
  });

  const { connection, mutations } = makeConnection();
  await provider.connect(connection);
  await provider.refresh();

  assert.equal(mutations.length, 1);
  const mutation = mutations[0];
  if (mutation.type !== 'full') {
    assert.fail(`expected full mutation, got ${mutation.type}`);
  }
  const names = mutation.entities.map(
    (e: (typeof mutation.entities)[number]) => e.entity.metadata.name,
  );
  assert.deepEqual(names, ['olivares-estate', 'agent-one', 'identity-one']);
});

test('mapEstateToEntities normalizes slugs and skips nameless entries', () => {
  const longName = 'A'.repeat(100);
  const entities = mapEstateToEntities({
    agents: [
      { id: '1', name: '  Prod Agent / #1!  ', kind: 'cli' },
      { id: '2', name: '!!!' },
      { id: '3', name: longName },
      { id: '4', name: '' },
    ],
    identities: [
      { id: 'i1', name: 'DB_Writer@Prod' },
      { id: 'i2', name: '' },
    ],
    providerName: 'olivares-entity-provider',
  });

  assert.equal(entities.length, 5); // System + 3 valid agents + 1 valid identity
  assert.equal(entities[0].metadata.name, 'olivares-estate');
  assert.equal(entities[1].metadata.name, 'prod-agent-1');
  assert.equal(entities[2].metadata.name, 'unknown');
  assert.equal(entities[3].metadata.name.length, 63);
  assert.equal(entities[4].metadata.name, 'db_writer-prod');
  assert.equal((entities[4].spec as Record<string, unknown>).type, 'identity');
});
