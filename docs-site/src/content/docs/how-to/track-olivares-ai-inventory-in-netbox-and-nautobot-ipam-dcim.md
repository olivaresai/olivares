---
title: "Track Self-Hosted Olivares AI Enclaves in NetBox and Nautobot (IPAM/DCIM)"
description: >-
  Model Olivares AI servers, GPU inference nodes, isolated VLANs and VRFs, TLS
  certificate expiration custom fields, and egress allowlist prefixes in NetBox
  or Nautobot, automate firewall and DNS updates, enable zero-secret read-only
  agent lookups, and reconcile infrastructure drift.
---

When you run Olivares AI across dedicated control-plane hosts, GPU inference nodes, and segmented network enclaves, spreadsheets and ad-hoc inventory files drift quickly. Recording your Olivares AI topology in **NetBox** or **Nautobot** turns your IPAM/DCIM database into the authoritative **Source of Truth (SoT)** for addressing, VLAN/VRF isolation, certificate lifecycles, and egress allowlists.

This playbook shows how to model Olivares AI deployments in NetBox or Nautobot, generate firewall and DNS configurations from that model, expose read-only inventory queries without placing API tokens inside agent sandboxes, and detect drift continuously.

## 1. Model Olivares AI servers, GPU nodes, VLANs, and VRFs

Start by representing the physical and logical boundaries of each Olivares AI enclave so every host, listener port, and network segment has an explicit owner.

### Recommended DCIM and IPAM taxonomy

| Object type | Naming convention | Purpose in an Olivares AI enclave |
| --- | --- | --- |
| **VRF** | `vrf-ai-enclave-prod` | Isolates Olivares AI control-plane and inference routing tables from general corporate networks. |
| **VLAN** | `vlan-410-ai-control`, `vlan-420-ai-gpu` | Separates the Olivares AI Go server (TCP `8443` HTTPS/SSE/WebSocket and `8444` gRPC) from east-west GPU inference traffic. |
| **Prefix** | `10.240.10.0/24`, `10.240.20.0/24` | Assigns deterministic subnets for control-plane hosts and GPU workers, plus `/32` host reservations for virtual IPs. |
| **Device Role** | `olivares-control-plane`, `olivares-gpu-node` | Distinguishes hosts running the `olivares` systemd service or Kubernetes nodes from model-serving GPU hardware. |
| **Service** | `olivares-https (8443/tcp)`, `olivares-grpc (8444/tcp)` | Documents listening sockets on each device or VM for automated host-firewall generation. |

When deploying Olivares AI on Linux hosts, align each Device or Virtual Machine primary IP with the DNS name configured in `OLIVARES_PUBLIC_URL` (for example, `https://ai.example.lan:8443` or `https://ai.example.lan` behind a reverse proxy).

## 2. Track TLS certificate expiration and egress allowlist prefixes

Both NetBox and Nautobot support **Custom Fields**, **Tags**, and **Config Contexts** so security and network teams can track certificate health and outbound allowlists next to the host record.

### Custom fields for Olivares AI TLS tracking

Create the following custom fields bound to `dcim.device` and `virtualization.virtualmachine` (scoped to devices with role `olivares-control-plane`):

- `olivares_public_url` (`text`): Canonical HTTPS URL served to users, passkeys, and OIDC/SAML callbacks.
- `tls_ca_mode` (`select`: `local-ca`, `enterprise-pki`, `acme-dns`): Indicates whether the host serves the `Olivares AI local CA`, an uploaded PEM chain, or an ACME-renewed certificate.
- `tls_cert_expiry` (`date`): Certificate `notAfter` date populated from `olivares certificate show` or an automated TLS probe.
- `tls_cert_sha256` (`text`): SHA-256 fingerprint of the active leaf or CA certificate for out-of-band verification.

### Prefix roles and tags for egress allowlists

Instead of scattering IP lists across host firewalls, model approved outbound destinations as IPAM prefixes tagged `olivares-egress-allow`:

- **Identity providers (OIDC/SAML):** Dedicated prefix or FQDN config context for your corporate IdP endpoints.
- **Model providers and internal inference:** Prefixes for approved upstream LLM APIs or your internal GPU inference VLAN (`10.240.20.0/24`).
- **SIEM and telemetry collectors:** Prefixes for audit log forwarding and Prometheus scraping targets.
- **Package and update mirrors:** Prefixes for signed package repositories or internal air-gap mirrors.

## 3. Drive automated firewall and DNS configuration

With devices, services, and egress prefixes modeled in NetBox or Nautobot, use their GraphQL or REST APIs to render deterministic infrastructure configuration rather than hand-editing firewall rules.

### Querying enclave endpoints via GraphQL

Both NetBox and Nautobot expose GraphQL endpoints (`/graphql/`) that return control-plane hosts, primary IPs, and egress prefixes in a single request:

```graphql
query OlivaresEnclaveIntent {
  device_list(role: "olivares-control-plane", status: "active") {
    name
    primary_ip4 { address }
    custom_field_data
  }
  prefix_list(tag: "olivares-egress-allow", status: "active") {
    prefix
    description
  }
}
```

Feed the JSON output into your configuration management pipeline (Ansible, Terraform, or a CI-rendered template) to:

