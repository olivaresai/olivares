# olivares-client

First-party Python client for the Olivares AI server REST API (`/v1`).
Standard library only; Python ≥ 3.10. Apache-2.0.

From the exported source tree, install with `python3 -m pip install ./clients/python`.

```python
from olivares_client import Client

c = Client("https://olivares.example:8443", token="olvk_...")
info = c.get_v1_server_info()
for agent in c.paginate("/v1/agents"):
    print(agent["id"])
```

The transport core handles auth (opaque bearer tokens), tenancy
(`X-Olivares-Tenant`), the API's single error envelope (`APIError`), cursor
pagination, Retry-After-aware retries for rate-limited calls and the stability
policy's deprecation signal (RFC 9745 `Deprecation` / RFC 8594 `Sunset`
response headers → one `DeprecationWarning` per endpoint, or your
`on_deprecation` callback). The operation layer (`_operations.py`) is generated
from the published OpenAPI snapshot by `task sdk:generate`. Do not edit it.

Ordinary operations accept per-call headers separately from query parameters.
For example, pass `headers={"Idempotency-Key": "reviewed-update"}` when applying
a skills pack update, or `headers={"If-Match": '"3"'}` when replacing an assignment.
The transport retains the client's bearer token and tenant unless you override
their headers explicitly.

Route arguments that collide with method or transport names gain a `_path`
suffix. For example, `c.get_v1_console_sso_tenants_by_tenant("target", tenant="caller")`
uses `target` in the URL and `caller` in the tenant header. The route argument
can also be passed as `tenant_path="target"`. Other working argument names and
positional call forms stay unchanged; an existing route argument with the alias
name causes another `_path` suffix to be added.

Versioning: `olivares_client.API_VERSION` is the API contract major this
client was generated from; the package MAJOR tracks it from GA on. Governing
policy: <https://olivares.ai/docs>.

Tests: `python3 -m unittest discover -s tests` (or `task sdk:test:python`).
