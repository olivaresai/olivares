---
title: Límites
description: >-
  Qué hace Olivares AI hoy, qué está en fase de diseño o es posterior a v1, y qué
  el producto deliberadamente no hace. Sin capacidades inventadas.
---

:::note[Olivares AI Business]
La exportación de auditoría (`GET /v1/audit/export`, `olivares audit export`), las pruebas de árbol (`olivares audit tree verify`, `olivares audit tree prove`), los archivos en directorios y la verificación de archivos externos requieren Olivares AI Business. Todas las ediciones conservan el registro firmado, su lectura, `olivares dr backup` y la comprobación del propio registro (`olivares audit verify`, `GET /v1/audit/verify`); en las demás ediciones, las rutas y los comandos de Olivares AI Business devuelven HTTP 501 o código de salida 9. El reenvío de auditoría y las transferencias DDIL con segmentos de auditoría también requieren Olivares AI Business.
:::

Olivares AI gobierna herramientas de IA que se ejecutan en tus hosts. Si exagera lo que cubre,
da una falsa sensación de seguridad — que es peor que no tener herramienta alguna. Por eso esta página es
el contrato explícito sobre **qué corre hoy, qué está planificado y qué queda fuera de
alcance a propósito.** El resto de la documentación se atiene a ello: los comandos de los tutoriales
y de las guías how-to están pensados para ejecutarse tal como están escritos, y allí donde el producto todavía no
cubre algo, la página lo dice en lugar de dar a entender que sí lo hace.

**Entrega de eventos NATS:** El puente Core NATS y NATS JetStream requieren Olivares AI Business Identity & Scale. Olivares AI Community entrega los eventos dentro del proceso.

## Qué corre hoy

- **El binario único compila, arranca y ejecuta una primera sesión.** El binario `olivares` compila a un único artefacto estático con la UI web embebida. El [tutorial de la primera hora](/es/tutorials/zero-to-graph/) lleva una instalación nueva hasta el primer administrador, una sesión sobre una carpeta y un registro firmado verificado. Su última sección llega al access map, que requiere Olivares AI Engineer.
- **La configuración del primer arranque no requiere credenciales.** Una instalación nueva no tiene **credenciales
  por defecto**; el motor imprime un token de configuración de un solo uso en el primer arranque.
- **Las CLI oficiales de Claude Code, Antigravity, Codex, Grok Build, OpenCode, Cursor CLI y las herramientas seleccionadas del ACP Registry pueden ejecutarse como sesiones de proveedor.**
  El motor registra estos controladores al arrancar. Al iniciar una sesión, usa
  la instalación gestionada verificada más reciente y después la CLI en el `PATH`
  del motor. `OLIVARES_SESSION_RUNTIME_CLAUDE_BIN`, `OLIVARES_SESSION_RUNTIME_ANTIGRAVITY_BIN`,
  `OLIVARES_SESSION_RUNTIME_CODEX_BIN`, `OLIVARES_SESSION_RUNTIME_GROK_BIN`
  y `OLIVARES_SESSION_RUNTIME_OPENCODE_BIN` sustituyen esa resolución.
  Si no encuentra un ejecutable, rechaza el lanzamiento. Los lanzamientos van
  por un [perfil de proveedor](/how-to/operate-provider-sessions/).
  Grok Build solo funciona con su propio inicio de sesión (un código de dispositivo en
  `accounts.x.ai`, retransmitido en **Herramientas de IA**), nunca con una clave de **Proveedores**.
- **La API REST y el audit ledger son reales.** La [referencia de la API](/reference/api/)
  se renderiza desde el propio contrato OpenAPI 3.1 del producto. El audit ledger es
  append-only y hash-chained con checkpoints firmados con Ed25519, y puede exportarse
  en varios formatos SIEM.
