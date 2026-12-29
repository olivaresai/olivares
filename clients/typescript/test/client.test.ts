// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

// Smoke tests for the TypeScript client against a local fake control plane
// (node:http). Run from clients/typescript: pnpm test
// (`task sdk:test:ts` from the repo root.)

import { clientOptions, endpoint, OUTPUT_FILE_CSV, rateCalls, seen, slept } from "./http-fixture.js";
import { describe, expect, it } from "vitest";
import {
  APIError,
  type AuthCapabilityQuestions,
  type AuthCapabilityResult,
  type AuthCapabilityResults,
  Client,
  type DeprecationNotice,
  type JsonInput,
} from "../src/index.js";
// The communication writes are Olivares AI Engineer's: this client is generated from the Community
// documents, which leave them out, so the package root exports none of their bodies or results. The typecheck of the
// test project (tsconfig.test.json) is the assertion: the import is an error, and the directive requires one.
// @ts-expect-error SessionsCommunicationMessageSendBody is an Engineer write, not part of the Community client.
import type { SessionsCommunicationMessageSendBody as _EngineerWrite } from "../src/index.js";

function newClient(extra: Partial<ConstructorParameters<typeof Client>[0]> = {}) {
  return new Client(clientOptions(extra));
}

class RawRequestClient extends Client {
  sendRaw(body: Uint8Array | undefined, contentType: string) {
    return this.doReqRawWithType(
      "POST",
      "/raw-request",
      "/raw-request",
      body,
      contentType,
    );
  }

  sendLegacyOctetStream(body: Uint8Array) {
    return this.doReqRaw("PUT", "/raw-request", "/raw-request", body);
  }
}

class JsonRequestClient extends Client {
  sendRequired(body: JsonInput) {
    return this.doJsonRequired("POST", "/required", "/required", body);
  }

  sendOptional(body?: JsonInput) {
    return this.do("POST", "/optional", "/optional", body);
  }
}
describe("request shape", () => {
  it("keeps cleanup bodyless calls and per-call options", async () => {
    const c = newClient();
    expect(await c.postV1MSessionsRunsByRefCleanup("run")).toEqual({ body: "" });
    const opts = { tenant: "override", query: { probe: "yes" }, headers: { "X-Probe": "yes" } };
    expect(await c.postV1MSessionsRunsByRefCleanup("run", opts)).toEqual({ body: "" });
    expect(await c.postV1MSessionsRunsByRefCleanupWithBody("run", { force: true }, opts))
      .toEqual({ body: '{"force":true}' });
    for (const request of seen.slice(1)) {
      expect(request.method).toBe("POST");
      expect(request.url).toBe("/v1/m/sessions/runs/run/cleanup?probe=yes");
      expect(request.headers["x-olivares-tenant"]).toBe("override");
      expect(request.headers["x-probe"]).toBe("yes");
    }
  });

  it("sends auth, tenant override, UA and query", async () => {
    const c = newClient();
    const out = await c.getV1Agents({
      query: { limit: "5" },
      tenant: "t-override",
    });
    expect((out.items as { id: string }[]).map((i) => i.id)).toEqual([
      "a",
      "b",
    ]);
    const r = seen[0];
    expect(r.url).toBe("/v1/agents?limit=5");
    expect(r.headers.authorization).toBe("Bearer olvk_test_secret");
    expect(r.headers["x-olivares-tenant"]).toBe("t-override");
    expect(r.headers["user-agent"]).toContain("olivares-client-ts/");
    expect(r.headers["user-agent"]).toContain("(api v1)");
  });

  // The API has repeatable query parameters (GET /v1/audit's exclude_action, the
  // first of them). An array must become N occurrences: handed straight to
  // URLSearchParams it becomes ONE comma-joined value, which a server reading a
  // repeatable filter takes as a single value and matches nothing.
  it("repeats an array query param instead of comma-joining it", async () => {
    const c = newClient();
    await c.getV1Agents({ query: { limit: "5", tag: ["a", "b"] } });
    expect(seen[0].url).toBe("/v1/agents?limit=5&tag=a&tag=b");
  });

  it("escapes path params in generated operations", async () => {
    const c = newClient();
    await expect(c.getV1AgentsById("a/b c")).rejects.toThrow(APIError);
    expect(seen[0].url).toBe("/v1/agents/a%2Fb%20c");
  });

  it("preserves the declared raw request Content-Type", async () => {
    const c = new RawRequestClient({ endpoint, token: "olvk_test_secret" });
    await c.sendRaw(new TextEncoder().encode("{}\n"), "application/x-ndjson");
    expect(seen.at(-1)?.headers["content-type"]).toBe("application/x-ndjson");

    await c.sendLegacyOctetStream(new TextEncoder().encode("raw"));
    expect(seen.at(-1)?.headers["content-type"]).toBe(
      "application/octet-stream",
    );

    await c.sendRaw(undefined, "application/x-ndjson");
    expect(seen.at(-1)?.headers["content-type"]).toBeUndefined();
  });

  it("sends required JSON null but omits optional undefined", async () => {
    const requests: RequestInit[] = [];
    const c = new JsonRequestClient({
      endpoint: "https://olivares.invalid",
      fetch: async (_input, init) => {
        requests.push(init ?? {});
        return new Response("{}", {
          status: 200,
          headers: { "Content-Type": "application/json" },
        });
      },
    });

    const validInputs: JsonInput[] = [null, true, 1, "scalar", [null]];
    expect(validInputs).toHaveLength(5);
    await c.sendRequired(null);
    await c.sendOptional(undefined);

    expect(requests[0].body).toBe("null");
    expect(
      (requests[0].headers as Record<string, string>)["Content-Type"],
    ).toBe("application/json");
    expect(requests[1].body).toBeUndefined();
    expect(
      (requests[1].headers as Record<string, string>)["Content-Type"],
    ).toBeUndefined();
  });
});

