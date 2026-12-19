---
title: "Gobernar agentes IA con roles SQL de solo lectura y aprobaciones"
description: "Combina roles SQL de solo lectura con mínimo privilegio, puertas de aprobación de Olivares AI y auditoría firmada para migraciones de esquema."
draft: false
---

Los agentes de programación con IA pueden diagnosticar consultas lentas, inspeccionar esquemas y redactar migraciones SQL en minutos, pero un único `DROP TABLE`, `TRUNCATE` o bloqueo de tabla sin revisión en producción puede provocar una caída. El patrón operativo más seguro divide el trabajo con bases de datos en dos fases estrictas: **investigación en solo lectura** con un rol de mínimo privilegio y **ejecución de migraciones aprobada por humanos**, registrada en un libro de auditoría a prueba de manipulación.

Esta guía muestra cómo combinar el aislamiento de roles en PostgreSQL con los controles de gobierno de Olivares AI en las ediciones Community, Engineer y Business.

:::note[Mapa de ediciones]
Todas las ediciones de Olivares AI (Community, Engineer y Business) incluyen sesiones confinadas por el sistema operativo, RBAC de denegación por defecto, el motor de aprobaciones con su mínimo de dos personas distintas para acciones críticas, parada de emergencia, comprobaciones fail-closed en hooks y llamadas MCP, aprobación de publicación en Git, el almacén sellado de secretos y la verificación local del registro (`olivares audit verify`). Los servidores MCP gestionados, los secretos de sesión, el conector de contenido PostgreSQL de solo lectura y el mapa de acceso requieren **Olivares AI Engineer**. Las conexiones gestionadas a bases de datos, las políticas de aprobación personalizadas, los motores externos Cedar/OPA y la exportación externa de auditoría requieren **Olivares AI Business**.
:::

## Arquitectura: separar investigación y mutación

Nunca entregues credenciales de escritura directa sobre producción o staging a una sesión interactiva de un agente IA. Establece una frontera estricta entre leer el estado y modificar el esquema:

| Fase | Privilegio en base de datos | Control de Olivares AI | Edición |
|---|---|---|---|
| **1. Investigación de esquema e incidentes** | Rol SQL de solo lectura (solo `SELECT`, `default_transaction_read_only = on`, `statement_timeout` acotado) | Sesión confinada por el SO, almacén sellado de secretos, comprobaciones fail-closed en hook y MCP | Community, Engineer, Business |
| **2. Contexto gobernado y detección de deriva** | Conector PostgreSQL de solo lectura (`olivares.pg-content`) y observación de accesos con `pgaudit` | Recuperación gobernada de conocimiento, servidores MCP gestionados, mapa de acceso (permitido frente a observado) | Engineer, Business |
| **3. Autoría y revisión de migraciones** | Sin conexión de escritura activa en la sesión del agente | Aprobación de publicación Git (`push`, pull request, merge) para archivos SQL de migración | Community, Engineer, Business |
| **4. Ejecución de migraciones** | Rol de migración dedicado fuera de las sesiones interactivas | Solicitud de aprobación ligada al hash del plan y con caducidad; separación de funciones en servidor; mínimo de dos humanos para acciones críticas | Community (mínimo fijo), Business (políticas personalizadas, conexiones DB gestionadas) |
| **5. Verificación posterior al cambio** | Consultas de verificación en solo lectura | Libro de auditoría firmado con Ed25519 (`olivares audit verify`); exportación pull hacia SIEM | Community (verificación local), Business (exportación externa) |

## 1. Crear un rol SQL de solo lectura con mínimo privilegio

Empieza en la propia base de datos para que ni un prompt mal formulado ni una llamada de herramienta puedan modificar datos. En PostgreSQL, crea un rol dedicado de solo lectura para investigación y fija tanto las transacciones de solo lectura como el tiempo máximo de consulta en el propio rol:

```sql
-- Ejecutar como administrador de base de datos en la base objetivo.
CREATE ROLE ai_investigator_ro LOGIN PASSWORD 'replace-with-strong-password';

-- Evitar escrituras accidentales o consultas analíticas descontroladas a nivel de sesión.
ALTER ROLE ai_investigator_ro SET default_transaction_read_only = on;
ALTER ROLE ai_investigator_ro SET statement_timeout = '30s';
ALTER ROLE ai_investigator_ro SET lock_timeout = '5s';

-- Restringir el acceso al esquema explícitamente; nunca conceder CREATE en public.
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
GRANT USAGE ON SCHEMA app_schema TO ai_investigator_ro;
GRANT SELECT ON ALL TABLES IN SCHEMA app_schema TO ai_investigator_ro;
ALTER DEFAULT PRIVILEGES IN SCHEMA app_schema
  GRANT SELECT ON TABLES TO ai_investigator_ro;
```

Comprueba que el rol no puede escribir antes de guardar su credencial:

```bash
psql "postgresql://ai_investigator_ro@db.internal:5432/appdb?sslmode=require" \
  -c "SHOW default_transaction_read_only;" \
  -c "CREATE TEMP TABLE probe(id int);"
```

PostgreSQL debe devolver `on` para `default_transaction_read_only` y rechazar `CREATE TEMP TABLE` con `ERROR: cannot execute CREATE TABLE in a read-only transaction`.