1. **Publish internal DNS records:** Generate `A` and `PTR` records matching `olivares_public_url` so browser clients and passkeys resolve the exact hostname on the certificate.
2. **Generate host and perimeter firewall rules:** Allow inbound TCP `8443` (or `443` via a proxy) from authorized user subnets, allow TCP `8444` only from registered collector subnets, and restrict outbound egress from `vlan-410-ai-control` strictly to prefixes tagged `olivares-egress-allow`.
3. **Update reverse proxy or Kubernetes Gateway backends:** Keep upstream IP lists synchronized whenever a control-plane node is replaced.

## 4. Enable read-only agent inventory lookups with zero-secret tokens

AI coding and operations agents often need to answer infrastructure questions ("Which VLAN hosts `olivares-prod-01`?" or "Which prefixes are approved for egress?") without receiving credentials that could modify network state or leak out of a sandbox.

Follow a **zero-secret sandbox** pattern:

1. **Create a strictly read-only token in NetBox or Nautobot:** Bind the token to a group with `view`-only permissions on `dcim`, `ipam`, and `virtualization`, excluding secrets, users, and write actions.
2. **Keep the token out of agent sandboxes:** Store the NetBox/Nautobot token only in a governed server-side connector or read-only MCP/HTTP gateway outside the agent execution environment. Never pass the token in environment variables inside an agent container or shell.
3. **Apply Olivares AI restrict-only policies and RBAC:** Restrict which roles can invoke the inventory lookup tool, enforce read-only HTTP methods (`GET` or read-only GraphQL queries), and log every query and actor identity in the Olivares AI structured audit log.

## 5. Reconcile drift between live enclaves and the Source of Truth

A Source of Truth loses value if live infrastructure diverges from it. Run a scheduled reconciliation job (via systemd timer, Kubernetes CronJob, or a Nautobot Job) that compares live Olivares AI state against NetBox/Nautobot:

```sh
# Example: read active certificate expiry from an Olivares AI host
olivares certificate show
openssl s_client -connect ai.example.lan:8443 -servername ai.example.lan </dev/null 2>/dev/null \
  | openssl x509 -noout -enddate -fingerprint -sha256
```

Reconcile four drift classes:

- **Certificate expiration drift:** Compare the live `notAfter` date against `tls_cert_expiry` in NetBox/Nautobot and raise an alert if the certificate expires within 30 days or if the fingerprint changed unexpectedly.
- **Host health and address drift:** Cross-check active hosts and `olivares readyz` / `olivares doctor` results against `active` devices in the `olivares-control-plane` role.
- **Unmanaged listeners:** Flag any host in `vlan-410-ai-control` exposing ports outside `8443/tcp` and `8444/tcp`.
- **Egress prefix drift:** Diff active firewall sets (`nft list ruleset` or perimeter ACL exports) against `olivares-egress-allow` prefixes and reject undocumented rules.

## 6. NetBox vs. Nautobot for Olivares AI enclaves

| Capability | NetBox | Nautobot |
| --- | --- | --- |
| **Core IPAM/DCIM model** | Mature sites, racks, devices, VRFs, VLANs, prefixes, and services out of the box. | Forked from NetBox with flexible location hierarchies and native status/relationship models. |
| **GraphQL and API queries** | Read-only GraphQL API plus comprehensive REST API for CI/CD and read-only lookups. | Saved GraphQL queries and REST API designed for network automation pipelines. |
| **Automation and drift jobs** | Event Rules, Webhooks, and Custom Scripts for validation and external triggers. | Built-in Jobs framework with Git repository sync for scheduled drift reconciliation. |
| **Data validation and governance** | Custom Validation Rules, Custom Fields, and full object change logging. | Data Validation Engine app, Custom Fields, and rich relationship constraints. |
| **Best fit for Olivares AI** | Teams already standardizing on NetBox for data-center DCIM and lightweight webhook-driven pipelines. | Teams wanting built-in scheduled Jobs, Git-backed config contexts, and native SoT aggregation. |

## Verification checklist

- [ ] Every Olivares AI control-plane host and GPU inference node is registered with an explicit VRF, VLAN, primary IP, and `Device Role`.
- [ ] Custom fields (`olivares_public_url`, `tls_ca_mode`, `tls_cert_expiry`, `tls_cert_sha256`) are populated and match `olivares certificate show`.
- [ ] All approved outbound destinations (IdP, model providers, SIEM, mirrors) are tagged `olivares-egress-allow` and drive generated firewall rules.
- [ ] Internal DNS records for `OLIVARES_PUBLIC_URL` are generated from IPAM and resolve cleanly from client subnets.
- [ ] Agent inventory lookups use a `view`-only NetBox/Nautobot token held outside the agent sandbox, gated by Olivares AI RBAC and recorded in the audit log.
- [ ] Scheduled drift reconciliation checks certificate expiry, active listeners, and firewall egress sets against the Source of Truth.

## Related documentation

- [Install Olivares AI on your network](/how-to/install-on-your-network/)
- [Change the port and the certificate](/how-to/change-port-and-certificate/)
- [Security hardening](/how-to/security-hardening/)
- [Self-hosting guide](/how-to/self-hosting/)