- **Las releases están firmadas y son verificables.** Firma, procedencia SLSA, SBOM y OpenVEX pueden todos
  [verificarse](/es/how-to/verify-a-release/). Las comprobaciones sin clave verifican el material de raíz de confianza de Sigstore en línea, mientras que los bundles air-gap ofrecen verificación sin conexión para actualizaciones aisladas. La release actual es **<!-- release -->1.0.1<!-- /release -->**.

## Open core — qué es abierto vs comercial

El producto es **open core**: el binario por defecto (AGPL) es Olivares AI Community, y una línea comercial **aditiva** (Olivares AI Engineer y Olivares AI Business; código privado que no está en el repositorio público) contiene las capacidades de las ediciones de pago. Dos fronteras importan para el uso diario, y el build abierto responde por ellas con honestidad en lugar de fingirlas:

- **El SSO es Olivares AI Business.** Configurar el inicio de sesión con un proveedor de identidad de la organización —
  **OIDC** (Authorization Code + PKCE) o **SAML 2.0** (respuestas firmadas, anti-replay) — es de Olivares AI Business
  (Identity & Scale); por debajo de Olivares AI Business las rutas de configuración responden con un rechazo de edición
  (`403 edition_required`) que nombra Olivares AI Business. La compilación Community no inicia sesión a nadie por SSO: un inicio de sesión responde `501 sso_not_configured`, aunque se haya almacenado un proveedor antes. Un proveedor de identidad almacenado sigue siendo legible, y un administrador puede eliminarlo. Correr **más de un IdP activo**
  (por tenant / por dominio), la **aplicación de SSO** (exigir SSO / bloquear login con contraseña) y el
  servidor **SCIM** entrante también son de Olivares AI Business; activar un segundo IdP activo devuelve
  `multi_idp_requires_enterprise` — un límite de producto explícito, nunca un 501 falso.
- **No hay tope de usuarios: las cuentas son ilimitadas en todas las ediciones.**
  Olivares AI Community, Olivares AI Engineer y Olivares AI Business self-hosted admiten un número ilimitado
  de cuentas de usuario, sea cual sea el estado de la licencia: válida, caducada o
  inexistente. El tope de tres cuentas activas anterior al 2026-07-27 se eliminó por
  completo (el seam de asientos sigue en el código, como un no-op de compatibilidad que
  no rechaza nada), y que una licencia caduque nunca limita, desactiva ni borra una
  cuenta. El modelo comercial es un derecho por término sobre los módulos, nunca un
  cobro por asiento.
- **Lo que incluye Community.** Sesiones y chat, tus propios proveedores, un terminal, archivos, cambios y Git, los roles integrados y las reglas de denegación, el audit ledger sellado con `olivares audit verify` y las comprobaciones MCP deny-closed corren en el binario abierto. El inventario y el access map R/RW son Olivares AI Engineer: el build abierto responde `403 edition_required` nombrando Engineer. Los presupuestos y el análisis de gasto de FinOps, los frameworks e informes de cumplimiento, el envío a SIEM, el enrutamiento de líder HA activo-pasivo y el edge collector son Olivares AI Business. El build abierto los rechaza y nombra Business: una ruta de API responde `501`, un comando de CLI sale con código 9, y un servidor iniciado con un interruptor de enrutamiento de líder HA se niega a arrancar. La edición es el build que ejecutas, no una comprobación de licencia en el binario abierto. Las capacidades comerciales son código nuevo que nunca estuvo en el producto abierto, no funciones retiradas de él; qué capacidad está en qué edición se escribe una sola vez, en `docs/editions.md` del repositorio. La validación de licencia en el binario abierto es **solo atestación**: nunca habilita, deshabilita ni bloquea nada, salvo que instalar un bundle de actualización que no declara la edición community requiere una licencia vigente (consulta [Open core y licencias](/es/explanation/open-core-and-licensing/)).


## Qué está en fase de diseño

Los documentos de diseño del producto son explícitos en que buena parte
de la plataforma está en fase de diseño en algunas partes incluso allí donde el motor ya corre.
Trata la profundidad a nivel de módulo como **trabajo en curso** salvo que una página indique lo contrario.

