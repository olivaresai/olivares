// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

// Transport core for the Olivares AI TypeScript client: endpoint/auth/
// tenancy wiring for the opaque bearer tokens (olvs_/olvk_), the single error
// envelope mapped to APIError, cursor pagination, Retry-After-aware retries
// for rate-limited calls, and surfacing of the stability policy's deprecation
// signal (RFC 9745 Deprecation / RFC 8594 Sunset response headers), once per
// endpoint. Runtime-dependency-free (global fetch), by design.

import { API_VERSION } from "./version.gen.js";

/** Generic representation used by the thin SDK for published JSON schemas. */
export type Json = Record<string, unknown>;

/** Any JSON request value. Objects retain the SDK's historically permissive
 * value shape; top-level null, scalars and arrays are represented explicitly. */
export type JsonInput = Json | null | boolean | number | string | JsonInput[];

/** The SDK version. Its major follows the API contract major (API_VERSION). */
export const VERSION = "1.0.0";

/** One deprecated-endpoint signal, parsed from the policy's headers. */
export interface DeprecationNotice {
  method: string;
  /** The request path (concrete, not the route template). */
  path: string;
  /** Raw Deprecation value, e.g. "@1780272000". */
  deprecation: string;
  /** Raw Sunset value (HTTP-date), "" if not yet scheduled. */
  sunset: string;
  /** Migration-guide URL from Link rel="deprecation", if any. */
  link: string;
}

/** The API's single error envelope ({"error":{code,message}}) plus transport
 * context. `code` values are part of the stable contract. */
export class APIError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
    readonly requestId: string,
    readonly retryAfterSeconds: number,
  ) {
    super(`${message} (${code} ${status}, request ${requestId})`);
    this.name = "APIError";
  }
}

/**
 * The engine's answer when it issued COMMIT and never learned whether the database
 * applied it. The write MAY be durable, which is why the client never retries it
 * automatically: even on a GET a retry re-runs a governed read that commits its own
 * audit act, so one uncertain write becomes two acts for one intention. What to do
 * next is the caller's decision, and it is usually to READ the resource under the
 * same authority rather than to re-send.
 */
export const COMMIT_OUTCOME_UNKNOWN = "commit_outcome_unknown";

/** Default per-attempt request timeout in milliseconds (matches Go/Python/Java SDKs). */
export const DEFAULT_TIMEOUT_MS = 30_000;

export interface ClientOptions {
  /** Absolute base URL, e.g. "https://olivares.example:8443". */
  endpoint: string;
  /** Opaque bearer token (olvs_ session or olvk_ API key). */
  token?: string;
  /** Default X-Olivares-Tenant; override per call via RequestOptions. */
  tenant?: string;
  /** Retries for retryable statuses (429 always, 503 for GET). Default 2.
   * {@link COMMIT_OUTCOME_UNKNOWN} is never retried whatever this is set to: that
   * code means the engine issued a write and never learned whether the database
   * applied it, so a second attempt can produce a second durable effect. */
  maxRetries?: number;
  /** Per-attempt request timeout in milliseconds. Default 30_000 (30s). */
  timeoutMs?: number;
  /** Replace the transport (custom TLS dispatch, proxies, test fakes). */
  fetch?: typeof fetch;
  /** Replaces the default deprecation handler (a console.warn); called at
   * most once per METHOD+path per client. */
  onDeprecation?: (n: DeprecationNotice) => void;
  /** Retry wait seam (tests inject a recorder). */
  retrySleep?: (ms: number) => Promise<void>;
  /** Prefixed to the SDK User-Agent. */
  userAgent?: string;
}

export interface RequestOptions {
  /** Query parameters. An array value is a REPEATED parameter — one occurrence per
   *  entry — which is how the API expresses a repeatable filter such as
   *  /v1/audit's exclude_action. */
  query?: Record<string, string | string[]>;
  /** Additional operation headers. Generated typed methods populate declared
   * conditional and idempotency headers through this field. */
  headers?: Record<string, string>;
  /** Per-call tenant override. */
  tenant?: string;
  /** Per-call abort signal, composed with the request timeout. */
  signal?: AbortSignal;
  /** Per-call request timeout in milliseconds; overrides ClientOptions.timeoutMs. */
  timeoutMs?: number;
}

const asText = (resp: Response) => resp.text();

const sleep = (ms: number) => new Promise<void>((r) => setTimeout(r, ms));

