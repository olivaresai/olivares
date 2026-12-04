// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0
import { createServer, type IncomingMessage, type Server } from "node:http";
import { afterAll, beforeAll, beforeEach } from "vitest";
import type { ClientOptions } from "../src/core.js";

interface Seen {
  method: string;
  url: string;
  headers: IncomingMessage["headers"];
}

let server: Server;
export let endpoint: string;
export const seen: Seen[] = [];
export let rateCalls = 0;

// A CSV file a run wrote, as GET /v1/m/sessions/runs/{ref}/outputs/file serves it: the
// file's bytes. 9007199254740993 is 2**53+1 — the oracle, not filler. A consumer that
// routed this value through a JSON number and an IEEE double would hand back
// 9007199254740992.
// The EXACT production 503 body, byte for byte: the server encodes a map, so
// encoding/json emits the three top-level keys in sorted order and appends a
// newline, and the nested error object carries the same code as its message. A
// shorter invented body would make the control pass against a fixture rather than
// against the engine.
const COMMIT_OUTCOME_UNKNOWN_ENVELOPE =
  '{"code":"commit_outcome_unknown","error":{"code":"commit_outcome_unknown",' +
  '"message":"commit_outcome_unknown"},"verdict":"NO_HE_PODIDO_MIRAR"}\n';
const EVIDENCE_UNAVAILABLE_ENVELOPE =
  '{"code":"evidence_unavailable","error":{"code":"evidence_unavailable",' +
  '"message":"evidence_unavailable"},"verdict":"NO_HE_PODIDO_MIRAR"}\n';

export const OUTPUT_FILE_CSV =
  "cost_center_code,cost_center_name,model,provider,agent," +
  "input_tokens,output_tokens,cost_micro_usd,sample_count\n" +
  "ENG-01,Engineering,claude-opus-5,anthropic,,100,50,9007199254740993,1\n";

beforeAll(async () => {
  server = createServer((req, res) => {
    seen.push({
      method: req.method ?? "",
      url: req.url ?? "",
      headers: req.headers,
    });
    const url = new URL(req.url ?? "/", "http://x");
    const json = (
      status: number,
      payload: unknown,
      headers: Record<string, string | string[]> = {},
    ) => {
      res.writeHead(status, { "Content-Type": "application/json", ...headers });
      res.end(JSON.stringify(payload));
    };
    if (url.pathname === "/v1/agents" && req.method === "GET") {
      if (url.searchParams.get("cursor") === "c1") {
        json(200, { items: [{ id: "c" }], has_more: false });
      } else {
        json(200, {
          items: [{ id: "a" }, { id: "b" }],
          cursor: "c1",
          has_more: true,
        });
      }
    } else if (url.pathname.startsWith("/v1/agents/")) {
      json(
        404,
        { error: { code: "not_found", message: "no such agent" } },
        { "X-Request-ID": "req-42" },
      );
    } else if (url.pathname === "/v1/server-info") {
      json(
        200,
        { version: "test" },
        {
          Deprecation: "@1780272000",
          Sunset: "Thu, 01 Jun 2028 00:00:00 GMT",
          Link: '<https://docs.olivares.invalid/how-to/migrate-example/>; rel="deprecation"',
        },
      );
    } else if (url.pathname === "/v1/tokens" && req.method === "POST") {
      rateCalls++;
      if (rateCalls === 1) {
        json(
          429,
          { error: { code: "rate_limited", message: "slow down" } },
          { "Retry-After": "3" },
        );
      } else {
        json(201, { ok: true });
      }
    } else if (
      url.pathname.startsWith("/v1/tokens/") &&
      req.method === "DELETE"
    ) {
      // Deprecated parameterized route: one notice per ENDPOINT expected.
      json(200, {}, { Deprecation: "@1780272000" });
    } else if (url.pathname === "/metrics") {
      res.writeHead(200, {
        "Content-Type": "text/plain; version=0.0.4; charset=utf-8",
      });
      res.end(
        "# HELP olivares_requests_total Requests.\nolivares_requests_total 42\n",
      );
    } else if (
      url.pathname.startsWith("/v1/m/sessions/runs/") &&
      url.pathname.endsWith("/outputs/file")
    ) {
      // A run's output file: its own bytes on 200, never negotiated.
      res.writeHead(200, {
        "Content-Type": "text/csv; charset=utf-8",
        "Content-Disposition": 'attachment; filename="usage.csv"',
      });
      res.end(OUTPUT_FILE_CSV);
    } else if (
      url.pathname.includes("/grants") &&
      req.method === "GET"
    ) {
      // Exact bytes and NO Retry-After: nothing about an undetermined commit is
      // safe to repeat on a timer.
      res.writeHead(503, { "Content-Type": "application/json; charset=utf-8" });
      res.end(
        url.searchParams.get("state") === "evidence_unavailable"
          ? EVIDENCE_UNAVAILABLE_ENVELOPE
          : COMMIT_OUTCOME_UNKNOWN_ENVELOPE,
      );
    } else if (url.pathname === "/v1/m/sessions/runs/run/cleanup") {
      let body = "";
      req.on("data", (chunk: Buffer) => { body += chunk.toString(); });
      req.on("end", () => json(200, { body }));
    } else if (url.pathname === "/raw-request") {
      json(200, {});
    } else if (url.pathname === "/v1/users" && req.method === "GET") {
      // Hostile shape: a 200 whose body is not a JSON object.
      json(200, [1, 2]);
    } else {
      json(400, { error: { code: "bad_request", message: "nope" } });
    }
  });
  await new Promise<void>((r) => server.listen(0, "127.0.0.1", r));
  const addr = server.address();
  if (addr === null || typeof addr === "string") throw new Error("no port");
  endpoint = `http://127.0.0.1:${addr.port}`;
});

afterAll(() => new Promise<void>((r) => server.close(() => r())));

beforeEach(() => {
  seen.length = 0;
  rateCalls = 0;
});

export function clientOptions(extra: Partial<ClientOptions> = {}): ClientOptions {
  return {
    endpoint,
    token: "olvk_test_secret",
    tenant: "t-default",
    retrySleep: async (ms) => {
      slept.push(ms);
    },
    ...extra,
  };
}

export const slept: number[] = [];
beforeEach(() => {
  slept.length = 0;
});
