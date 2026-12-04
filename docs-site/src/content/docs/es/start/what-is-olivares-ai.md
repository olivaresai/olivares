---
title: ¿Qué es Olivares AI?
description: >-
  Olivares AI integra, gestiona y protege las herramientas de IA que usan tus equipos en
  infraestructura que ejecutas tú: sesiones, recursos, permisos, políticas, presupuestos y
  auditoría. Qué incluyen Olivares AI Community, Olivares AI Engineer y Olivares AI Business.
---

Olivares AI integra, gestiona y protege las herramientas de IA que usan tus equipos, como
Claude Code, Codex, Antigravity y OpenCode, en infraestructura que ejecutas tú. Conecta sus sesiones
con recursos e identidades, con permisos, políticas, presupuestos y evidencia de auditoría. El
binario de Go incluye la consola.

Olivares AI no tiene telemetría obligatoria. Tu configuración selecciona las llamadas a APIs de
modelos, las salidas SIEM y webhook y cualquier proveedor externo de embeddings. Esto describe la
arquitectura y la configuración; no es una garantía.

## Las tres ediciones

Ninguna edición limita el número de personas. Una licencia está activa en un servidor a la vez.

- **Olivares AI Community** es gratis (AGPL-3.0). Ejecuta las herramientas de IA oficiales en tu
  propio servidor y te permite trabajar con ellas desde el navegador: sesiones, chat, tus propios
  proveedores, un terminal, archivos, cambios y Git. Las sesiones están confinadas por el sistema
  operativo, y el registro firmado se puede verificar con `olivares audit verify`.
- **Olivares AI Engineer** añade lo que gestiona una persona avanzada o un equipo pequeño: el cockpit
  de muchas sesiones, el access map, reglas, skills, conocimiento, servidores MCP, uso y límites,
  carpetas concedidas a personas, proveedores compartidos y los secretos que usan tus agentes.
- **Olivares AI Business** añade lo que necesita una empresa: cada persona inicia sesión con la
  identidad de la organización y encuentra lo que TI le asignó a ella o a su departamento, con
  supervisión de otras personas, exportación y retención del registro, cumplimiento y la flota.
  Sus cuatro familias son interruptores que activa un administrador.

Una licencia en el servidor activa Engineer o Business
([instalar una licencia](/es/how-to/install-a-license/)). Qué capacidad pertenece a qué edición
está escrito en un solo lugar, `docs/editions.md` en el repositorio. Cada página de este sitio que
describe una capacidad de pago nombra su edición.

## El access map (Olivares AI Engineer)

El access map forma parte de Olivares AI Engineer y Olivares AI Business.
Es una capacidad entre varias, no todo el producto.

Entre esas capacidades está el **mapa de acceso L/RW**. Para cada origen que una
fuente observó (un agente, una identidad no humana, una sesión) construye una
arista hacia cada recurso que esa señal muestra que toca, clasificada como
**lectura**, **escritura**, **lectura-escritura** o **desconocido**, y etiquetada con:

- **de dónde vino la señal** (`SignalSource`) — OpenTelemetry desde un
  agente cooperativo, una clasificación READ/WRITE de pgAudit de Postgres, un registro de
  AWS CloudTrail, un backstop a nivel de kernel eBPF/Tetragon, una anotación MCP
  (tratada como **no confiable** y corroborada, nunca confiable por sí sola), una concesión
  de política declarada, o una señal de agente a agente (A2A); y
- **cuánto confiar en la atribución** (`Confidence`) — `attributed` cuando está
  firmemente ligada a una identidad por agente, `approximate` cuando se infiere (una cuenta
  de servicio compartida, o un almacén con pérdida).

En su centro está el diff: **Permitido frente a Observado**. Las aristas permitidas vienen
de concesiones declaradas; las aristas observadas vienen de telemetría y auditoría reales.
Compararlas saca a la superficie *accesos inesperados* (un agente leyendo una tabla que
nunca le fue concedida), *concesiones sin usar* (un permiso que ningún agente ejerció jamás)
y aristas *pendientes de reconciliación* (un acceso que el sistema aún no puede atribuir
firmemente).