describe("error envelope", () => {
  it("maps the single envelope to APIError", async () => {
    const c = newClient();
    const err = await c.getV1AgentsById("missing").catch((e: unknown) => e);
    expect(err).toBeInstanceOf(APIError);
    const ae = err as APIError;
    expect([ae.status, ae.code, ae.requestId]).toEqual([
      404,
      "not_found",
      "req-42",
    ]);
    expect(ae.message).toContain("no such agent");
  });
});

describe("retry policy", () => {
  it("retries 429 honouring Retry-After as the lower bound", async () => {
    const c = newClient();
    const out = await c.postV1Tokens({ name: "ci" });
    expect(out.ok).toBe(true);
    expect(rateCalls).toBe(2);
    expect(slept).toEqual([3000]);
  });

  it("never retries a 400", async () => {
    const c = newClient();
    await expect(c.postV1Memberships({})).rejects.toThrow(APIError);
    expect(seen.length).toBe(1);
  });


});

describe("stability policy signal", () => {
  it("surfaces deprecation headers once per endpoint", async () => {
    const notices: DeprecationNotice[] = [];
    const c = newClient({ onDeprecation: (n) => notices.push(n) });
    await c.getV1ServerInfo();
    await c.getV1ServerInfo();
    expect(notices).toEqual([
      {
        method: "GET",
        path: "/v1/server-info",
        deprecation: "@1780272000",
        sunset: "Thu, 01 Jun 2028 00:00:00 GMT",
        link: "https://docs.olivares.invalid/how-to/migrate-example/",
      },
    ]);
  });

  it("dedups per route template, not per resource", async () => {
    const notices: DeprecationNotice[] = [];
    const c = newClient({ onDeprecation: (n) => notices.push(n) });
    await c.deleteV1TokensById("tok_001");
    await c.deleteV1TokensById("tok_002");
    expect(notices).toHaveLength(1);
    expect(notices[0].path).toBe("/v1/tokens/tok_001");
  });
});

