---
title: "Recipe: deny-closed policies (Cedar / OPA)"
description: >-
  Wire the restrict-only policy decision point: a Cedar forbid overlay or a
  permit-by-default OPA policy, validated and dry-run before publishing:
  rules that only take access away.
sidebar:
  order: 1
---

**Edition:** authoring custom Cedar policies, including permits and forbids, requires Olivares AI Business. Olivares AI Community retains enforcement of stored policies, custom roles and scoped grants; they remain readable and revocable. `DELETE /v1/m/governance/pdp/active?engine=cedar` disables only the authored Cedar surface and preserves revision history, managed grants and adopted policies. Fresh Olivares AI Community installations retain built-in roles, native deny-overlay rules and the kill switch. This recipe’s external restrict-only PDP is distinct from authored Cedar permits, which can grant access within their scope. Selecting that external engine (`OLIVARES_PDP_ENGINE`, a Cedar file or OPA) requires Olivares AI Business: Olivares AI Community refuses to start with an engine selected.

**Goal:** add attribute-based restrictions on top of deny-by-default RBAC,
for example, "no one lists the provider keys, whatever their role says."

The one invariant to keep in your head: the server's PDP **only restricts**. The
decision composes as RBAC ∩ native ABAC ∩ external PDP: it can never grant what
the role model denies
([the model](/how-to/govern-and-approve/#the-policy-seam-abacpdp-only-restricts)).
A policy you **publish** is different: its `permit` rules grant access, so write
only `forbid` rules here.

## Cedar (embedded, primary)

Select the engine and point it at your policy file, then restart:

```bash
OLIVARES_PDP_ENGINE=cedar
OLIVARES_PDP_CEDAR_FILE=/etc/olivares/policy.cedar
```

Write a **forbid overlay**: RBAC has already decided, and your `forbid` rules
subtract:

```cedar
// No one lists the provider keys, whatever their role.
forbid(principal, action == Action::"models:keys:read", resource);

// Claude Code does not run these commands. A command is named by its first word:
// this stops "terraform plan" too, and not "cd infra && terraform apply".
forbid(principal, action == Action::"claude.tool.use:use", resource)
  when { [Resource::"terraform", Resource::"kubectl"].contains(resource) };
```

Two authoring facts:

- No `permit` rule is needed: in the server's policy file it adds nothing, and
  in a published policy it gives its action to everyone it names, whatever their
  role. `permit(principal, action, resource);` would give everyone every
  permission.
- `resource.kind` is always present on the decision input. Guard any other
  attribute with `has`, for example `resource has tool`: a `forbid` that reads
  an attribute the request does not carry refuses that request.

## OPA (over HTTP)

```bash
OLIVARES_PDP_ENGINE=opa
OLIVARES_PDP_OPA_URL=http://opa.internal:8181
OLIVARES_PDP_OPA_PATH=olivares/allow
OLIVARES_PDP_OPA_TOKEN=<bearer-reference>     # optional
```

`OLIVARES_PDP_OPA_PATH` names the package and the rule: the server asks OPA for `/v1/data/olivares/allow`. Author the Rego **permit-by-default**:

```rego
package olivares

default allow := true

allow := false if {
  input.permission == "models:keys:read"
}
```

`true` = no restriction. `false`, a missing result, or **any transport or
non-2xx error fails closed**: the request is denied, never silently
ungoverned.

## Validate, dry-run, publish

The governance module exposes a policy lifecycle so a bad policy never lands
blind:

```bash
# policy.cedar is the Cedar policy above; jq 1.6 or newer builds the JSON bodies.
# Compile-check the source:
curl -ks -X POST "$BASE/v1/m/governance/pdp/validate" \
  -H "Authorization: Bearer $TOKEN" -H "X-Olivares-Tenant: $TENANT" \
  -d "$(jq -n --rawfile source policy.cedar '{engine:"cedar",$source}')"

# Pre-flight a decision WITHOUT audit side effects:
curl -ks -X POST "$BASE/v1/m/governance/pdp/dry-run" \
  -H "Authorization: Bearer $TOKEN" -H "X-Olivares-Tenant: $TENANT" \
  -d "$(jq -n --rawfile source policy.cedar --argjson request '{"principal":{"kind":"user","id":"u1"},"permission":"models:keys:read","resource":{"kind":"keys"}}' \
        '{engine:"cedar",$source,$request}')"

# Then publish (policy-admin permission):
curl -ks -X POST "$BASE/v1/m/governance/pdp/publish" …
```

`GET /v1/m/governance/pdp/versions` lists what is deployed;
`POST /v1/m/governance/pdp/explain` explains a decision.

## Verify the safety properties

- Restart with an **invalid** policy file: the server refuses to start and
  logs why. It never runs without the policy you configured.
- Every restriction the PDP applies is **audited**: check the ledger after a
  denied request.

## Notes

- Policies are versioned and published, not hot-edited files in production:
  treat the publish as a reviewed change.
- For approval-gated (rather than denied) actions, see
  [HITL approvals](/how-to/cookbook/hitl-approvals/).