El producto es **honesto sobre la fidelidad**. La cobertura es **escalonada**: limpia en
almacenes con auditoría nativa (SQL, almacenamiento de objetos, almacenes de datos), con
pérdida en algunos almacenes (documento/vector), e imposible de reconstruir pasivamente en
otros (p. ej. Redis, SQLite, D1). Cuando no se puede determinar la naturaleza de
lectura/escritura, el modo es `unknown` — el producto nunca fabrica una clasificación.

## Qué cubren los módulos

Los 33 módulos cubren inventario, sesiones, acceso a recursos, orquestación (en desarrollo), MCP y
skills, identidad, despliegue, conocimiento, seguridad, modelos y proveedores, costes, evals,
sandboxing, red-teaming, cumplimiento, catálogos, integraciones de salida, voz y salud. La API
pertenece al motor en todas las ediciones. Manage-as-code y los cuadros de mando ejecutivos forman
parte de Olivares AI Business, y varias organizaciones en un despliegue forman parte de Olivares AI
Enterprise, un contrato. Hay 136 integraciones; ese recuento no establece la madurez de cada una.
Algunas capacidades son parciales, están planificadas o requieren configuración.

Olivares AI Community cubre sesiones y chat, proveedores, archivos, cambios, Git, usuarios locales, copia de
seguridad y actualización, y el registro firmado. Las trazas y métricas locales, los webhooks y las
alertas forman parte de Olivares AI Engineer. El envío a SIEM e ITSM, la exportación de postura, los
informes y el cumplimiento forman parte de Olivares AI Business.


Consulta el [catálogo de módulos](/es/reference/modules/overview/) para la lista completa, y el
[resumen de arquitectura](/es/explanation/architecture/overview/) para ver cómo encajan el motor
y los módulos.

## Cómo observa: lectura primero, datos mínimos

El access map observa logs, OpenTelemetry y eBPF fuera de banda. El fallo de un
colector de observación crea un hueco de visibilidad; no condiciona el tráfico
del agente. El grafo de acceso guarda relaciones — origen → recurso,
lectura/escritura, fuente, confianza y marca de tiempo — nunca payloads, cuerpos
SQL, secretos ni PII.

Los puntos de enforcement son inline y deny-closed. Las sesiones gestionadas de
Claude Code instalan hooks de llamadas a herramientas que llaman al punto de
enforcement de política (PEP) del motor. El motor monta este PEP de hooks por
defecto. Si resulta inaccesible durante una caída o un reinicio del motor, se
deniega toda llamada gobernada a herramientas. Planifica la disponibilidad del
motor en consecuencia. El proxy de inferencia inline y los gates MCP tools/call
y de delegación A2A aplican sus controles al tráfico encaminado por ellos; las
llamadas al modelo no pasan por el proxy de inferencia por defecto.

Esta es también la razón por la que es autoalojable y compatible con air-gap: no hay
telemetría obligatoria ni llamadas salientes al proveedor de forma predeterminada. Solo cruza
tu perímetro lo que **tú** configuras para que lo cruce — llamadas a tus API de modelos,
las salidas SIEM/webhook que conectas y un proveedor externo de embeddings si aprovisionas
uno. Olivares AI no está en esa lista: el proveedor nunca está en la ruta de datos. Solo se
le llega cuando le pides algo — `olivares upgrade`, o una descarga por suscripción de módulos
comerciales y sus actualizaciones — nunca como efecto de ejecutar. Y `olivares upgrade --endpoint` apunta incluso eso a tu propio mirror. Es un argumento
sólido para la residencia de datos, el RGPD y los entornos air-gapped.

## A dónde ir después

- **Pruébalo:** el [tutorial de la primera hora](/es/tutorials/zero-to-graph/) arranca el binario único,
  crea el primer administrador y ejecuta una sesión sobre una carpeta. Su última sección llega al grafo
  Permitido-frente-a-Observado, que requiere Olivares AI Engineer.
- **Entiéndelo:** el [resumen de arquitectura](/es/explanation/architecture/overview/)
  y el [modelo de seguridad y amenazas](/es/explanation/security/threat-model/).
- **Opéralo:** [autoalojamiento](/es/how-to/self-hosting/) y
  [instalación air-gapped](/es/how-to/air-gap-install/).

:::note[Estado]
Varias capacidades siguen en fase de diseño o planificadas.
Consulta [Límites](/es/start/honesty-and-limits/) para ver su estado.
:::