- **La cobertura del mapa R/RW es escalonada, por diseño.** La fidelidad depende de lo que la
  fuente pueda demostrar. Es **limpia** en stores con auditoría nativa (SQL vía pgAudit,
  almacenamiento de objetos vía CloudTrail, warehouses/lakes), **con pérdidas** en algunos stores
  (documento/vector), e **imposible de reconstruir pasivamente** en otros (p. ej.
  Redis, SQLite, D1) — donde no se puede determinar lectura vs escritura, la arista se marca
  como `unknown`. La atribución es **firme** cuando una fuente lleva identidad por agente y
  colapsa a **`approximate`** cuando una cuenta de servicio compartida la oculta. El producto
  muestra esto con honestidad; no inventa certeza.
- **Las fuentes canónicas R/RW están cableadas en el `serve` de fábrica.** La raíz de composición
  registra los observadores a nivel de host — `pgaudit`, `s3cloudtrail`, `ebpf`,
  `runtime` y la fuente de introspección `mcp` — junto con los observadores de warehouse/lake
  (snowflake/databricks/bigquery/mssql/mongo/redshift/gcs/
  azure-blob/iceberg/openlineage/delta-sharing), todos configurables a través de
  `OLIVARES_SOURCES_CONFIG` (la [referencia de conectores](/es/reference/connectors/) muestra la configuración de cada tipo). Las **fuentes de documentos** de conocimiento
  (gdrive/notion/s3content) deliberadamente *no* son fuentes
  en tiempo de ejecución — se cargan bajo demanda mediante peticiones de ingesta de conocimiento. La
  [referencia de conectores](/es/reference/connectors/) marca cada tipo.
- **El valor por defecto es un binario único; el bus de eventos distribuido existe y es honesto
  sobre su semántica.** El valor por defecto corre como un único binario con un bus de eventos
  **in-process**. La **ruta de datos del collector remoto→core está construida y distribuida**: los collectors de borde
  corren conectores de fuente localmente y empujan observaciones a un core central sobre
  TLS mutuo con cert de cliente verificado, sin listener entrante (el modo `collector`, una función Olivares AI Business).
  El **bus de eventos distribuido** se distribuyó con el trabajo de scale-out: un híbrido
  que mantiene el fan-out in-process para la entrega local (backpressure bloqueante, sin
  pérdida local) y puentea eventos entre nodos sobre **NATS**, habilitado por
  `OLIVARES_BUS_CONFIG` (una configuración de bus mal configurada **falla el arranque** en lugar de
  particionar silenciosamente el bus). La entrega entre nodos se documenta con honestidad como
  **at-most-once** — las desconexiones del puente y los descartes se cuentan en métricas dedicadas,
  nunca en silencio ([monitorización](/es/how-to/monitor-with-prometheus/)).
- **La *actuación* gobernada tiene tres estados honestos: live, bajo demanda y seam.** El
  producto observa y gobierna ampliamente hoy. Un pequeño conjunto de actuaciones está **live en
  el binario por defecto** sin aprovisionamiento: la aplicación de presupuesto FinOps (un presupuesto que aplica
  en su tope deniega el gasto), el transporte de despacho de notificaciones (enruta
  una vez se configura un destino), los findings/guardrails detectivescos de seguridad, y
  el runner de sandbox sintético in-process (aislado por construcción). Crear presupuestos forma parte de Olivares AI Business; el enrutamiento de notificaciones, los findings de seguridad y el sandbox forman parte de Olivares AI Engineer. Varios más están
  **cableados bajo demanda** — el backend está construido y cableado, pero permanece **deny-closed o
  degradado hasta que un operador lo aprovisiona** vía configuración de entorno: el módulo VII (deploy)
  `apply`/`retire` (solo Olivares AI Business: `501` en Olivares AI Community, y un `503` hasta que se aprovisiona un executor), la orquestación del módulo IV
  *fire* y el despacho de voz del módulo XVI (ambos deny-closed hasta que se configura un dispatcher),
  el runtime de sandbox/red-team aislado a nivel de OS (sintético / DEGRADED hasta aprovisionar),
  la recuperación **semántica** respaldada por modelo (léxica y solo pública por
  defecto), y la *ejecución* de modelo en el módulo X (`503` hasta que se aprovisiona una credencial de inferencia).
  Lo que sigue siendo un **seam declarado y deny-closed** sin backend alguno es
  la sonda de telemetría de voz dormida (el bus de eventos distribuido salió de esta lista cuando
  se distribuyó el puente NATS — véase arriba). El
  [catálogo de módulos](/es/reference/modules/overview/) marca el estado Govern/Observe
  y Actuate de cada módulo; nada afirma actuar donde no lo hace.
