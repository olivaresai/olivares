---
title: "Receta: políticas deny-closed (Cedar / OPA)"
description: >-
  Cablea el punto de decisión de políticas en modo solo-restringir: un overlay
  forbid de Cedar o una política OPA permit-by-default, validada y en dry-run
  antes de publicar: reglas que solo quitan acceso.
sidebar:
  order: 1
---

**Edición:** crear o editar políticas Cedar personalizadas, tanto permit como forbid, requiere Olivares AI Business. Olivares AI Community mantiene la aplicación de políticas, roles personalizados y concesiones acotadas ya almacenadas; permite leerlas y revocarlas. `DELETE /v1/m/governance/pdp/active?engine=cedar` desactiva solo la política Cedar redactada y conserva el historial, las concesiones gestionadas y las políticas adoptadas. Los roles integrados, las reglas nativas de denegación y el interruptor de emergencia siguen en Olivares AI Community. El PDP externo de esta receta solo restringe; un permit Cedar redactado puede conceder acceso dentro de su ámbito. Seleccionar ese motor externo (`OLIVARES_PDP_ENGINE`, un archivo Cedar u OPA) requiere Olivares AI Business: Olivares AI Community se niega a arrancar con un motor seleccionado.

**Objetivo:** añadir restricciones basadas en atributos sobre un RBAC
deny-by-default, por ejemplo, "nadie lista las claves de proveedor, diga lo que
diga su rol".

El invariante que debes tener siempre en mente: el PDP del servidor **solo
restringe**. La decisión se compone como RBAC ∩ ABAC nativo ∩ PDP externo: nunca
puede conceder lo que el modelo de roles deniega
([el modelo](/es/how-to/govern-and-approve/#el-seam-de-política-abacpdp-solo-restringe)).
Una política **publicada** es distinta: sus reglas `permit` conceden acceso, así
que escribe aquí solo reglas `forbid`.

## Cedar (embebido, principal)

Selecciona el motor y apúntalo a tu fichero de políticas, luego reinicia:

```bash
OLIVARES_PDP_ENGINE=cedar
OLIVARES_PDP_CEDAR_FILE=/etc/olivares/policy.cedar
```

Escribe un **overlay forbid**: RBAC ya ha decidido, y tus reglas `forbid`
restan:

```cedar
// Nadie lista las claves de proveedor, sea cual sea su rol.
forbid(principal, action == Action::"models:keys:read", resource);

// Claude Code no ejecuta estos comandos. Un comando se nombra por su primera palabra:
// esto también detiene "terraform plan", pero no "cd infra && terraform apply".
forbid(principal, action == Action::"claude.tool.use:use", resource)
  when { [Resource::"terraform", Resource::"kubectl"].contains(resource) };
```

Dos hechos de autoría:

- No hace falta ninguna regla `permit`: en el archivo de políticas del servidor
  no añade nada, y en una política publicada da su acción a todas las personas
  que nombra, sea cual sea su rol. `permit(principal, action, resource);` daría
  todos los permisos a todo el mundo.
- `resource.kind` está siempre presente en la entrada de decisión. Cualquier
  otro atributo debe protegerse con `has`, por ejemplo `resource has tool`: un
  `forbid` que lee un atributo que la solicitud no trae rechaza esa solicitud.

## OPA (sobre HTTP)

```bash
OLIVARES_PDP_ENGINE=opa
OLIVARES_PDP_OPA_URL=http://opa.internal:8181
OLIVARES_PDP_OPA_PATH=olivares/allow
OLIVARES_PDP_OPA_TOKEN=<bearer-reference>     # optional
```

`OLIVARES_PDP_OPA_PATH` nombra el paquete y la regla: el servidor consulta a OPA en `/v1/data/olivares/allow`. Escribe el Rego **permit-by-default**:

```rego
package olivares

default allow := true

allow := false if {
  input.permission == "models:keys:read"
}
```

`true` = sin restricción. `false`, un resultado ausente, o **cualquier error de
transporte o respuesta no-2xx falla cerrado** — la petición se deniega, nunca
queda silenciosamente sin gobernar.

## Validar, dry-run, publicar

El módulo de governance expone un ciclo de vida de políticas para que una
política defectuosa nunca aterrice a ciegas:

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

`GET /v1/m/governance/pdp/versions` lista lo que está desplegado;
`POST /v1/m/governance/pdp/explain` explica una decisión.

## Verifica las propiedades de seguridad

- Reinicia con un fichero de políticas **inválido**: el servidor se niega a
  arrancar y registra el motivo. Nunca funciona sin la política que
  configuraste.
- Cada restricción que aplica el PDP queda **auditada** — comprueba el ledger
  tras una petición denegada.

## Notas

- Las políticas se versionan y publican, no son ficheros editados en caliente
  en producción — trata la publicación como un cambio revisado.
- Para acciones gobernadas por aprobación (en lugar de denegadas), consulta
  [aprobaciones HITL](/es/how-to/cookbook/hitl-approvals/).