function validateTimeoutMs(value: number, label: string): number {
  if (typeof value !== "number" || !Number.isFinite(value) || value <= 0) {
    throw new RangeError(`olivares: ${label} must be a positive finite number`);
  }
  return value;
}

/** Compose a per-attempt timeout with an optional caller-provided AbortSignal. */
function createAttemptSignal(
  timeoutMs: number,
  callerSignal?: AbortSignal,
): { signal: AbortSignal; cleanup: () => void } {
  const controller = new AbortController();
  if (callerSignal?.aborted) {
    controller.abort(callerSignal.reason);
    return { signal: controller.signal, cleanup: () => {} };
  }
  const onCallerAbort = () => {
    controller.abort(callerSignal?.reason);
  };
  callerSignal?.addEventListener("abort", onCallerAbort, { once: true });
  const timer = setTimeout(() => {
    controller.abort(
      new DOMException(
        `olivares: request timed out after ${timeoutMs}ms`,
        "TimeoutError",
      ),
    );
  }, timeoutMs);
  return {
    signal: controller.signal,
    cleanup: () => {
      clearTimeout(timer);
      callerSignal?.removeEventListener("abort", onCallerAbort);
    },
  };
}

/** Extract the rel="deprecation" target from a Link header value. */
function deprecationLink(link: string | null): string {
  if (!link) return "";
  for (const part of link.split(",")) {
    if (!part.includes('rel="deprecation"')) continue;
    const m = part.match(/<([^>]*)>/);
    if (m) return m[1];
  }
  return "";
}

export class ClientCore {
  private readonly endpoint: string;
  private readonly opts: ClientOptions;
  private readonly timeoutMs: number;
  private readonly userAgent: string;
  private readonly depSeen = new Set<string>();

  constructor(opts: ClientOptions) {
    const u = new URL(opts.endpoint); // throws on a non-absolute endpoint
    this.endpoint = u.toString().replace(/\/$/, "");
    this.opts = opts;
    this.timeoutMs = opts.timeoutMs !== undefined
      ? validateTimeoutMs(opts.timeoutMs, "timeoutMs")
      : DEFAULT_TIMEOUT_MS;
    const ua = `olivares-client-ts/${VERSION} (api ${API_VERSION})`;
    this.userAgent = opts.userAgent ? `${opts.userAgent} ${ua}` : ua;
  }

  /** One JSON operation. `route` is the spec path template (e.g.
   * /v1/agents/{id}) — the deprecation-dedup key; `path` is the concrete
   * escaped request path. */
  protected do(
    method: string,
    route: string,
    path: string,
    body?: JsonInput,
    opts?: RequestOptions,
  ): Promise<Json> {
    return this.executeJson(method, route, path, body, undefined, opts);
  }

  /** Execute a required JSON request. `null` is a present JSON value; only
   * `undefined` means absent on the optional/legacy `do` seam. */
  protected doJsonRequired(
    method: string,
    route: string,
    path: string,
    body: JsonInput,
    opts?: RequestOptions,
  ): Promise<Json> {
    return this.executeJson(method, route, path, body, undefined, opts);
  }

  /** Compatibility seam for operation layers generated before request media
   * types were preserved. Those operations were octet-stream only. */
  protected doReqRaw(
    method: string,
    route: string,
    path: string,
    body: Uint8Array | undefined,
    opts?: RequestOptions,
  ): Promise<Json> {
    return this.doReqRawWithType(method, route, path, body, "application/octet-stream", opts);
  }

  /** Send raw request bytes under the operation's exact declared media type. */
  protected doReqRawWithType(
    method: string,
    route: string,
    path: string,
    body: Uint8Array | undefined,
    contentType: string,
    opts?: RequestOptions,
  ): Promise<Json> {
    return this.executeJson(method, route, path, body, contentType, opts);
  }

  private async executeJson(
    method: string,
    route: string,
    path: string,
    body: JsonInput | Uint8Array | undefined,
    rawRequestContentType: string | undefined,
    opts?: RequestOptions,
  ): Promise<Json> {
    const raw = await this.execute(method, route, path, true, body, rawRequestContentType, opts, asText);
    if (raw.trim() === "") return {};
    let parsed: unknown;
    try {
      parsed = JSON.parse(raw);
    } catch {
      parsed = undefined;
    }
    if (parsed === null || typeof parsed !== "object" || Array.isArray(parsed)) {
      throw new APIError(0, "bad_response", `response is not a JSON object (${method} ${path})`, "", 0);
    }
    return parsed as Json;
  }

