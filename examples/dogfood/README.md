# Dogfood source configuration (redacted template)

This directory is **not a runnable example**, and that is why it has no smoke test: it is the
shape of the source configuration Olivares AI runs against its own infrastructure, with every
credential replaced by a `REPLACE_WITH_…` placeholder or a `vault:` reference.

It ships because the shape is useful: it shows how a streaming observer source (`claude`,
listening on OTLP gRPC/HTTP and `/hooks`) and a polled API source (`claude-api`, reading
usage/cost via `admin_key`) are declared together in one `OLIVARES_SOURCES_CONFIG` file alongside
the top-level `identity`, `documents`, `roster_sync_seconds`, and `connector_trust` fields, which
the four runnable examples do not. It is listed here rather than in the
`## Runnable examples (with CI smoke tests)` table of [`../README.md`](../README.md), whose rows
each have a smoke test behind them.

Copy it, replace the placeholders, and point `olivares` at it. Nothing in it resolves as it stands.
