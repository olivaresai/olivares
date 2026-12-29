---
title: Identity
description: Read-only identity posture and workload identity federation, selectable separately from governance.
---

**Edition:** every edition, from Olivares AI Community up.

`identity` is the read-only identity posture module. It is **selected by default**
on a fresh installation and requires [governance](/reference/modules/vi-governance/).
Its descriptor is `olivares.identity-console`; its selectable name and API
namespace are `identity`. Sharing the governance package does not make it the
same module as governance.

The **People** page of the console shows each person, their role and their last activity:

<img class="light:sl-hidden" src="/console/identity-dark.png" alt="People: each person with their role, their accounts of the AI tools and their last activity, next to what each role can do.">
<img class="dark:sl-hidden" src="/console/identity-light.png" alt="People: each person with their role, their accounts of the AI tools and their last activity, next to what each role can do.">

Every edition serves the connection state of sign-in with an organization's
identity provider at `/v1/m/identity/sso`; configuring that provider is
Olivares AI Business. Workload identity
federation (WIF), external-key posture and workspace residency require
Olivares AI Business: below Olivares AI Business their routes (`/v1/m/identity/wif`,
`/v1/m/identity/external-keys` and `/v1/m/identity/residency`) answer
`403 edition_required` naming Olivares AI Business, and the console hides their
views. Managed identity lifecycle, which governance serves, is Olivares AI Business as well;
see the end of this page. Selecting `identity` does not add an Olivares AI Business capability to an Olivares AI Community build.

In Olivares AI Business, the WIF graph
distinguishes declared configuration from observed configuration when a live
source is available. Certificate presence is a boolean; the response does not
expose certificate bodies, provider keys or identity tokens.

These are read-only views. They do not create or edit provider federation
objects. Unconfigured posture providers report their availability and reason;
an empty declared graph is not proof that live federation is configured.
The routes require `governance:idposture:read`.

Use **Settings > Modules** in the console, or the CLI:

```sh
olivares modules ls
olivares modules on identity
olivares modules off identity
```

Managed identity lifecycle and directory authorization are Olivares AI Business governance
capabilities. See the
[CLI reference](/reference/cli/#command-olivares-identity) for the posture commands.

With Olivares AI Business, `olivares identity wif` reads the federation graph.