  /** An operation whose success body is NOT JSON (e.g. /metrics); errors still
   * arrive in the JSON envelope and throw APIError. */
  protected doRaw(
    method: string,
    route: string,
    path: string,
    opts?: RequestOptions,
  ): Promise<string> {
    return this.execute(method, route, path, false, undefined, undefined, opts, asText);
  }

  /** As {@link doRaw}, for an answer that is a file: its bytes, as the server sent them. */
  protected doBytes(
    method: string,
    route: string,
    path: string,
    opts?: RequestOptions,
  ): Promise<Uint8Array> {
    return this.execute(method, route, path, false, undefined, undefined, opts,
      async (resp) => new Uint8Array(await resp.arrayBuffer()));
  }

  /** The policy-aware retry loop: 429 is always retryable (the limiter rejects
   * before execution and Retry-After is a safe lower bound), 503 only for GET,
   * and {@link COMMIT_OUTCOME_UNKNOWN} never, on any method. Everything else
   * surfaces. */
  private async execute<T>(
    method: string,
    route: string,
    path: string,
    wantJson: boolean,
    body: JsonInput | Uint8Array | undefined,
    rawRequestContentType: string | undefined,
    opts: RequestOptions | undefined,
    read: (resp: Response) => Promise<T>,
  ): Promise<T> {
    const maxRetries = this.opts.maxRetries ?? 2;
    const wait = this.opts.retrySleep ?? sleep;
    for (let attempt = 0; ; attempt++) {
      try {
        return await this.once(method, route, path, wantJson, body, rawRequestContentType, opts, read);
      } catch (err) {
        if (!(err instanceof APIError) || attempt >= maxRetries) throw err;
        const retryable =
          err.code !== COMMIT_OUTCOME_UNKNOWN &&
          (err.status === 429 || (err.status === 503 && method === "GET"));
        if (!retryable) throw err;
        if (opts?.signal?.aborted) throw opts.signal.reason;
        const ms =
          err.retryAfterSeconds > 0
            ? err.retryAfterSeconds * 1000
            : (attempt + 1) * 500;
        await wait(ms);
      }
    }
  }