Si prefieres que los agentes busquen filas operativas como documentos gobernados en lugar de ejecutar SQL ad hoc, conecta la base de datos mediante el conector PostgreSQL de solo lectura (`olivares.pg-content`, Olivares AI Engineer). Este aplica validación estricta de `SELECT`, verificación de sesión `READ ONLY` al abrir y un rol de mínimo privilegio. Consulta Postgres como fuente de contexto gobernada (Olivares AI Engineer).

## 2. Mantener las credenciales fuera de las transcripciones

Nunca pegues cadenas de conexión en prompts, archivos `.env` de repositorios compartidos ni en el historial del shell.

- **Community:** Guarda las credenciales en el almacén sellado del servidor y tus secretos personales en tu bóveda privada. Ningún secreto custodiado por Olivares AI aparece en texto plano en registros, transcripciones, el libro de auditoría ni copias de seguridad.
- **Engineer:** Registra las credenciales de solo lectura como secretos de sesión concedidos a personas concretas y expón las herramientas de base de datos mediante servidores MCP gestionados por administradores. Cada uso queda registrado en la auditoría con la persona y la sesión, nunca con el valor del secreto.
- **Business:** Configura conexiones gestionadas a bases de datos y credenciales de sesión gestionadas asignadas a personas, grupos o departamentos para que el agente nunca reciba la credencial real de la base de datos.

## 3. Canalizar las migraciones mediante Git y puertas de aprobación

Cuando un agente diagnostica un problema que requiere un cambio de esquema (añadir un índice, modificar una columna o crear un archivo de migración), mantén su sesión estrictamente con el rol de solo lectura y exige dos puntos de control independientes:

1. **Escribir la migración como código en Git.** Pide al agente que genere la migración SQL idempotente (por ejemplo, `migrations/20261215_add_orders_idx.sql` con `CREATE INDEX CONCURRENTLY`) y revisa el diff en la sesión. Usa la aprobación de publicación Git de Olivares AI para que el push y el pull request exijan confirmación humana explícita.
2. **Abrir una solicitud de aprobación ligada al hash del plan.** Toda acción gobernada que modifica infraestructura o ejecuta una migración pasa por el motor de aprobaciones de Olivares AI. Cada solicitud queda ligada al hash exacto del plan, se abre en modo deny-closed y tiene caducidad.
3. **Aplicar separación de funciones.** Ejecuta el componente que abre las solicitudes con una cuenta de servicio dedicada que nunca pertenezca al grupo de aprobadores humanos. Olivares AI exige en el servidor la separación de funciones, bloquea decisores duplicados y respeta la caducidad: quien solicita nunca puede aprobar su propia solicitud, un token de sistema no puede aprobar y una solicitud caducada nunca es vinculante.
4. **Aplicar el mínimo de dos personas distintas en migraciones críticas.** En todas las ediciones, las acciones críticas y la reactivación tras una parada de emergencia exigen dos aprobadores humanos distintos. Con Olivares AI Business puedes además definir políticas de aprobación personalizadas para ajustar niveles de riesgo, vincular aprobaciones a un registro de cambio o añadir reglas restrictivas en Cedar/OPA (`OLIVARES_PDP_ENGINE=cedar` u `opa`).

:::caution[Nunca reutilices el rol de migración para investigar]
Mantén el rol `ai_migrator` fuera de las sesiones interactivas de agentes. Ejecuta las migraciones aprobadas únicamente desde tu runner de despliegue controlado o un paso de operador auditado una vez que la aprobación conste en el libro de auditoría.
:::

## 4. Vigilar la deriva y verificar el libro de auditoría

Tras ejecutar una migración, comprueba tanto el estado de la base de datos como la integridad criptográfica del registro de auditoría de Olivares AI:

1. **Verificar la integridad local (todas las ediciones).** Ejecuta el verificador local en el servidor de Olivares AI para confirmar que el libro append-only, encadenado por hash y firmado con Ed25519 permanece intacto:

```bash
sudo -u olivares olivares audit verify \
  --data-dir /var/lib/olivares \
  --tenant <tenant-id>
```

2. **Revisar la deriva de mínimo privilegio (Olivares AI Engineer y Business).** Combina `pgaudit` en PostgreSQL con el mapa de acceso de Olivares AI para comparar aristas R/RW permitidas frente a observadas. Si una identidad de investigación intenta escribir, activa la parada de emergencia y revoca la credencial.
3. **Archivar evidencias fuera del host (Olivares AI Business).** Extrae el registro firmado hacia tu SIEM o almacén WORM mediante `GET /v1/audit/export` (`cef`, `leef`, `syslog`, `otlp` u `ocsf`) para que auditoría pueda verificar la cadena offline.

## Guías relacionadas

- [Gobernar y aprobar (human-in-the-loop)](/es/how-to/govern-and-approve/): roles RBAC, interfaz restrictiva Cedar/OPA y garantías del motor de aprobaciones.
- Postgres como fuente de contexto gobernada (Olivares AI Engineer): ingesta PostgreSQL de solo lectura en tres capas con mapeo de ACL y RLS.
- [Endurecer un despliegue](/es/how-to/security-hardening/): valores seguros por defecto, cuentas de servicio y evidencia externa.