- **El air-gap aplica al servidor, no a la inferencia de Claude.** El servidor
  corre completamente self-hosted y puede air-gaparse (SQLite de un solo nodo, release offline
  firmada, bundle air-gap). **El propio Claude no es autoalojable** — Anthropic no
  publica los pesos — así que cualquier *inferencia* de Claude alcanza la API de Anthropic, directamente o vía
  Bedrock/Vertex/Foundry. "Air-gapped" aquí significa que el plano de *gobierno y observación*
  y sus datos permanecen dentro de tu perímetro; **no** significa que Claude corra sin conexión.
  Los modelos que genuinamente autoalojas (p. ej. vía vLLM/Ollama bajo el módulo XXIII) pueden correr
  air-gapped; los modelos frontier brokered no.
- **La mayoría de las rutas de módulo son un contrato beta separado.** Las operaciones de módulo que usan
  los journeys de 1.0<!-- release-fixed --> (ejecuciones de sesión, espacios de trabajo, proveedores, instalaciones de herramientas,
  aprobaciones y publicación) son stable. Los demás endpoints de módulo (por
  ejemplo, el grafo del access map y el drift) no forman parte del contrato estable de
  {{core-paths}} rutas del núcleo; se publican como un documento **beta** separado: la
  [referencia de rutas de módulo](/reference/api-beta/) (servida en
  `/openapi.beta.json`). Beta significa que las formas pueden cambiar con aviso, y el
  detalle de cada campo sigue viviendo en las interfaces tipadas del producto. La
  [referencia de la API del núcleo](/reference/api/) documenta la superficie estable;
  no es toda la superficie del producto.

## Qué el producto deliberadamente **no** hace

- **Sin funciones ofensivas.** Olivares AI **no** es un framework de command-and-control
  y **no** escanea las credenciales de otras personas. El access map es una potente
  herramienta de reconocimiento *para que los defensores gobiernen su propio estate* — verlo es una
  acción privilegiada, con alcance de tenant y completamente auditada. Esta línea defensiva es
  intencional y se mantiene explícita (véase el
  [threat model](/es/explanation/security/threat-model/)).
- **Sin forwarder S2S nativo de Splunk.** Reenviar a Splunk es una *posture* documentada
  — apunta un Universal Forwarder a un fichero que el servidor añade, o empuja sobre
  Splunk HEC — **no** un emisor nativo Splunk-a-Splunk. El
  how-to de Splunk (Olivares AI Business) es explícito sobre qué stream
  es cuál.
- **Sin webhooks salientes en el contrato REST.** El documento OpenAPI no define
  `webhooks`. La entrega firmada saliente existe como un *connector de destino* de notificación
  interno, y el endpoint SCIM Security-Event-Token es un receptor *entrante*
  — ninguno es un webhook OpenAPI. Véase la
  [referencia de la API](/reference/api/).
- **El fine-tuning de modelos (módulo XXIII) es posterior a v1.** Su ausencia es una decisión, no una
  carencia.

Si encuentras un comando que no se comporta como está documentado, eso es un bug en los docs
o en el producto — por favor repórtalo.