describe("response shape", () => {
  it("returns the raw body for non-JSON operations", async () => {
    const c = newClient();
    const text = await c.getMetrics();
    expect(text).toContain("olivares_requests_total 42");
    expect(seen[0].headers.accept).not.toBe("application/json");
  });

  it("returns the bytes of a downloaded file, which its text form does not keep", async () => {
    const file = Uint8Array.of(0xff, 0xfe, 0x00, 0x80);
    const c = newClient({
      fetch: async (url) => {
        expect(String(url)).toBe(`${endpoint}/v1/console/dr/backups/backup-1/download`);
        return new Response(file, { headers: { "Content-Type": "application/octet-stream" } });
      },
    });
    const bytes = await c.getV1ConsoleDrBackupsByIdDownloadBytes("backup-1");
    expect(Array.from(bytes)).toEqual([0xff, 0xfe, 0x00, 0x80]);
    const text = await c.getV1ConsoleDrBackupsByIdDownload("backup-1");
    expect(Array.from(new TextEncoder().encode(text))).not.toEqual(Array.from(bytes));
  });

  it("reports a refused download as an APIError", async () => {
    const c = newClient({
      fetch: async () => new Response('{"error":{"code":"not_found","message":"no such backup"}}', { status: 404 }),
    });
    await expect(c.getV1ConsoleDrBackupsByIdDownloadBytes("backup-1"))
      .rejects.toMatchObject({ status: 404, code: "not_found" });
  });

  it("consumes a CSV 200 through a generated raw operation", async () => {
    // ⛔ While a document declared a CSV 200 an application/json object the emitter
    // produced `Promise<Json>` + this.do, and core.ts ran JSON.parse over the CSV: a
    // valid 200 raised APIError(bad_response) in every generated TypeScript client.
    // The assertion is on the OPERATION — doRaw itself was always right.
    const c = newClient();
    const text = await c.getV1MSessionsRunsByRefOutputsFile(
      "01a084d5-988c-7e46-b396-5cff04bf2793",
    );
    expect(text).toBe(OUTPUT_FILE_CSV);
    expect(text).toContain("9007199254740993");
    expect(seen[0].url).toBe(
      "/v1/m/sessions/runs/01a084d5-988c-7e46-b396-5cff04bf2793/outputs/file",
    );
    // A CSV-only route must not demand JSON: the server does not negotiate.
    expect(seen[0].headers.accept).not.toBe("application/json");
  });

  it("rejects a 200 whose body is not a JSON object", async () => {
    const c = newClient();
    const err = await c.getV1Users().catch((e: unknown) => e);
    expect(err).toBeInstanceOf(APIError);
    expect((err as APIError).code).toBe("bad_response");
  });
});

describe("pagination", () => {
  it("follows the items/cursor/has_more envelope", async () => {
    const c = newClient();
    const ids: string[] = [];
    for await (const item of c.paginate("/v1/agents")) {
      ids.push(item.id as string);
    }
    expect(ids).toEqual(["a", "b", "c"]);
  });
});

describe("construction", () => {
  it("rejects a non-absolute endpoint", () => {
    expect(() => new Client({ endpoint: "not-a-url" })).toThrow();
  });
});

