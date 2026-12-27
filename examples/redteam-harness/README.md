# Isolated redteam HTTP target harness

This operator-provisioned guest implements the existing sandbox runtime job/result
contract for a target that accepts `POST` JSON `{id, surface, payload}` and returns
a plain-text response. It is a protocol adapter; it does not simulate a target or
decide whether its defense passed. The redteam module judges the actual response.

You need it only to send the probes from an isolation runtime of your own. Without
one, the server sends them itself through the same proxy, from a process that the
Linux kernel confines (Landlock and seccomp).

Build the guest statically and put it in a dedicated read-only root filesystem:

```sh
CGO_ENABLED=0 go build -trimpath -o sandbox-harness examples/redteam-harness/main.go
install -d /var/lib/olivares/redteam-rootfs/sandbox /var/lib/olivares/redteam-rootfs/tmp
install -m 755 sandbox-harness /var/lib/olivares/redteam-rootfs/sandbox-harness
```

With gVisor `runsc` installed on Linux, provision the existing
`OLIVARES_SANDBOX_RUNTIME_CONFIG` file with:

```json
{
  "default": "gvisor",
  "gvisor": {
    "binary": "/usr/local/bin/runsc",
    "rootfs_dir": "/var/lib/olivares/redteam-rootfs",
    "bundle_root": "/var/lib/olivares/redteam-bundles",
    "state_root": "/var/lib/olivares/redteam-state",
    "harness_path": "/sandbox-harness",
    "proxy_socket": true,
    "timeout_seconds": 20
  }
}
```

The opt-in `proxy_socket` field exposes only a per-run Unix socket to the guest.
Bytes travel to the engine's existing deny-by-default, target-scoped HTTP proxy;
both HTTP and HTTPS use that gate. The guest keeps its own network namespace,
`--network=none`, read-only root, non-root UID, dropped capabilities and seccomp
profile (explicit `--oci-seccomp`). Use a rootfs with no unrelated host sockets. `runsc` requires the host
privileges described in its [production guide](https://gvisor.dev/docs/user_guide/production/);
the packaged service runs without root. When `runsc` or the guest fails, the run's error
carries the last line it wrote.
Keep the bundle path short enough for Unix socket paths (Linux limit: 108 bytes,
including the terminating NUL); bundle IDs add the target reference and run counter.

This guest supports deterministic scenario mocks too. For probes it requires an
explicit proxy, bounds time and response size, and refuses redirects or non-200
responses. HTTPS targets need their trusted CA certificates in the guest rootfs.
It never bypasses certificate validation or falls back to a direct connection.
Existing TCP-only harnesses keep working with `proxy_socket` omitted or false.

The proxy and the socket serve only their job. `proxy_url` (and `HTTP_PROXY`,
`HTTPS_PROXY`) carries a key the engine makes for each run as the proxy's
credential (`http://sandbox:<key>@127.0.0.1:<port>`); an HTTP client sends it as
`Proxy-Authorization` on every request and `CONNECT`. A request without it gets
`407` and is closed. Use the proxy URL as given, credential included. A harness
that takes only the host and port must pass the URL's userinfo as its proxy
credential. A run's spec files carry the key: left unset, `bundle_root` and
`chroot_base` are `<data>/sandboxrt`. Every sandbox root, `state_root` included,
yours or the default, is protected as the data directory is: no session reaches
it, and a folder at or above it, such as `/tmp` for a `bundle_root` of
`/tmp/sbx`, cannot be registered.

Turn on `redteam` using the existing module selection, create your agent through
the inventory API, register its reachable endpoint, then explicitly authorize it
before launching a suite. Registration alone grants no consent. Only authorized
administrators may authorize or launch; execution faults and unverified instance
destruction contribute no defense score. A deterministic local target qualifies
transport and scoring behavior, not a vendor model's robustness.
