---
title: Where Olivares AI fits with your IdP
description: >-
  Olivares AI is not an identity provider. Every edition has its own accounts.
  Olivares AI Business also signs people in with your identity provider and reads
  the identities of your people and agents.
sidebar:
  order: 3
---

Olivares AI is not an identity provider (IdP), and it does not replace yours. This page says how
people sign in, in each edition, and what the server reads from your directory.

## People

- **Every edition has its own accounts.** A person signs in with a password or a passkey, and the
  server keeps the account. There is no limit on the number of accounts.
- **Olivares AI Business connects your identity provider.** People sign in with one OIDC or SAML
  provider, for example Keycloak, Okta or Microsoft Entra ID.
- **Identity & Scale, a family of Olivares AI Business, connects your directory.** It adds LDAP and
  Active Directory, several providers at the same time, groups that give a role, and SCIM: a person
  who leaves your directory also loses access to Olivares AI.

In Olivares AI Community and Olivares AI Engineer, people sign in with the accounts of the server.
If you try to add an identity provider, the server refuses and names the edition that has it.

<img class="light:sl-hidden" src="/overview/06-identity-dark.webp" alt="People in Olivares AI Business: each person with their role, their accounts and their last activity, next to what each role can do.">
<img class="dark:sl-hidden" src="/overview/06-identity-light.webp" alt="People in Olivares AI Business: each person with their role, their accounts and their last activity, next to what each role can do.">

## Agents

Cloud platforms now give each agent its own identity. With Identity & Scale, Olivares AI Business
reads those identities:

| Registry | What the server reads |
|---|---|
| Microsoft Entra Agent ID | Agents and their blueprints, owners and sponsors. A blueprint that signs in with a secret is reported as a finding |
| AWS AgentCore Identity | Agents and their workload identities |
| Google Agent Identity | Agents and their SPIFFE ID |
| SPIRE | The workloads that your SPIRE server has registered, from an export that you provide |

This changes nothing in the registry. Without a credential, the server reads nothing.

The [access map](/reference/glossary/#access-map), from Olivares AI Engineer up, shows which identity is behind each access
and [how sure the server is](/reference/glossary/#attribution) of it.

## What stays the same

You keep your identity provider, your directory and your agent registry. Nothing moves out of them:
the server runs on your own infrastructure and reads them directly.

There is no mandatory telemetry. Olivares AI Community never calls Olivares AI. Olivares AI Engineer
and Olivares AI Business bought online renew their license with `licenses.olivares.ai`, and an
Olivares AI Enterprise contract can include a license that needs no call.
[What leaves your network](/explanation/security/security-model/#self-hosted-what-crosses-the-customer-perimeter)
lists every case.