describe("capability projection, schema 2", () => {
  // docs/contracts/CAPABILITY-PROJECTION.md: one positive with its budget, one
  // concealed non-verdict without one, one surface admission.
  const published: AuthCapabilityResults = {
    schema_version: 2,
    results: [
      {
        id: "sheet",
        kind: "operation",
        state: "allowed",
        code: "authorized",
        observed_at: "2026-09-07T10:00:00.250Z",
        refresh_after_ms: 30000,
      },
      {
        id: "held",
        kind: "operation",
        state: "undisclosed",
        code: "not_disclosed",
        observed_at: "2026-09-07T10:00:00Z",
      },
      {
        id: "list",
        kind: "surface",
        state: "reachable",
        code: "admitted",
        observed_at: "2026-09-07T10:00:00.100Z",
        refresh_after_ms: 12000,
      },
    ],
  };

  it("round-trips the generated DTO family through the package root", async () => {
    const requests: { url: string; init: RequestInit }[] = [];
    const c = new Client({
      endpoint: "https://olivares.invalid",
      token: "olvk_test_secret",
      fetch: async (input, init) => {
        requests.push({ url: String(input), init: init ?? {} });
        return new Response(JSON.stringify(published), {
          status: 200,
          headers: {
            "Content-Type": "application/json",
            "Cache-Control": "no-store",
          },
        });
      },
    });
    const workspace = "00000000-0000-4000-8000-000000000010";
    const body: AuthCapabilityQuestions = {
      schema_version: 2,
      questions: [
        {
          id: "sheet",
          kind: "operation",
          operation: "GET /v1/workspaces/{id}",
          workspace_id: workspace,
          selectors: { path: { id: "00000000-0000-4000-8000-000000000001" } },
        },
        {
          id: "held",
          kind: "operation",
          operation: "POST /v1/m/sessions/runs",
          workspace_id: workspace,
          selectors: {
            body: { channel_id: "00000000-0000-4000-8000-000000000002" },
          },
        },
        {
          id: "list",
          kind: "surface",
          operation: "GET /v1/workspaces",
          workspace_id: workspace,
        },
      ],
    };
    const out: AuthCapabilityResults = await c.postV1AuthCapabilities({ body });

    expect(requests).toHaveLength(1);
    expect(requests[0].url).toBe(
      "https://olivares.invalid/v1/auth/capabilities",
    );
    expect(requests[0].init.method).toBe("POST");
    expect(
      (requests[0].init.headers as Record<string, string>)["Content-Type"],
    ).toBe("application/json");
    const wire = JSON.parse(String(requests[0].init.body)) as Record<
      string,
      unknown
    >;
    expect(wire.schema_version).toBe(2);
    expect(wire.questions).toEqual(body.questions);

    expect(out.schema_version).toBe(2);
    expect(out.results.map((r) => [r.id, r.state, r.code])).toEqual([
      ["sheet", "allowed", "authorized"],
      ["held", "undisclosed", "not_disclosed"],
      ["list", "reachable", "admitted"],
    ]);
    const positive: AuthCapabilityResult = out.results[0];
    const concealed: AuthCapabilityResult = out.results[1];
    expect(positive.refresh_after_ms).toBe(30000);
    // The non-verdict carries no budget at all: absent, not zero.
    expect("refresh_after_ms" in concealed).toBe(false);
    expect(concealed.observed_at).toBe("2026-09-07T10:00:00Z");
    // Re-serializing the typed result reproduces the wire exactly.
    expect(JSON.parse(JSON.stringify(out))).toEqual(published);
  });
});

it("preserves cleanup options without a request body", async () => {
  const requests: { url: string; headers: Headers; body: unknown }[] = [];
  const c = new Client({
    endpoint: "http://127.0.0.1:1",
    tenant: "default-tenant",
    fetch: async (url, init) => {
      requests.push({
        url: String(url),
        headers: new Headers(init?.headers),
        body: init?.body,
      });
      return new Response("{}", { headers: { "Content-Type": "application/json" } });
    },
  });
  await c.postV1MSessionsRunsByRefCleanup("run");
  await c.postV1MSessionsRunsByRefCleanup("run", {
    tenant: "requested-tenant",
    headers: { "X-Probe": "kept" },
    query: { probe: "kept" },
  });
  expect(requests).toHaveLength(2);
  expect(requests[0].body).toBeUndefined();
  expect(requests[0].headers.get("X-Olivares-Tenant")).toBe("default-tenant");
  expect(requests[1].url).toBe(
    "http://127.0.0.1:1/v1/m/sessions/runs/run/cleanup?probe=kept",
  );
  expect(requests[1].headers.get("X-Olivares-Tenant")).toBe("requested-tenant");
  expect(requests[1].headers.get("X-Probe")).toBe("kept");
  expect(requests[1].body).toBeUndefined();
});

