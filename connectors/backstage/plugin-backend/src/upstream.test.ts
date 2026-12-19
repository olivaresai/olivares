// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  DEFAULT_UPSTREAM_TIMEOUT_MS,
  buildQueryString,
  buildUpstreamHeaders,
  buildUpstreamUrl,
  fetchUpstream,
  isCrossOrigin,
  joinUrl,
  trimTrailingSlash,
} from './upstream';

test('trimTrailingSlash removes any number of trailing slashes', () => {
  assert.equal(trimTrailingSlash('https://cp.example.com///'), 'https://cp.example.com');
  assert.equal(trimTrailingSlash('https://cp.example.com'), 'https://cp.example.com');
});

test('joinUrl inserts exactly one slash regardless of input slashing', () => {
  assert.equal(joinUrl('https://cp/', '/v1/agents'), 'https://cp/v1/agents');
  assert.equal(joinUrl('https://cp', 'v1/agents'), 'https://cp/v1/agents');
});

test('buildQueryString skips empty/undefined and encodes keys and values', () => {
  assert.equal(buildQueryString({}), '');
  assert.equal(buildQueryString({ a: '', b: undefined }), '');
  assert.equal(
    buildQueryString({ kind: 'mcp server', cursor: 'a/b=c' }),
    '?kind=mcp%20server&cursor=a%2Fb%3Dc',
  );
});

test('buildQueryString preserves insertion order (deterministic)', () => {
  assert.equal(buildQueryString({ limit: '10', cursor: 'x' }), '?limit=10&cursor=x');
});

test('buildUpstreamUrl composes base, path and query', () => {
  assert.equal(
    buildUpstreamUrl('https://cp/', '/v1/m/inventory/entities', { kind: 'agent' }),
    'https://cp/v1/m/inventory/entities?kind=agent',
  );
});

test('buildUpstreamHeaders attaches bearer, tenant and on-behalf-of only when set', () => {
  assert.deepEqual(buildUpstreamHeaders({}), { Accept: 'application/json' });

  assert.deepEqual(
    buildUpstreamHeaders({ token: 'secret', tenant: 't1', onBehalfOf: 'user:default/jo' }),
    {
      Accept: 'application/json',
      Authorization: 'Bearer secret',
      'X-Olivares-Tenant': 't1',
      'X-Olivares-On-Behalf-Of': 'user:default/jo',
    },
  );
});

test('buildUpstreamHeaders omits the Authorization header when there is no token', () => {
  const h = buildUpstreamHeaders({ tenant: 't1' });
  assert.equal('Authorization' in h, false);
  assert.equal(h['X-Olivares-Tenant'], 't1');
});

test('isCrossOrigin compares origins and rejects malformed URLs', () => {
  assert.equal(
    isCrossOrigin('https://cp.example.com/v1/agents', 'https://cp.example.com/v1/other'),
    false,
  );
  assert.equal(
    isCrossOrigin('https://cp.example.com/v1/agents', 'https://evil.example.net/v1/agents'),
    true,
  );
  assert.equal(isCrossOrigin('https://cp.example.com/v1/agents', 'not-a-url'), true);
});

test('fetchUpstream sets redirect:error, passes AbortSignal, and returns ok response', async () => {
  assert.equal(DEFAULT_UPSTREAM_TIMEOUT_MS, 30_000);
  let seenInit: RequestInit | undefined;

  const res = await fetchUpstream({
    url: 'https://cp.example.com/v1/agents',
    headers: { Accept: 'application/json', Authorization: 'Bearer tok' },
    timeoutMs: 5_000,
    fetchImpl: async (_input, init) => {
      seenInit = init;
      return {
        ok: true,
        status: 200,
        statusText: 'OK',
        redirected: false,
        url: 'https://cp.example.com/v1/agents',
      } as unknown as Response;
    },
  });

  assert.equal(res.status, 200);
  assert.equal(seenInit?.method, 'GET');
  assert.equal(seenInit?.redirect, 'error');
  assert.ok(seenInit?.signal instanceof AbortSignal);
  assert.equal(seenInit?.signal.aborted, false);
});

test('fetchUpstream aborts hung upstream calls via AbortController timeout', async () => {
  let seenSignal: AbortSignal | undefined;

  await assert.rejects(
    () =>
      fetchUpstream({
        url: 'https://cp.example.com/v1/agents',
        headers: { Accept: 'application/json' },
        timeoutMs: 25,
        fetchImpl: (_input, init) =>
          new Promise<Response>((_resolve, reject) => {
            seenSignal = init?.signal ?? undefined;
            seenSignal?.addEventListener('abort', () => {
              reject(seenSignal?.reason ?? new Error('aborted'));
            });
          }),
      }),
    /timed out after 25ms/,
  );

  assert.equal(seenSignal?.aborted, true);
});

test('fetchUpstream rejects 3xx responses and cross-origin redirected responses', async () => {
  await assert.rejects(
    () =>
      fetchUpstream({
        url: 'https://cp.example.com/v1/agents',
        headers: { Accept: 'application/json' },
        fetchImpl: async () =>
          ({
            ok: false,
            status: 307,
            statusText: 'Temporary Redirect',
            redirected: false,
            url: 'https://cp.example.com/v1/agents',
          }) as unknown as Response,
      }),
    /redirect rejected \(307\)/,
  );

  await assert.rejects(
    () =>
      fetchUpstream({
        url: 'https://cp.example.com/v1/agents',
        headers: { Accept: 'application/json' },
        fetchImpl: async () =>
          ({
            ok: true,
            status: 200,
            statusText: 'OK',
            redirected: true,
            url: 'https://attacker.example.org/steal',
          }) as unknown as Response,
      }),
    /cross-origin redirect rejected/,
  );
});
