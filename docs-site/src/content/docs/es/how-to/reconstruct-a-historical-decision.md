---
title: "Reconstruir una decisión de autorización histórica"
description: >-
  Qué demuestra una reconstrucción, qué no puede demostrar y cómo un auditor
  reproduce el allow del lunes tras la revocación del martes.
sidebar:
  order: 22
---

Un auditor puede preguntar qué **decidió** una política en una fecha pasada. El
servidor responde desde el **libro de evidencias**: la versión de política
registrada y las entradas que consumió esa decisión. **No** evalúa la política
activa hoy.

## Comando

```bash
olivares policy replay \
  --at 2026-09-15T12:00:00Z \
  --principal agent-7 \
  --resource public.customers \
  --resource-kind postgres.table \
  --source-instance pg-prod-1 \
  --action SELECT \
  --action-vocabulary postgres.sql.v1
```

O bien reconstruye una fila almacenada:

```bash
olivares policy replay --decision-id <decision-id> -o json
```

HTTP:

- `POST /v1/m/governance/decisions/replay`
- `GET /v1/m/governance/decisions/{id}/reconstruct`

En esta entrega no hay botón de reconstrucción en la consola. Usa la CLI o la
lectura HTTP.

## Qué demuestra una reconstrucción

El estado `reconstructed` significa todo lo siguiente:

1. Existe una decisión `live_authorization` registrada para esa pregunta en
   `--at` o antes (o existe el ID de decisión indicado).
2. El artefacto de política que nombró esa decisión se **conserva** junto con
   el registro.
3. Este binario puede ejecutar el evaluador de ese artefacto (Cedar).
4. La reevaluación del artefacto y la pregunta **originales** produjo el
   resultado impreso.
5. La reconstrucción **no** leyó el PDP en vivo ni la revisión de autoría
   actual.

El `policy_version_id` impreso es el ID del artefacto conservado. No es el
`PolicyVersion` del testigo de ruta (el máximo de versiones de hechos
independientes) ni el número de revisión de la consola de autoría.

## Qué no puede demostrar una reconstrucción

- Que el punto de aplicación original actuara correctamente. Un allow
  almacenado es un hecho histórico sobre un evaluador, no una licencia para
  repetir el efecto.
- La autenticidad del productor ni la integridad del ledger. Para ello existen
  vías separadas de exportación y verificación.
- Actividad externa sobre la que Olivares AI nunca decidió. Sin una decisión
  registrada, la respuesta es `COULD NOT RECONSTRUCT`, no un deny supuesto.
- Motores que este binario no puede ejecutar (aquí OPA/Rego es solo de
  autoría).

## COULD NOT RECONSTRUCT

Cuando falta un hecho requerido, el comando imprime:

```
COULD NOT RECONSTRUCT
missing: authorization_decision
```

El token `missing` nombra el hecho ausente. Tokens conocidos:

| Token | Significado |
|---|---|
| `authorization_decision` | No hay decisión en vivo para esa pregunta en `--at` |
| `policy_version_id` | La fila no nombró una versión ni un artefacto de política |
| `policy_artifact` | El artefacto nombrado no se resuelve en este tenant |
| `policy_artifact.content` | Solo se conserva un digest; las reglas no están aquí |
| `evaluator` | Este binario no puede ejecutar el motor indicado |
| `question` | Se omitió el principal o la acción |
| `at` | No se indicó ni instante ni ID de decisión |

Una fila heredada escrita sin este sello mantiene `policy_version_id` e
`inputs_digest` como **unknown**. El almacén no los rellena retroactivamente a
partir de la política actual.

## Lunes, martes, miércoles

1. Lunes: se conserva una política de allow y se registra un allow en vivo.
2. Martes: se conserva una política de revocación (forbid-all) y se registra un
   deny en vivo.
3. Miércoles: `olivares policy replay --at <Monday>` sigue respondiendo
   **allow**, a partir del artefacto del lunes. La política en vivo ya es la
   revocación del martes.

Si la reproducción del miércoles respondiera deny para el instante del lunes,
habría usado la política en vivo. Eso sería un defecto.

## Consola

Esta entrega no añade un botón de reconstrucción. El detalle de la decisión en
la consola llamará a `GET /v1/m/governance/decisions/{id}/reconstruct` cuando se
conecte esa superficie. Hasta entonces, la CLI es la vía del operador.