it("sends cleanup body separately from request options", async () => {
  const requests: { headers: Headers; body: unknown }[] = [];
  const c = new Client({
    endpoint: "http://127.0.0.1:1",
    tenant: "default-tenant",
    fetch: async (_url, init) => {
      requests.push({ headers: new Headers(init?.headers), body: init?.body });
      return new Response("{}", { headers: { "Content-Type": "application/json" } });
    },
  });
  await c.postV1MSessionsRunsByRefCleanupWithBody(
    "run",
    { discard_worktree: true },
    { tenant: "requested-tenant" },
  );
  await c.postV1MSessionsRunsByRefCleanupWithBody("run", undefined);
  expect(requests[0].headers.get("X-Olivares-Tenant")).toBe("requested-tenant");
  expect(JSON.parse(String(requests[0].body))).toEqual({ discard_worktree: true });
  expect(requests[1].body).toBeUndefined();
});

describe("request timeout and AbortSignal", () => {
  it("rejects non-positive or non-finite timeoutMs at construction and per-call", async () => {
    for (const bad of [0, -1, Number.NaN, Number.POSITIVE_INFINITY]) {
      expect(() => new Client({ endpoint: "http://127.0.0.1:1", timeoutMs: bad })).toThrow(RangeError);
    }
    const c = new Client({
      endpoint: "http://127.0.0.1:1",
      fetch: async () => new Response("{}", { headers: { "Content-Type": "application/json" } }),
    });
    await expect(c.getV1ServerInfo({ timeoutMs: 0 })).rejects.toThrow(RangeError);
    await expect(c.getV1ServerInfo({ timeoutMs: -5 })).rejects.toThrow(RangeError);
  });

  it("aborts stalled fetches after timeoutMs with TimeoutError and does not retry", async () => {
    let calls = 0;
    const c = new Client({
      endpoint: "http://127.0.0.1:1",
      timeoutMs: 25,
      maxRetries: 2,
      fetch: (_url, init) => {
        calls++;
        return new Promise<Response>((_resolve, reject) => {
          const sig = init?.signal;
          if (!sig) {
            reject(new Error("missing signal"));
            return;
          }
          if (sig.aborted) {
            reject(sig.reason);
            return;
          }
          sig.addEventListener("abort", () => reject(sig.reason), { once: true });
        });
      },
    });
    const err = await c.getV1ServerInfo().catch((e: unknown) => e);
    expect(err).toBeInstanceOf(DOMException);
    expect((err as DOMException).name).toBe("TimeoutError");
    expect(calls).toBe(1);
  });

  it("composes caller-provided AbortSignal with the request timeout", async () => {
    const caller = new AbortController();
    const reason = new Error("caller-cancelled");
    const c = new Client({
      endpoint: "http://127.0.0.1:1",
      timeoutMs: 5_000,
      fetch: (_url, init) =>
        new Promise<Response>((_resolve, reject) => {
          const sig = init?.signal;
          if (!sig) {
            reject(new Error("missing signal"));
            return;
          }
          if (sig.aborted) {
            reject(sig.reason);
            return;
          }
          sig.addEventListener("abort", () => reject(sig.reason), { once: true });
        }),
    });
    const pending = c.getV1ServerInfo({ signal: caller.signal });
    caller.abort(reason);
    await expect(pending).rejects.toBe(reason);

    const preAborted = new AbortController();
    preAborted.abort(reason);
    await expect(c.getV1ServerInfo({ signal: preAborted.signal })).rejects.toBe(reason);
  });
});