  private async once<T>(
    method: string,
    route: string,
    path: string,
    wantJson: boolean,
    body: JsonInput | Uint8Array | undefined,
    rawRequestContentType: string | undefined,
    opts: RequestOptions | undefined,
    read: (resp: Response) => Promise<T>,
  ): Promise<T> {
    let url = this.endpoint + path;
    if (opts?.query && Object.keys(opts.query).length > 0) {
      // Built entry by entry rather than handed to the URLSearchParams constructor:
      // given an array that constructor stringifies it into ONE comma-joined value,
      // which a server reading a repeatable parameter takes as a single value and
      // matches nothing.
      const params = new URLSearchParams();
      for (const [key, value] of Object.entries(opts.query)) {
        if (Array.isArray(value)) {
          for (const entry of value) params.append(key, entry);
        } else {
          params.set(key, value);
        }
      }
      const qs = params.toString();
      if (qs) url += "?" + qs;
    }
    const headers: Record<string, string> = {
      "User-Agent": this.userAgent,
    };
    if (wantJson) headers["Accept"] = "application/json";
    if (body !== undefined)
      headers["Content-Type"] = rawRequestContentType ?? "application/json";
    if (this.opts.token) headers["Authorization"] = `Bearer ${this.opts.token}`;
    const tenant = opts?.tenant ?? this.opts.tenant;
    if (tenant) headers["X-Olivares-Tenant"] = tenant;
    for (const [key, value] of Object.entries(opts?.headers ?? {})) {
      headers[key] = value;
    }

    const doFetch = this.opts.fetch ?? fetch;
    const timeoutMs = opts?.timeoutMs !== undefined
      ? validateTimeoutMs(opts.timeoutMs, "timeoutMs")
      : this.timeoutMs;
    const { signal, cleanup } = createAttemptSignal(timeoutMs, opts?.signal);
    const origin = new URL(this.endpoint).origin;
    let requestMethod = method;
    let requestBody = body === undefined ? undefined
      : rawRequestContentType !== undefined
        ? new Uint8Array(body as Uint8Array) as unknown as BodyInit
        : JSON.stringify(body);
    try {
      let resp: Response;
      for (let redirects = 0; ; redirects++) {
        // Always use redirect: "manual" across every runtime (Node, Deno, Bun,
        // and browsers). Using redirect: "follow" in browsers would execute a
        // cross-origin redirect (sending custom headers such as X-Olivares-Tenant
        // or CSRF headers) before JS can inspect resp.url. Under "manual",
        // browsers return an opaqueredirect without contacting the redirect
        // target, which we refuse fail-closed below; server runtimes expose
        // Location so same-origin redirects still work while cross-origin
        // redirects are refused before a second request is ever issued.
        resp = await doFetch(url, {
          method: requestMethod,
          headers,
          body: requestBody,
          redirect: "manual",
          signal,
        });
        if (resp.type === "opaqueredirect") {
          await resp.body?.cancel().catch(() => {});
          throw new TypeError("olivares: this runtime hides the address of the redirect; set the client's base URL to the server's final address");
        }
        if (resp.redirected) {
          const finalOrigin = new URL(resp.url).origin;
          if (finalOrigin !== origin) {
            // Release the response without letting cancellation mask the diagnosis.
            await resp.body?.cancel().catch(() => {});
            throw new Error(`olivares: the server redirected to ${finalOrigin}; set the client's base URL to it`);
          }
        }
        const location = resp.headers.get("Location");
        if (![301, 302, 303, 307, 308].includes(resp.status) || location === null) break;
        await resp.body?.cancel().catch(() => {});
        const next = new URL(location, url);
        if (next.origin !== origin || next.username || next.password) {
          throw new Error(`olivares: the server redirected to ${next.origin}; set the client's base URL to it`);
        }
        if (redirects === 20) throw new TypeError("olivares: too many redirects");
        // Fetch's method/body rules: POST becomes GET on 301/302; 303 changes
        // every method except GET/HEAD. 307/308 keep the body only on this origin.
        if (((resp.status === 301 || resp.status === 302) && requestMethod === "POST")
          || (resp.status === 303 && requestMethod !== "GET" && requestMethod !== "HEAD")) {
          requestMethod = "GET";
          requestBody = undefined;
          for (const name of Object.keys(headers)) {
            if (["content-encoding", "content-language", "content-location", "content-type", "content-length"].includes(name.toLowerCase())) {
              delete headers[name];
            }
          }
        }
        url = next.href;
      }
      this.noticeDeprecation(method, route, path, resp.headers);

      if (resp.ok) return await read(resp);
      const raw = await resp.text();
      let code = `http_${resp.status}`;
      let message = raw.trim();
      try {
        const envelope = JSON.parse(raw) as { error?: { code?: string; message?: string } };
        if (envelope.error?.code) {
          code = envelope.error.code;
          message = envelope.error.message ?? "";
        }
      } catch {
        // non-envelope body: keep the raw text as the message
      }
      const retryAfter = parseInt(resp.headers.get("Retry-After") ?? "", 10);
      throw new APIError(
        resp.status,
        code,
        message,
        resp.headers.get("X-Request-ID") ?? "",
        Number.isFinite(retryAfter) && retryAfter > 0 ? retryAfter : 0,
      );
    } finally {
      cleanup();
    }
  }

  /** Dedup per ENDPOINT (the route template, matching the server-side
   * declaration): a deprecated /v1/agents/{id} warns once, not once per agent,
   * and the set stays bounded by the published surface. */
  private noticeDeprecation(method: string, route: string, path: string, headers: Headers) {
    const dep = headers.get("Deprecation");
    if (!dep) return;
    const key = `${method} ${route}`;
    if (this.depSeen.has(key)) return;
    this.depSeen.add(key);
    const notice: DeprecationNotice = {
      method,
      path,
      deprecation: dep,
      sunset: headers.get("Sunset") ?? "",
      link: deprecationLink(headers.get("Link")),
    };
    if (this.opts.onDeprecation) {
      this.opts.onDeprecation(notice);
      return;
    }
    console.warn(
      `olivares: ${method} ${path} is deprecated (${notice.deprecation}` +
        (notice.sunset ? `, sunset ${notice.sunset}` : "") +
        (notice.link ? `); see ${notice.link}` : ")"),
    );
  }

  /** Iterate a cursor-paginated collection endpoint (the items/cursor/has_more
   * envelope), yielding each item until exhaustion. */
  async *paginate(path: string, opts?: RequestOptions): AsyncGenerator<Json> {
    let cursor = "";
    for (;;) {
      const query = { ...(opts?.query ?? {}) };
      if (cursor) query["cursor"] = cursor;
      const page = await this.do("GET", path, path, undefined, { ...opts, query });
      for (const item of (page["items"] as Json[] | undefined) ?? []) yield item;
      cursor = typeof page["cursor"] === "string" ? page["cursor"] : "";
      if (page["has_more"] !== true || cursor === "") return;
    }
  }
}
