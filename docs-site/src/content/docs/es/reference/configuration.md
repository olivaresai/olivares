---
title: "Referencia de configuración"
description: "La superficie de configuración verificada del servidor de Olivares AI: flags de serve, variables de entorno, selección de almacén y los valores por defecto seguros que vienen de fábrica."
---

:::note[Olivares AI Business]
La exportación de auditoría (`GET /v1/audit/export`, `olivares audit export`), las pruebas de árbol (`olivares audit tree verify`, `olivares audit tree prove`), los archivos en directorios y la verificación de archivos externos requieren Olivares AI Business. Todas las ediciones conservan el registro firmado, su lectura, `olivares dr backup` y la comprobación del propio registro (`olivares audit verify`, `GET /v1/audit/verify`); en las demás ediciones, las rutas y los comandos de Olivares AI Business devuelven HTTP 501 o código de salida 9. El reenvío de auditoría y las transferencias DDIL con segmentos de auditoría también requieren Olivares AI Business.
:::

Desde 0.1, las claves de firma y los archivos de configuración sellados por KMS (CMEK) requieren el binario Olivares AI Business. Olivares AI Community conserva las claves de firma aportadas por el operador y `keys status`. Las aserciones de custodia BYOK (`OLIVARES_KEY_CUSTODY=byok`) y HYOK (`OLIVARES_LEDGER_CUSTODY=hyok`), el firmante de checkpoints fuera del host (`OLIVARES_LEDGER_SIGNER`) y `olivares audit key-transition` requieren el binario Olivares AI Business; Olivares AI Community los rechaza con el código de salida 9. Olivares AI Community rechaza una instalación con CMEK antes de abrir el almacén o crear claves. Para `dr backup` y `keys unseal`, use Olivares AI Business con el KMS del cliente; la recuperación no requiere una licencia activa.

Esta página documenta la superficie de configuración del motor — el binario único de Go llamado `olivares`. Cubre los flags que acepta el subcomando `serve`, las variables de entorno que el motor lee al arrancar, cómo se seleccionan el almacén y el policy decision point, y los valores por defecto seguros que están en efecto sin configuración alguna.

Todo lo listado aquí está tomado de las propias definiciones de comando del motor y de su raíz de composición. Cuando un ajuste no puede confirmarse en el código fuente, no se lista. Para la postura de seguridad conceptual detrás de estos valores por defecto, consulta [el modelo de seguridad](/es/explanation/security/security-model/); para el camino de extremo a extremo ejecutable, consulta [autoalojamiento](/es/how-to/self-hosting/).

:::note[Filosofía de configuración]
El motor se configura mediante flags y variables de entorno, no mediante un fichero de
configuración inabarcable. Todas las variables que lee se enumeran más abajo, generadas
a partir de las propias fuentes. Los secretos que cablean fuentes reales permanecen en
ficheros en poder del operador referenciados por variable de entorno — nunca en el
almacén. Los valores por defecto se eligen para fallar cerrado: TLS activado, sin credenciales por defecto y un token de un solo uso. Los enlaces son el comodín dual-stack (`:8443`, `:8444`): esto es un servidor, y el enlace nunca fue lo que lo hacía seguro.
:::

**Entrega de eventos NATS:** El puente Core NATS y NATS JetStream requieren Olivares AI Business Identity & Scale. Olivares AI Community entrega los eventos dentro del proceso.

## Ajustes de trazas guardados

Un administrador del sistema gestiona el mismo registro del despliegue en **Ajustes → Trazas** o con
`olivares config tracing get` y `olivares config tracing set`. Por ejemplo:

```sh
olivares config tracing set --endpoint https://collector.example:4318 --protocol http/protobuf --enabled
olivares config tracing set --enabled=false
```

Los cambios se aplican al nodo en marcha sin reiniciar sesiones y se conservan en su siguiente arranque. Las trazas
están apagadas por defecto. Al apagar la exportación se mantienen la propagación de trazas W3C y la contabilidad
propia de las sesiones. Las variables de entorno `OLIVARES_OTEL_*` y de OpenTelemetry que ya existan siguen teniendo
prioridad; la respuesta de los ajustes enumera los nombres de las que prevalecen y `olivares doctor` nombra las
presentes en el entorno de su proceso. Quita la variable del motor para usar la opción guardada. Las URL del colector
no pueden contener credenciales, consultas ni fragmentos; las entradas de credenciales del SDK siguen a disposición de
los operadores. Usa texto sin cifrar solo en una red de colector de confianza.

### Qué contiene la traza de una sesión

Los spans siguen las convenciones semánticas de OpenTelemetry para GenAI (estado: Development). Los spans
`invoke_agent`, `execute_tool` y `chat` de una sesión comparten una traza:

| Span | Uno por |
| --- | --- |
| `invoke_agent {driver}` | ejecución de una sesión, desde el lanzamiento hasta la salida (la raíz de la traza) |
| `execute_tool {tool}` | decisión gobernada sobre una llamada a una herramienta; el veredicto va en `ai.olivares.tool.decision` |
| `load_skill {skill}` | skill fijada por una asignación guardada |
| `chat {model}` | llamada a un modelo a través del proxy de inferencia |

Cada uno lleva `gen_ai.conversation.id`, la referencia de ejecución de la sesión, así que una búsqueda en el colector
por ese valor encuentra la sesión. Un span `load_skill` es una traza propia: nombra la conversación solo cuando la
asignación apunta a una sesión. Un span `execute_tool` existe solo para un llamante autenticado. Una sesión iniciada
con las trazas apagadas no tiene en su traza los spans de modelo y de herramientas hasta que se reinicia. La referencia
de ejecución y el nombre del agente salen del host con los spans, así que un destino SaaS los recibe. El contenido de
los mensajes y de los argumentos de las herramientas (`gen_ai.input.messages`, `gen_ai.output.messages`,
`gen_ai.tool.call.*`) es opcional según las convenciones y Olivares AI nunca lo adjunta.

### Destinos OTLP externos

Cuatro destinos aceptan estas trazas. Una URL con ruta se usa sin cambios, así que da la ruta completa de trazas para
los destinos que solo hablan HTTP; las credenciales van en la variable estándar `OTEL_EXPORTER_OTLP_HEADERS` (defínela
desde un archivo o gestor de secretos, sin escribir la clave en una shell), nunca en la URL. Jaeger responde a la
exportación de métricas con un 404 que el motor registra; las trazas no se ven afectadas. Los destinos locales usan
texto sin cifrar y necesitan `--collector-insecure`; úsalo solo en una red de confianza.

| Destino | Protocolo | `--endpoint` | Autenticación |
| --- | --- | --- | --- |
| Jaeger | gRPC `:4317` o HTTP `:4318` | `localhost:4317` (`grpc`) o `http://localhost:4318` (`http/protobuf`) | ninguna en localhost |
| Langfuse | solo HTTP/protobuf | `https://cloud.langfuse.com/api/public/otel/v1/traces` (autoalojado v3.22+: `http://localhost:3000/api/public/otel/v1/traces`) | `Authorization=Basic <base64 pk:sk>` y `x-langfuse-ingestion-version=4` |
| Arize Phoenix | gRPC `:4317` o HTTP `:6006` | `localhost:4317` (`grpc`) o `http://localhost:6006/v1/traces` (`http/protobuf`) | ninguna por defecto |
| Opik | solo HTTP/protobuf | `https://www.comet.com/opik/api/v1/private/otel/v1/traces` (autoalojado: `http://localhost:5173/api/v1/private/otel/v1/traces`) | nube: las cabeceras `Authorization`, `projectName` y `Comet-Workspace` |

```sh
export OTEL_EXPORTER_OTLP_HEADERS="Authorization=Basic ${AUTH_STRING},x-langfuse-ingestion-version=4"  # AUTH_STRING: base64 of pk:sk, from your secrets file
olivares config tracing set --endpoint https://cloud.langfuse.com/api/public/otel/v1/traces \
  --protocol http/protobuf --enabled
```

## El subcomando `serve`

`olivares serve` ejecuta el servidor HTTP REST/web y el servidor gRPC en un mismo proceso, con la interfaz web servida desde el mismo origen que la API. Los flags de más abajo son las entradas de configuración verificadas de ese comando.

| Flag | Por defecto | Propósito |
| --- | --- | --- |
| `--listen` | `:8443` | Dirección de escucha HTTP (API REST + interfaz web embebida). |
| `--login-trusted-proxies` | `$OLIVARES_LOGIN_TRUSTED_PROXIES`, o vacío | CIDR de proxies de confianza para la dirección de la limitación de intentos de inicio de sesión con contraseña y para el host y el esquema reenviados de una solicitud. Un valor explícitamente vacío del flag anula la variable de entorno; la política de red, la sesión y la auditoría conservan el par de transporte. |
| `--grpc-listen` | `:8444` | Dirección de escucha gRPC (API del servidor / ingesta de colector). |
| `--data-dir` | `$OLIVARES_DATA_DIR`, una instalación existente en `./olivares-data`, si no `$XDG_DATA_HOME/olivares` o `~/.local/share/olivares` | Directorio de datos: clave de firma de auditoría, material TLS y (para SQLite) el fichero del almacén. |
| `--engine` | `sqlite` | Motor de almacén: `sqlite` o `postgres`. |
| `--dsn` | vacío (fichero SQLite en el directorio de datos) | Cadena de conexión al almacén. |
| `--checkpoint-interval` | `1h` | Cada cuánto se escribe un checkpoint de auditoría firmado sobre cada cadena de tenant. `0` desactiva. |
| `--insecure` | off | Sirve HTTP/gRPC en texto plano. Peligroso; solo para desarrollo en localhost. |
| `--seed-demo` | off | Carga un estate de ejemplo sintético para demos/E2E. Se niega a arrancar en un enlace no-loopback. |

TLS está activado por defecto. Sin un `--tls-cert`/`--tls-key` suministrado, el motor garantiza un certificado autofirmado en el directorio de datos una vez, por adelantado, antes de que ningún listener acepte una conexión, de modo que tanto el servidor HTTP como el gRPC usen el mismo certificado y ninguno recaiga en texto plano. Cuando genera un certificado autofirmado registra `cert_fingerprint_sha256` (el resumen del certificado, lo que muestra un navegador) y `pin_sha256` (el resumen del SPKI de la hoja). `--pin-sha256` toma el segundo, en base64 o hex; la huella del certificado es otro resumen — se analiza sin error, 32 bytes en cualquiera de las dos escrituras, y luego falla en el handshake con `TLS SPKI pin mismatch`, que indica el valor que hay que usar.

:::caution[`--insecure` es solo loopback por intención]
`--insecure` sirve HTTP y gRPC en texto plano, lo que expondría los tokens bearer en el cable. El camino gRPC **falla cerrado**: fuera de `--insecure` el servidor se niega a construir un listener en texto plano en lugar de degradarse en silencio. Usa `--insecure` solo contra `127.0.0.1` durante el desarrollo local, nunca en una dirección publicada. La única excepción es un contenedor al que solo llega un proxy que termina TLS: configura ahí `OLIVARES_PLAIN_HTTP_BEHIND_PROXY=true` ([El proxy se ejecuta en un contenedor](/es/how-to/docker-deployment/#el-proxy-se-ejecuta-en-un-contenedor)).
:::

:::danger[`--seed-demo` es sintético y autoprotegido]
`--seed-demo` aprovisiona un administrador de demo con una **contraseña pública del árbol de fuentes** y datos de estate fabricados. Es solo para demos y E2E. El motor se niega a arrancarlo en un listener no-loopback: si `--listen` o `--grpc-listen` no son una dirección loopback, el comando sale con un error. Usa un directorio de datos desechable; nunca lo apuntes a datos reales.
:::

Un listado completo de flags — incluidos los flags exclusivos de Postgres y de TLS mutuo usados en despliegues distribuidos — está en la [referencia de CLI](/es/reference/cli/). Esta página documenta la superficie de configuración común; algunos flags avanzados rigen topologías multi-nodo descritas en [la visión general de la arquitectura](/es/explanation/architecture/overview/).

## Variables de entorno

Los tres grupos siguientes son los que un operador encuentra primero, descritos con su
comportamiento. Tras ellos aparece el inventario completo, generado a partir de las propias
fuentes del motor para que no pueda quedar por detrás del binario.

### Directorio de datos

| Variable | Efecto |
| --- | --- |
| `OLIVARES_DATA_DIR` | Directorio de datos por defecto cuando no se da `--data-dir`. Sin él, el motor usa una instalación existente en `./olivares-data`; si no, `$XDG_DATA_HOME/olivares` o `~/.local/share/olivares` — nunca el directorio de trabajo actual, que es donde dejaría claves privadas. |

El directorio de datos alberga la clave de firma de auditoría, el certificado y la clave TLS, y — para el motor SQLite — el fichero del almacén. Persístelo entre reinicios.

### Cableado de fuentes reales

| Variable | Efecto |
| --- | --- |
| `OLIVARES_SOURCES_CONFIG` | Ruta a un fichero JSON que cablea las fuentes de observación reales y los proveedores de roster de identidad antes de que arranque el motor. |

`OLIVARES_SOURCES_CONFIG` da a un servidor nuevo sus primeras fuentes de señal y, en cada arranque, sus proveedores de roster de identidad. El motor lee el fichero durante el arranque, **antes** de que arranque el runtime. Copia `sources` y `documents` a su propia lista cuando arranca y esa lista no tiene ninguno de ellos. Mientras la lista tenga alguno, ignora esa parte del fichero. Si quitas el último de la lista, quítalo también del fichero; si no, el siguiente arranque lo importa otra vez. Cámbialos en la consola o, con el servidor parado, con [`olivares sources set`](/es/reference/cli/#command-olivares-sources-set). Lee `identity`, y cada entrada de `documents` con `plugin`, en cada arranque. Un ajuste secreto contiene una referencia como `env:NOMBRE`, nunca el propio secreto.

El arranque distingue entre una variable sin establecer y un fichero configurado:

- Una variable **ausente** produce una configuración vacía, y el motor avisa de que no hay nada real cableado.
- Si el fichero configurado **falta, no se puede leer o contiene JSON inválido**, `olivares serve` **termina con código `1`**. El error empieza por `load sources operator config: OLIVARES_SOURCES_CONFIG` e incluye `refusing to start instead of silently omitting operator configuration`.
- Una lista de fuentes configurada pero **vacía** avisa de que ningún conector ingestará, de modo que el estate corre sin tráfico en vivo, en lugar de aparentar estar sano en silencio.
- Una lista de **identidad** vacía avisa de que el roster permanece vacío y la sincronización de roster es un no-op.

Si has configurado un fichero, corrige la ruta, los permisos de lectura o el JSON y reinicia. El motor se niega a omitir silenciosamente la configuración del operador. Para poblar el mapa de acceso, configura al menos una fuente — consulta [conectar una fuente](/es/how-to/connect-a-source/) y, para el camino cooperativo de Claude Code sobre OpenTelemetry y MCP, [conectar Claude Code](/es/how-to/connect-claude-code/).

### Punto de decisión de autorización (PDP)

**Edición:** el PDP externo es una capacidad de Olivares AI Business. Una compilación Olivares AI Community se niega a arrancar con `OLIVARES_PDP_ENGINE` en `cedar`, `opa` o cualquier otro valor de motor; la negativa nombra Olivares AI Business y termina con el código de salida 9. Sin definir, vacío o `none` es válido en todas las ediciones.

El policy decision point de autorización se selecciona en la raíz de composición por entorno. El motor nativo de control de acceso basado en atributos (ABAC) y el control de acceso basado en roles (RBAC) gobiernan siempre; el PDP externo, cuando se selecciona, es una capa adicional de **solo restricción** que nunca puede ampliar el acceso.

| Variable | Efecto |
| --- | --- |
| `OLIVARES_PDP_ENGINE` | Selecciona el PDP externo: `cedar`, `opa` o `none` (vacío o `none` significa solo ABAC nativo). |
| `OLIVARES_PDP_CEDAR_FILE` | Solo motor Cedar: ruta al fichero de política Cedar del operador. |
| `OLIVARES_PDP_OPA_URL` | Solo motor OPA: URL base del endpoint de Open Policy Agent. |
| `OLIVARES_PDP_OPA_PATH` | Solo motor OPA: paquete y regla de la decisión, como `olivares/allow`; el servidor consulta entonces `/v1/data/olivares/allow` en ese endpoint. |
| `OLIVARES_PDP_OPA_TOKEN` | Solo motor OPA: token bearer para el endpoint de OPA. |

Dos adaptadores se sientan detrás de una misma costura (seam): un evaluador **Cedar embebido** (el camino primario, en Go puro) y un adaptador **OPA-sobre-HTTP**. El operador elige un motor; ambos solo pueden restringir, nunca ampliar, la decisión que el RBAC integrado ya tomó.

:::note[Una configuración inválida del PDP externo impide construir el conjunto de módulos]
Si `OLIVARES_PDP_ENGINE` selecciona explícitamente un motor externo cuya configuración es inválida, no se puede construir el conjunto de módulos. Los comandos que lo construyen, incluido `serve`, notifican un error de configuración en lugar de volver silenciosamente a la autorización exclusivamente nativa. Corrige la configuración. Un `none` explícito elige deliberadamente operar sin la capa externa que solo puede restringir, mientras ABAC nativo y RBAC siguen aplicándose; no es una recuperación automática ni sustituye a una política externa obligatoria.

Un selector sin definir o vacío, o `none`, sigue siendo válido y usa la autorización nativa. Con `cedar`, el nombre del fichero de política es opcional: `OLIVARES_PDP_CEDAR_FILE` sin definir o vacío, o un fichero legible y vacío, proporciona una superposición vacía válida. Construir el adaptador OPA no envía ninguna solicitud de red ni comprueba que su endpoint sea accesible.
:::

Para el modelo deny-by-default, la naturaleza privilegiada de ver el grafo de acceso, y cómo se audita cada lectura de autorización, consulta [el modelo de seguridad](/es/explanation/security/security-model/).

Configura `OLIVARES_OTEL_PROVIDER_BAGGAGE_ALLOWLIST` como un array JSON de reglas con los campos `origin`, `key` y `values`. Cada regla permite únicamente el origen HTTP(S), la clave de baggage y los valores no secretos exactos que declara. Los límites son 16 KiB de JSON, 32 reglas, ocho valores por regla y entre 1 y 64 bytes ASCII por clave o valor. La continuación de `traceparent` y `tracestate` es independiente de esta política, y la autorización del destino también lo es.

<!-- BEGIN GENERATED olivares-env-reference: regenerate with `bash scripts/check-config-env-docs.sh --write`; do not edit by hand -->

### Complete variable reference

The table below is generated from the product's own sources: 396 variables and 12 runtime-constructed families, covering the engine, the CLI and the connectors. It is regenerated and checked against those sources on every change, so it does not fall behind the binary.

**Required** means the feature that reads the variable does not start without it; most variables are optional and the engine runs with none of them set.

| Variable | Required | Default | What it configures |
| --- | --- | --- | --- |
| `OLIVARES_ACME_DNS01_FILES` | No | none | Set by the engine on its DNS-01 helper, never by an operator: the engine's own program re-executed with `--acme-dns01-helper-v1` to build a DNS provider that reads its credentials only from files. It is the number of anonymous memory files the helper fills with that provider's credentials, never a credential itself. Only the helper reads it; the helper's environment is written whole by the engine, so a value an operator sets is never seen. |
| `OLIVARES_ACME_DNS01_PROVIDER` | No | none | Set by the engine on its DNS-01 helper, never by an operator: the engine's own program re-executed with `--acme-dns01-helper-v1` to build a DNS provider that reads its credentials only from files. It names that provider (for example `designate`), never a credential. Only the helper reads it; the helper's environment is written whole by the engine, so a value an operator sets is never seen. |
| `OLIVARES_ACTIVATE_AT_START` | No | none | Set by the engine, never by an operator: marks the `olivares activate` a server runs at its start for `OLIVARES_ACTIVATION_KEY_FILE`, so that run activates and does not restart the server it is part of. |
| `OLIVARES_ACTIVATION_KEY_FILE` | No | none | Path to a file holding the activation key from the license email, for a container (a Compose secret) or a Kubernetes pod (a Secret). A server with no activation activates with it at its start, with no prompt; an activated server renews its license with it. The key is never copied into the data directory. |
| `OLIVARES_ACTOR` | No | none | Default `--actor` for the decision-bearing eventing verbs, so a scripted change still records who made it. |
| `OLIVARES_ADMIN_DSN` | No | none | Privileged connection string the Kubernetes operator uses for schema migration, separate from the least-privilege runtime role. |
| `OLIVARES_AGENTCORE_EXPORT_CONFIG` | No | none | Path to the JSON configuration of the AgentCore usage export. |
| `OLIVARES_AGENT_GATEWAY_CONFIG` | No | none | Path to the JSON configuration of the MCP agent gateway. |
| `OLIVARES_AIRGAP` | No | `false` | Enables fail-closed zero-egress air-gap mode (`1` or `true`), wrapping outbound HTTP transports to allow only loopback and `OLIVARES_AIRGAP_ALLOW_CIDRS`, disabling online update and tool release checks, and blocking online vendor tool downloads. |
| `OLIVARES_AIRGAP_ALLOW_CIDRS` | No | none | Comma- or whitespace-separated list of IP addresses or CIDR prefixes (for example local inference servers or on-prem identity providers) permitted for outbound connections while `OLIVARES_AIRGAP=1` is active. Loopback is always permitted. |
| `OLIVARES_AIRGAP_TPM_NV_INDEX` | No | `0x01800001` | Hex or decimal TPM 2.0 NV monotonic counter index used for hardware-anchored Olivares AI Enterprise offline leases. |
| `OLIVARES_ALLOW_CLEARTEXT` | No | none | Dangerous opt-in: lets a request carrying a credential reach a NON-loopback host over plain HTTP, for surfaces with no --allow-cleartext flag of their own. |
| `OLIVARES_APPROVAL_BRIDGE_CONFIG` | No | none | Path to the JSON configuration of the bridge that routes approvals to an external system. |
| `OLIVARES_APPROVAL_ESCALATION_CONFIG` | No | none | Path to the JSON file of fallback groups: the group asked to decide an approval nobody decided in time, when the policy that governs it names none. Read only by the Olivares AI Business edition; a Community server refuses to start with it. A file that cannot be read or parsed stops the start. |
| `OLIVARES_APPROVAL_SWEEP_INTERVAL` | No | `30s` | How often pending approvals are swept for expiry and escalation, as a Go duration. `0` disables the pump. |
| `OLIVARES_AUDIT_ARCHIVE_CONFIG` | No | none | Path to the JSON settings for the Olivares AI Business Regulated Operations `s3archive` sink. Secret-bearing, so it is a file rather than a value. |
| `OLIVARES_AUDIT_ARCHIVE_DIR` | No | none | Root directory for the `dir` archive sink. |
| `OLIVARES_AUDIT_ARCHIVE_INTERVAL` | No | `24h` | How often sealed audit segments are archived, as a Go duration. |
| `OLIVARES_AUDIT_ARCHIVE_RETAIN_DAYS` | No | `2555` | How long archived audit segments are retained, in days. |
| `OLIVARES_AUDIT_ARCHIVE_SEGMENT_EVENTS` | No | none | How many events a sealed archive segment holds before the next one is started. |
| `OLIVARES_AUDIT_ARCHIVE_SINK` | No | none | Where sealed audit segments are archived: unset for off, `dir` for a local directory, `s3archive` for object storage in Olivares AI Business Regulated Operations. |
| `OLIVARES_AUDIT_LEGALHOLD_INTERVAL` | No | none | How often the long-horizon legal-hold sweep runs, as a Go duration. |
| `OLIVARES_AUDIT_LEGALHOLD_RECONCILE` | No | none | Boolean switch, not a file path, for the long-horizon legal-hold reconciler that places object-lock legal holds on the archived audit segments of tenants under an active legal hold. Read only by the Olivares AI Business edition (Regulated Operations), when the engine starts; a change takes effect after a restart. Only a value `strconv.ParseBool` accepts as true, such as `true` or `1`, turns it on; unset, false and unparsable values leave it off without an error. It also stays off unless the audit archive is configured on a sink that can place object-lock legal holds. |
| `OLIVARES_AUDIT_META_BLINDING` | No | none | Whether audit metadata commitments are written blinded, and how strictly that is required. |
| `OLIVARES_AUDIT_SIGNING_KEY` | No | none | The Ed25519 key that signs every audit event, inline: a PKCS#8 PEM or the base64 of the 64-byte key. Prefer the file form so the key never sits in a process environment. |
| `OLIVARES_AUDIT_SIGNING_KEY_FILE` | No | none | Path to the operator-held Ed25519 key that signs every audit event: a PKCS#8 PEM (`openssl genpkey -algorithm ed25519 -out <file>`) or the base64 of the 64-byte key, readable by the service account and not by others (0640 root:olivares or 0600 olivares). Keep a copy with the backups: a restore needs it. |
| `OLIVARES_AUDIT_SIGNING_KEY_WRAPPED_FILE` | No | none | Path to the audit signing key wrapped by a key management service, unwrapped at boot. |
| `OLIVARES_AUDIT_SPOOL_MAX_BYTES` | No | none | Upper bound on the on-disk audit spool before the full-spool rule applies. |
| `OLIVARES_AUDIT_SPOOL_ON_FULL` | No | none | What happens when the audit spool is full: the deny-closed posture refuses the write rather than dropping the record. |
| `OLIVARES_AUTHZEN_ALLOWED_CIDRS` | No | none | Comma-separated CIDR ranges allowed to reach the AuthZEN endpoints. Unset leaves the endpoint reachable wherever the listener is. |
| `OLIVARES_AUTHZEN_DISABLED` | No | none | Set to a true value to turn the AuthZEN decision endpoint off. |
| `OLIVARES_AUTHZEN_EXPORT_DISABLED` | No | none | Set to a true value to turn the AuthZEN export endpoint off. |
| `OLIVARES_AUTHZEN_SEARCH_DISABLED` | No | none | Set to a true value to turn the AuthZEN search endpoints off while leaving decisions on. |
| `OLIVARES_BASE_URL` | No | none | Public base URL of this engine, used where an absolute link back to it has to be produced. |
| `OLIVARES_BRIDGE_CONFIG` | No | none | Path to the JSON configuration of the bidirectional Slack, Teams and webhook thread bridge receiver. Secret-bearing, so it is a file rather than a value. |
| `OLIVARES_BUS_CONFIG` | No | none | Path to the JSON configuration of the message bus the engine publishes on. |
| `OLIVARES_CAEP_TRANSMITTER_CONFIG` | No | none | Path to the JSON configuration of the CAEP transmitter that pushes shared-signal events. |
| `OLIVARES_CATALOG_SIGNING_KEY` | No | none | Catalog signing key, inline. Prefer the file form. |
| `OLIVARES_CATALOG_SIGNING_KEY_FILE` | No | none | Path to the catalog signing key. |
| `OLIVARES_CATALOG_SIGNING_KEY_WRAPPED_FILE` | No | none | Path to the catalog signing key wrapped by a key management service. |
| `OLIVARES_CIRCUIT_BREAKER_CONFIG` | No | none | Boolean switch, not a file path despite the `_CONFIG` suffix, for the runtime circuit breaker; its per-tenant rules are not set here. Read only by the Olivares AI Business edition (AI Runtime Security), when the engine starts; a change takes effect after a restart. Unset or a `strconv.ParseBool` false value leaves the breaker off. A value that is not a boolean is logged as an error and also leaves it off. A true value turns it on when module data is available; otherwise a warning is logged and it stays off. |
| `OLIVARES_CI_TRUST_CONFIG` | No | none | Path to the JSON file of CI trust rules (at most 1 MiB, not writable by group or others) that lets a CI job exchange its platform's OIDC token for a short-lived token at POST /v1/auth/ci/token. Read only by Olivares AI Business (Identity & Scale), when the engine starts; a change takes effect after a restart. Unset leaves the route off; set but unusable, the exchange answers 503. |
| `OLIVARES_CLAUDE_ADMIN_ACTUATOR_CONFIG` | No | none | Path to the JSON configuration of the administrative actuator that applies changes at the model provider. |
| `OLIVARES_CLAUDE_ADMIN_KEY` | No | none | Administrative API key used to read identity posture from the model provider. |
| `OLIVARES_CLAUDE_ERASER_CONFIG` | No | none | Path to the JSON configuration of the erasure actuator that carries out deletion requests. |
| `OLIVARES_CLAUDE_FILES_CONFIG` | No | none | Path to the JSON configuration of the provider file inventory scan. |
| `OLIVARES_CLAUDE_INFERENCE_KEY` | No | none | API key the engine uses for its own inference calls; `ANTHROPIC_API_KEY` is read when it is unset. Unset (both) leaves the inference-backed features that need it off. For a routing policy run through `POST /v1/m/models/routing-policies/{id}/execute` or Ask Olivares, the organization's provider records win: when an active record the asking person may use serves the policy, the call runs on that record's key, with its spend held and recorded for the person; this key serves the policy (Anthropic targets only) only when no such record does, so a provider added in the console is never bypassed by a key set by hand. |
| `OLIVARES_CLAUDE_WORKSPACE_ID` | No | none | Workspace whose identity posture is read, when the administrative key spans several. |
| `OLIVARES_CLI_CONFIG` | No | none | Path to the CLI configuration file, replacing the default per-user location. Used by hermetic automation. |
| `OLIVARES_CLI_TRAMPOLINE` | No | none | Set to `1` inside a re-executed child process so the binary runs the requested subcommand instead of the outer test harness. |
| `OLIVARES_CODEX_HOOK_ACCOUNT` | No | none | Account the Codex hook client reports. |
| `OLIVARES_CODEX_HOOK_AGENT` | No | none | Agent identity the Codex hook client reports. |
| `OLIVARES_CODEX_HOOK_ORG` | No | none | Organization the Codex hook client reports. |
| `OLIVARES_CODEX_HOOK_PEP_CONFIG` | No | none | Path to the JSON configuration of the Codex hook enforcement point server. |
| `OLIVARES_CODEX_HOOK_TENANT` | No | none | Tenant the Codex hook client reports. |
| `OLIVARES_CODEX_HOOK_TOKEN` | No | none | Token the Codex hook client presents to the enforcement point. |
| `OLIVARES_CODEX_HOOK_URL` | No | none | Base URL of the enforcement point the Codex hook client calls. |
| `OLIVARES_COMMUNICATION_ACTIVATION` | No | none | REQUESTED K3 communication activation (`on` or `off`; default off), read at boot only by Olivares AI Engineer and Olivares AI Business; a Community binary logs once that the variable is ignored. `on` binds the local outbox pump witness and enables the dual runtime credential posture before the first leadership election; whether a communication credential can actually be minted is decided per launch from the EFFECTIVE readiness conjunction (store proof, sealer, directory resolver, permissions, pump), never from this flag alone. `on` needs both keyring files below; when either is not declared, cannot be opened or does not load, boot continues with K3 OFF and the cause visible (composition log, pump lane verdict `custody_unavailable`, non-effective readiness) while core, K1 and K2 serve. Only an unrecognized value is a configuration error. Where several servers share one database, a server that loses the lead for a moment keeps its sessions; with `on` it ends them when it leads again, because its new turn revokes the credentials that such a session holds. |
| `OLIVARES_COMMUNICATION_CONTENT_KEYRING_FILE` | Yes | none | Path to the JSON keyring the communication content sealer loads at boot (cmd/olivares/boot.go). Secret-bearing, so it is a file rather than a value: sealed message bodies are verified against the keys it carries, and an engine started without it cannot open content sealed by a peer that had one. |
| `OLIVARES_COMMUNICATION_CURSOR_KEYRING_FILE` | Yes | none | Path to the JSON keyring (`olivares.communication-cursor-keyring.v1`) that signs and verifies inbox cursor navigation tokens, loaded at boot through the same custody mechanism as the content keyring. Read only by Olivares AI Engineer and Olivares AI Business; a Community binary logs once that the variable is ignored. Secret-bearing, so it is a file rather than a value; a rotated-out key marked `retired_at` keeps verifying for the token retention window and is dropped afterwards, and a restart never mints a fresh key. |
| `OLIVARES_COMMUNICATION_TOKEN` | Yes | none | The session's own communication credential, injected by the session launcher and read by message commands. Reserved on the launch path; operators must not supply it. Its value is always redacted. |
| `OLIVARES_COMPUTER_USE_CONFIG` | No | none | Path to the JSON policy file of the computer-use gate. Read only by the Olivares AI Business edition (AI Runtime Security). Unset leaves the gate off; a file that cannot be read or parsed makes it deny all computer use until the file is fixed and the engine is restarted. |
| `OLIVARES_CONFIG_STRICT` | No | none | Set to `1` to make `olivares config effective` and `config validate` reject any unrecognized `OLIVARES_*` key. |
| `OLIVARES_CONSOLE_APPROVED_PORT` | No | none | Server image only, written by the root console-port step for the product service: the console port the step labeled and opened for this start. The engine serves it only when it matches the saved port; otherwise it keeps the port in force. Not an operator setting. |
| `OLIVARES_CONSOLE_IN_FORCE` | No | none | Server image only, written by the root console-port step: the console port that was labeled and open before this start, which the engine keeps serving when the requested port was refused. Not an operator setting. |
| `OLIVARES_CONSOLE_PORT_OPERATION` | No | none | Server image only, written by the root console-port step: the identifier of the port change it applied for this start, which the engine checks against the step's own unit before it serves a new port. Not an operator setting. |
| `OLIVARES_CONSOLE_PORT_REFUSAL` | No | none | Server image only, written by the root console-port step: why a requested console port was refused (base64), shown in Settings › Server address while the console keeps its port. Not an operator setting. |
| `OLIVARES_CONTENT_FIREWALL_CONFIG` | No | none | Path to the JSON policy file of the content firewall that inspects inference traffic in the inline proxy. Read only by the Olivares AI Business edition (AI Runtime Security). Unset leaves that inspection off; a file that cannot be read or parsed makes the firewall deny every request it inspects until the file is fixed and the engine is restarted. |
| `OLIVARES_CONTEXT_MAX_TOKENS` | No | none | Upper bound on the context a governed session may assemble, in tokens. |
| `OLIVARES_CONTEXT_STRATEGY` | No | none | Which strategy assembles a governed session's context when the bound is reached. |
| `OLIVARES_CREDENTIAL_MINTER_CONFIG` | No | none | Path to the JSON configuration of the per-server upstream credential minter (RFC 8693 token exchange) of the MCP gateway. Secret-bearing, so it is a file rather than a value. Under an Olivares AI Enterprise contract, the licensed engine reads this file at startup when it builds the gateway for an upstream URL. Unset keeps the static upstream credential; a file that cannot be read or parsed denies every upstream credential until the file is fixed and the engine is restarted. |
| `OLIVARES_DATA_DIR` | No | none | Data directory used when `--data-dir` is not given: audit signing key, TLS material and, for SQLite, the store file. |
| `OLIVARES_DB_MAX_CONNS` | No | none | Upper bound on pooled database connections. Unset leaves the driver default. |
| `OLIVARES_DECOY_CREDENTIALS_CONFIG` | No | none | Path to the JSON file that turns on decoy credentials: credential-shaped files with random per-session values planted in a session home, and a high-severity finding when a tool call names one or a request carries its value. Read only by the Olivares AI Business edition (AI Runtime Security). The file may be `{}`; `stop_session` makes a touch deny the call and end the session. Unset leaves the control off; a file that cannot be read or parsed makes launches refuse to start until it is fixed and the engine is restarted. |
| `OLIVARES_DEPLOY_EXECUTOR_CONFIG` | No | none | Path to the JSON configuration of the executor that applies deployment changes. |
| `OLIVARES_DR_KEK_FILE` | No | none | Path to a raw 32-byte key-encryption key for backups, for the path where a key management service does the unwrapping. |
| `OLIVARES_DR_LEAVE_OUT` | No | none | Comma-separated names of files and folders at the top of the data directory that are the administrator's own: a backup leaves them out and records them in its manifest instead of exiting 7. A name the server keeps is never left out. |
| `OLIVARES_DR_OFFSITE_ACCESS_KEY_ID_FILE` | No | none | Path to the file holding the offsite access key id, so the credential stays out of the environment. |
| `OLIVARES_DR_OFFSITE_BUCKET` | No | none | Offsite bucket for disaster-recovery bundles. Setting it turns offsite replication on. |
| `OLIVARES_DR_OFFSITE_ENDPOINT` | No | none | S3-compatible endpoint for offsite replication. Unset means AWS S3 in the configured region. |
| `OLIVARES_DR_OFFSITE_PREFIX` | No | none | Key prefix for bundles inside the offsite bucket. |
| `OLIVARES_DR_OFFSITE_REGION` | No | none | Region for offsite replication. |
| `OLIVARES_DR_OFFSITE_SECRET_ACCESS_KEY_FILE` | No | none | Path to the file holding the offsite secret access key. |
| `OLIVARES_DR_OFFSITE_SESSION_TOKEN_FILE` | No | none | Path to the file holding an offsite session token, for temporary credentials. |
| `OLIVARES_DR_PASSPHRASE_FILE` | No | none | Path to the backup passphrase file, from which the backup key-encryption key is derived. |
| `OLIVARES_DR_SCHEDULE_INTERVAL` | No | none | How often the scheduled backup runs, as a Go duration. |
| `OLIVARES_DSN` | No | none | Store connection string injected by the Kubernetes operator into the engine it manages. |
| `OLIVARES_DURABLE_BUS_CONFIG` | No | none | Path to the JSON configuration of the durable bus, for at-least-once delivery across replicas. |
| `OLIVARES_ELICITATION_MEDIATOR_CONFIG` | No | none | Path to the JSON policy file of the MCP elicitation mediator. Read only by the Olivares AI Business edition (AI Runtime Security). Unset leaves mediation off; a file that cannot be read or parsed makes the mediator deny every elicitation until the file is fixed and the engine is restarted. |
| `OLIVARES_EMBEDDINGS_BASE_URL` | No | none | Endpoint the openai-compatible embeddings provider is called at. |
| `OLIVARES_EMBEDDINGS_DIM` | No | none | Vector dimension the openai-compatible provider returns, which has to match the index. |
| `OLIVARES_EMBEDDINGS_GEO` | No | none | Region or data-residency hint sent to the openai-compatible provider. |
| `OLIVARES_EMBEDDINGS_KEY` | No | none | Api key for the openai-compatible embeddings provider. |
| `OLIVARES_EMBEDDINGS_MODEL` | No | none | Embedding model requested from the openai-compatible provider. |
| `OLIVARES_EMBEDDINGS_OPENAI_BASE_URL` | No | none | Endpoint the openai embeddings provider is called at. |
| `OLIVARES_EMBEDDINGS_OPENAI_COMPAT_BASE_URL` | No | none | Endpoint the openai-compatible embeddings provider is called at. |
| `OLIVARES_EMBEDDINGS_OPENAI_COMPAT_DIM` | No | none | Vector dimension the openai-compatible provider returns, which has to match the index. |
| `OLIVARES_EMBEDDINGS_OPENAI_COMPAT_GEO` | No | none | Region or data-residency hint sent to the openai-compatible provider. |
| `OLIVARES_EMBEDDINGS_OPENAI_COMPAT_KEY` | No | none | Api key for the openai-compatible embeddings provider. |
| `OLIVARES_EMBEDDINGS_OPENAI_COMPAT_MODEL` | No | none | Embedding model requested from the openai-compatible provider. |
| `OLIVARES_EMBEDDINGS_OPENAI_DIM` | No | none | Vector dimension the openai provider returns, which has to match the index. |
| `OLIVARES_EMBEDDINGS_OPENAI_GEO` | No | none | Region or data-residency hint sent to the openai provider. |
| `OLIVARES_EMBEDDINGS_OPENAI_KEY` | No | none | Api key for the openai embeddings provider. |
| `OLIVARES_EMBEDDINGS_OPENAI_MODEL` | No | none | Embedding model requested from the openai provider. |
| `OLIVARES_EMBEDDINGS_PROVIDER` | No | none | Which embeddings provider is used, pinning one instead of taking the first that is configured. |
| `OLIVARES_EMBEDDINGS_REQUIRE` | No | none | Set to a true value to make a missing or unusable embeddings provider a refusal rather than a degraded index. |
| `OLIVARES_EMBEDDINGS_SELF_HOSTED_BASE_URL` | No | none | Endpoint the self-hosted embeddings provider is called at. |
| `OLIVARES_EMBEDDINGS_SELF_HOSTED_DIM` | No | none | Vector dimension the self-hosted provider returns, which has to match the index. |
| `OLIVARES_EMBEDDINGS_SELF_HOSTED_GEO` | No | none | Region or data-residency hint sent to the self-hosted provider. |
| `OLIVARES_EMBEDDINGS_SELF_HOSTED_KEY` | No | none | Api key for the self-hosted embeddings provider. |
| `OLIVARES_EMBEDDINGS_SELF_HOSTED_MODEL` | No | none | Embedding model requested from the self-hosted provider. |
| `OLIVARES_EMBEDDINGS_VOYAGE_BASE_URL` | No | none | Endpoint the voyage embeddings provider is called at. |
| `OLIVARES_EMBEDDINGS_VOYAGE_DIM` | No | none | Vector dimension the voyage provider returns, which has to match the index. |
| `OLIVARES_EMBEDDINGS_VOYAGE_GEO` | No | none | Region or data-residency hint sent to the voyage provider. |
| `OLIVARES_EMBEDDINGS_VOYAGE_KEY` | No | none | Api key for the voyage embeddings provider. |
| `OLIVARES_EMBEDDINGS_VOYAGE_MODEL` | No | none | Embedding model requested from the voyage provider. |
| `OLIVARES_EVALS_MONITOR_WINDOW` | No | none | Time window the evaluation monitor scores, as a Go duration. |
| `OLIVARES_EVENTING_ALLOW_LOOPBACK` | No | none | Set to a true value to allow loopback destinations. Single-box development only, because the default refusal is what blocks server-side request forgery. |
| `OLIVARES_EVENTING_DISPATCH_INTERVAL` | No | `15s` | How often queued events are dispatched, as a Go duration. `0` disables the pump. |
| `OLIVARES_EVENTING_EGRESS_POLICY` | No | none | Path to the JSON policy that decides which destinations outbound events may reach. A policy that does not parse leaves eventing unwired rather than open. |
| `OLIVARES_EVENTING_RETENTION` | No | `168h` | How long delivered events are kept for replay, as a Go duration. |
| `OLIVARES_EVENTING_SECRET_KEY` | No | none | Key that encrypts eventing subscription signing secrets at rest. |
| `OLIVARES_EXECUTION_ENVIRONMENT_ID` | No | none | Explicit execution-environment reference for this node, read at boot by cmd/olivares/providerprofiles.go. Unset, the engine generates one identity once into `execution-environment-id` in the data directory (0600, atomic exclusive create) and reuses it; set, the value must be 1..256 printable bytes with no whitespace, colon or vertical bar, and a malformed value refuses boot instead of degrading in silence. It is REQUIRED on a topology with only shared state and no node-local data directory: there, without it, profiled session launches stay deny-closed. |
| `OLIVARES_EXTRA_ARGS` | No | none | Extra `serve` arguments appended by the packaged service unit, for operators who configure the daemon through an environment file. |
| `OLIVARES_FINOPS_ADMISSION_LEGACY_WRITERS_STOPPED_AT` | No | none | Instant every writer of the earlier FinOps admission build stopped, as an RFC 3339 time in UTC ending in `Z`. Read once at startup. Recovery retires a claim those writers left, but only once five minutes have passed since this instant and only while no row they left is dated later; empty, the default, or text that is not such an instant retires none. |
| `OLIVARES_GITPUBLISH_SWEEP_INTERVAL` | No | `1m` | How often the Git publication sweep settles stale dispatches and re-observes uncertain publications, as a Go duration. `0` disables it. |
| `OLIVARES_GIT_ACCEPTED` | No | none | Set by the engine on its Git guard subprocess, never by an operator: path to the person's Git acceptance file written by the engine alone. |
| `OLIVARES_GIT_CACHE` | No | none | Set by the engine on its Git guard subprocess, never by an operator: directory holding the guard's copies of accepted repository hooks. |
| `OLIVARES_GIT_EXEC_PATH` | No | none | Set by the engine on its Git guard subprocess, never by an operator: Git's own exec path (`git --exec-path`), where the real `git` binary and its helpers live. |
| `OLIVARES_GIT_FOLDER` | No | none | Set by the engine on its Git guard subprocess, never by an operator: registered workspace or run folder the process runs in, which `core.worktree` must remain inside. |
| `OLIVARES_GIT_FOLDERS` | No | none | Set by the engine on its Git guard subprocess, never by an operator: newline-separated list of every registered folder visible to the guard. |
| `OLIVARES_GIT_GUARD` | No | none | Set by the engine on its Git guard subprocess, never by an operator: non-empty makes the engine binary run as the Git guard regardless of its argv[0] name. |
| `OLIVARES_GIT_HOOKS` | No | none | Set by the engine on its Git guard subprocess, never by an operator: set to `none` in shared folders so Git runs no repository hooks. |
| `OLIVARES_GIT_REAL` | No | none | Set by the engine on its Git guard subprocess, never by an operator: path to the real `git` binary bound inside the guard's mount namespace when one is active. |
| `OLIVARES_GROK_HOOK_ACCOUNT` | No | none | Account the Grok Build hook client reports. |
| `OLIVARES_GROK_HOOK_AGENT` | No | none | Agent identity the Grok Build hook client reports. |
| `OLIVARES_GROK_HOOK_ORG` | No | none | Organization the Grok Build hook client reports. |
| `OLIVARES_GROK_HOOK_PEP_CONFIG` | No | none | Path to the JSON configuration of the Grok Build hook enforcement point server. Absent mounts nothing; a path given must be readable and valid or startup fails closed. |
| `OLIVARES_GROK_HOOK_TENANT` | No | none | Tenant the Grok Build hook client acts in. |
| `OLIVARES_GROK_HOOK_TOKEN` | No | none | Bearer credential the Grok Build hook client presents to the enforcement point. |
| `OLIVARES_GROK_HOOK_URL` | No | none | Endpoint of the enforcement point the Grok Build hook client calls; unset denies, deny-closed. |
| `OLIVARES_GUARDIAN_SWEEP_INTERVAL` | No | none | How often the guardian sweep runs, as a Go duration. `0` disables it. |
| `OLIVARES_HANDED_OVER_FROM` | No | none | Set by the engine, never by an operator: the image's own program, recorded when a container or pod start hands over to the licensed build in the data volume, so a restart in place runs the image's program again and picks up a newer licensed build. |
| `OLIVARES_HA_LEADER_GATE` | No | none | Set to `1` to make background loops run only on the elected leader, so a multi-replica deployment does not run them twice. Olivares AI Business edition only: a Community binary with this set refuses to start and names Olivares AI Business. |
| `OLIVARES_HA_LEADER_LABEL` | No | none | Label this replica publishes when it holds leadership, so an operator can route to the leader. Olivares AI Business edition only: a Community binary with this set refuses to start and names Olivares AI Business. |
| `OLIVARES_HITL_CONFIG` | No | none | Path to the JSON configuration of the human-in-the-loop review path. |
| `OLIVARES_HOOK_FIREWALL_CONFIG` | No | none | Path to the JSON configuration of the data-loss firewall that runs inside the hook. Unset leaves that half off. |
| `OLIVARES_HOOK_PEP_ACCOUNT` | No | none | Account the Claude Code hook client reports. |
| `OLIVARES_HOOK_PEP_AGENT` | No | none | Agent identity the Claude Code hook client reports. |
| `OLIVARES_HOOK_PEP_CONFIG` | No | none | Path to the JSON configuration of the hook enforcement point server. |
| `OLIVARES_HOOK_PEP_ORG` | No | none | Organization the Claude Code hook client reports. |
| `OLIVARES_HOOK_PEP_TENANT` | No | none | Tenant the Claude Code hook client reports. |
| `OLIVARES_HOOK_PEP_TOKEN` | No | none | Token the Claude Code hook client presents to the enforcement point. |
| `OLIVARES_HOOK_PEP_URL` | No | none | Base URL of the enforcement point the Claude Code hook client calls. |
| `OLIVARES_IMAGE_PORT_HANDOFF` | No | none | Server image only, set to `1` by the product unit's drop-in: the engine takes its console port from the root console-port step's approval instead of binding the saved port itself. Ignored in a container and outside the image. |
| `OLIVARES_IMAGE_VERSION` | No | none | Set by the engine, never by an operator: the version of the image a container or pod started from, passed to the licensed build it handed over to, which fetches the licensed build of that version when it differs. |
| `OLIVARES_INCIDENTLOOP_CONFIG` | No | none | Path to the JSON configuration of the incident close-the-loop subscriber. Read by the Olivares AI Business edition. |
| `OLIVARES_INFERENCE_PROXY_CONFIG` | No | none | Path to the JSON configuration of the governed inference proxy. |
| `OLIVARES_INGEST_TOKEN` | No | none | Bearer token the collector ingest endpoint requires from telemetry senders. |
| `OLIVARES_INSECURE` | No | none | Set to `1` to let the CLI talk to a plaintext or untrusted-TLS endpoint. Local development only. |
| `OLIVARES_INSTANCE_ID_FILE` | No | none | Path to a file holding this deployment's instance identity, 64 hex characters (the Helm chart and the operator create it in a Secret). Servers that read the same identity are one server to the license service. Without it a server is known by its machine ID or, where it has none (a container), by an identity kept in the data directory. `olivares activate --transfer` moves an existing activation to it. |
| `OLIVARES_INVITE_MAIL_DESTINATION` | No | none | Name of the email destination in the notification file, scoped to no tenant, that invitations are mailed through. Without it, and without a declared console address, invite mode is unavailable. |
| `OLIVARES_KEY_CUSTODY` | No | none | Olivares AI Business edition only. Custody posture required of the audit signing key: whether a raw on-disk key is accepted or a wrapped one is demanded. Community refuses to run with `byok` or `cmek`; unset is valid in every edition. |
| `OLIVARES_KEY_WRAP_AWS_KEY_ID` | No | none | Olivares AI Business edition only. Key identifier in AWS KMS. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_AWS_REGION` | No | none | Olivares AI Business edition only. Region of the AWS KMS key. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_AZURE_KEY_NAME` | No | none | Olivares AI Business edition only. Key name in Azure Key Vault. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_AZURE_KEY_VERSION` | No | none | Olivares AI Business edition only. Key version in Azure Key Vault. Unset uses the current version. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_AZURE_TOKEN` | No | none | Olivares AI Business edition only. Token used against Azure Key Vault. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_AZURE_TOKEN_FILE` | No | none | Olivares AI Business edition only. Path to the file holding the bearer token used against Azure Key Vault (re-read on each call). Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`). Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_KEY_WRAP_AZURE_VAULT_URL` | No | none | Olivares AI Business edition only. Azure Key Vault URL. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_GCP_KEY` | No | none | Olivares AI Business edition only. Fully qualified key version name in Google Cloud KMS. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_GCP_TOKEN` | No | none | Olivares AI Business edition only. Token used against Google Cloud KMS. Used by the backend that wraps the signing keys. |
| `OLIVARES_KEY_WRAP_GCP_TOKEN_FILE` | No | none | Olivares AI Business edition only. Path to the file holding the token used against Google Cloud KMS. Used by the backend that wraps the signing keys. Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_KEY_WRAP_KMIP_CA_FILE` | No | none | Olivares AI Business edition only. Path to the PEM CA bundle pinning the KMIP server TLS certificate. Required together with `OLIVARES_KEY_WRAP=kmip`, `OLIVARES_KEY_WRAP_KMIP_ENDPOINT`, `OLIVARES_KEY_WRAP_KMIP_KEY_ID`, `OLIVARES_KEY_WRAP_KMIP_CLIENT_CERT_FILE`, and `OLIVARES_KEY_WRAP_KMIP_CLIENT_KEY_FILE`. Readable by `olivares` (`0644` or `0640 root:olivares`). |
| `OLIVARES_KEY_WRAP_KMIP_CIPHER_MODE` | No | `aes-gcm` | Olivares AI Business edition only. KMIP wrapping cipher mode for `OLIVARES_KEY_WRAP=kmip`: `aes-gcm` (default; authenticates the envelope metadata together with the wrapped key) or `aes-kw` (RFC 3394 NIST Key Wrap). Both modes were tested against Cosmian KMS 5.30.0. |
| `OLIVARES_KEY_WRAP_KMIP_CLIENT_CERT_FILE` | No | none | Olivares AI Business edition only. Path to the PEM client certificate for mutual TLS to the KMIP server. Required with `OLIVARES_KEY_WRAP=kmip`. Readable by `olivares` (`0644` or `0640 root:olivares`). A certificate file that also holds the private key is not kept out of sessions' reach unless `OLIVARES_KEY_WRAP_KMIP_CLIENT_KEY_FILE` names the same file. |
| `OLIVARES_KEY_WRAP_KMIP_CLIENT_KEY_FILE` | No | none | Olivares AI Business edition only. Path to the PEM client private key for mutual TLS to the KMIP server. Required with `OLIVARES_KEY_WRAP=kmip`. Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`). Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_KEY_WRAP_KMIP_ENDPOINT` | No | none | Olivares AI Business edition only. KMIP server `host:port` (defaults to port `5696` when no port is given) for `OLIVARES_KEY_WRAP=kmip`. Required with `OLIVARES_KEY_WRAP_KMIP_KEY_ID` and the three KMIP TLS file variables. |
| `OLIVARES_KEY_WRAP_KMIP_KEY_ID` | No | none | Olivares AI Business edition only. KMIP Unique Identifier of the symmetric AES-256 key encryption key in the KMIP server. Required with `OLIVARES_KEY_WRAP=kmip`. |
| `OLIVARES_KEY_WRAP_KMIP_PROTOCOL_VERSION` | No | `2.1` | Olivares AI Business edition only. OASIS KMIP wire protocol version for `OLIVARES_KEY_WRAP=kmip`: `2.1` (default), `2.0`, or `1.4` (`2.1` and `2.0` tested against Cosmian KMS 5.30.0; `1.4` not tested in this release). |
| `OLIVARES_KEY_WRAP_KMIP_TLS_SERVER_NAME` | No | none | Olivares AI Business edition only. Optional TLS SNI and server-certificate hostname override for `OLIVARES_KEY_WRAP=kmip` when connecting by IP address or internal proxy name. |
| `OLIVARES_KEY_WRAP_OLD` | No | none | Olivares AI Business edition only. Previous key management backend during a rewrap migration, so keys wrapped by it can still be unwrapped. Every `OLIVARES_KEY_WRAP_*` setting has a matching `OLIVARES_KEY_WRAP_OLD_*` twin (for example `OLIVARES_KEY_WRAP_OLD_VAULT_ADDR`, `OLIVARES_KEY_WRAP_OLD_KMIP_ENDPOINT`, and the corresponding `*_CA_FILE` and `*_CLIENT_CERT_FILE` variables), read only by CLI rewrap, rotate, and unseal ceremonies; the secret-bearing `*_FILE` twins are listed individually below. Variables exported only in an operator's shell are unknown to the engine; keep such credential files under `/etc/olivares`. |
| `OLIVARES_KEY_WRAP_OLD_AZURE_TOKEN_FILE` | No | none | Olivares AI Business edition only. Path to the file holding the bearer token for the previous Azure Key Vault backend during a rewrap migration. Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`). Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_KEY_WRAP_OLD_GCP_TOKEN_FILE` | No | none | Olivares AI Business edition only. Path to the file holding the bearer token for the previous Google Cloud KMS backend during a rewrap migration. Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`). Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_KEY_WRAP_OLD_KMIP_CLIENT_KEY_FILE` | No | none | Olivares AI Business edition only. Path to the PEM client private key for the previous KMIP backend during a rewrap migration. Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`). Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_KEY_WRAP_OLD_VAULT_CLIENT_KEY_FILE` | No | none | Olivares AI Business edition only. Path to the PEM client private key for the previous Vault or OpenBao Transit backend during a rewrap migration. Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`). Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_KEY_WRAP_OLD_VAULT_JWT_FILE` | No | none | Olivares AI Business edition only. Path to the JWT file for the previous Vault or OpenBao Transit backend during a rewrap migration (`jwt` or `oidc` auth; not tested in this release). Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`). Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_KEY_WRAP_OLD_VAULT_K8S_JWT_FILE` | No | none | Olivares AI Business edition only. Path to the Kubernetes service account JWT file for the previous Vault or OpenBao Transit backend during a rewrap migration (`kubernetes` auth; not tested in this release). Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`). Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_KEY_WRAP_OLD_VAULT_SECRET_ID_FILE` | No | none | Olivares AI Business edition only. Path to the AppRole `secret_id` file for the previous Vault or OpenBao Transit backend during a rewrap migration. Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`). Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_KEY_WRAP_OLD_VAULT_TOKEN_FILE` | No | none | Olivares AI Business edition only. Path to the bearer token file for the previous Vault or OpenBao Transit backend during a rewrap migration. Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`). Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_KEY_WRAP_VAULT_ADDR` | No | none | Olivares AI Business edition only. Base HTTPS URL of the HashiCorp Vault or OpenBao server (for example `https://vault.example.internal:8200`). Required with `OLIVARES_KEY_WRAP=vault-transit`, `OLIVARES_KEY_WRAP_VAULT_KEY`, and an auth configuration (`token` or `approle` tested against HashiCorp Vault 1.18.5 and OpenBao 2.7.4). |
| `OLIVARES_KEY_WRAP_VAULT_ALLOW_INSECURE_HTTP` | No | `false` | Olivares AI Business edition only. Boolean (`true` or `false`) permitting a plain `http://` URL in `OLIVARES_KEY_WRAP_VAULT_ADDR`. Local development only; keep `false` in production. |
| `OLIVARES_KEY_WRAP_VAULT_AUTH` | No | none | Olivares AI Business edition only. Authentication method for `OLIVARES_KEY_WRAP=vault-transit`: `token` (default when `OLIVARES_KEY_WRAP_VAULT_TOKEN` or `OLIVARES_KEY_WRAP_VAULT_TOKEN_FILE` is set) or `approle` (tested); `kubernetes`, `jwt`, and `oidc` are accepted, but not tested in this release. |
| `OLIVARES_KEY_WRAP_VAULT_AUTH_MOUNT` | No | none | Olivares AI Business edition only. Override for the Vault or OpenBao auth backend mount path when using `OLIVARES_KEY_WRAP_VAULT_AUTH` (defaults to `approle`, `kubernetes`, or `jwt`). |
| `OLIVARES_KEY_WRAP_VAULT_CA_FILE` | No | none | Olivares AI Business edition only. Path to the PEM CA bundle pinning the HashiCorp Vault or OpenBao TLS certificate for `OLIVARES_KEY_WRAP=vault-transit`. Readable by `olivares` (`0644` or `0640 root:olivares`). |
| `OLIVARES_KEY_WRAP_VAULT_CLIENT_CERT_FILE` | No | none | Olivares AI Business edition only. Path to the PEM client certificate for optional mutual TLS to HashiCorp Vault or OpenBao. Set together with `OLIVARES_KEY_WRAP_VAULT_CLIENT_KEY_FILE`. Readable by `olivares` (`0644` or `0640 root:olivares`). A certificate file that also holds the private key is not kept out of sessions' reach unless `OLIVARES_KEY_WRAP_VAULT_CLIENT_KEY_FILE` names the same file. |
| `OLIVARES_KEY_WRAP_VAULT_CLIENT_KEY_FILE` | No | none | Olivares AI Business edition only. Path to the PEM client private key for optional mutual TLS to HashiCorp Vault or OpenBao. Set together with `OLIVARES_KEY_WRAP_VAULT_CLIENT_CERT_FILE`. Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`). Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_KEY_WRAP_VAULT_DERIVED` | No | `false` | Olivares AI Business edition only. Boolean (`true` or `false`) enabling Transit key derivation context for `OLIVARES_KEY_WRAP=vault-transit`. Set `true` only when the Transit key was created with `derived=true`; Vault and OpenBao reject `context` on non-derived keys. |
| `OLIVARES_KEY_WRAP_VAULT_JWT` | No | none | Olivares AI Business edition only. Inline JWT for `OLIVARES_KEY_WRAP_VAULT_AUTH=jwt` or `oidc` (not tested in this release). Prefer `OLIVARES_KEY_WRAP_VAULT_JWT_FILE`. |
| `OLIVARES_KEY_WRAP_VAULT_JWT_FILE` | No | none | Olivares AI Business edition only. Path to the file holding the JWT for `OLIVARES_KEY_WRAP_VAULT_AUTH=jwt` or `oidc` (re-read per login; not tested in this release). Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`). Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_KEY_WRAP_VAULT_JWT_ROLE` | No | none | Olivares AI Business edition only. Vault or OpenBao JWT/OIDC auth role name required together with `OLIVARES_KEY_WRAP_VAULT_AUTH=jwt` or `oidc` and `OLIVARES_KEY_WRAP_VAULT_JWT_FILE` (or `OLIVARES_KEY_WRAP_VAULT_JWT`; not tested in this release). |
| `OLIVARES_KEY_WRAP_VAULT_K8S_JWT_FILE` | No | `/var/run/secrets/kubernetes.io/serviceaccount/token` | Olivares AI Business edition only. Path to the Kubernetes service account JWT file for `OLIVARES_KEY_WRAP_VAULT_AUTH=kubernetes` (re-read per login; not tested in this release). Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`). Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_KEY_WRAP_VAULT_K8S_ROLE` | No | none | Olivares AI Business edition only. Vault or OpenBao Kubernetes auth role name required together with `OLIVARES_KEY_WRAP_VAULT_AUTH=kubernetes` (not tested in this release). |
| `OLIVARES_KEY_WRAP_VAULT_KEY` | No | none | Olivares AI Business edition only. Single-segment Transit key name (for example `olivares-kek`) in Vault or OpenBao. Required with `OLIVARES_KEY_WRAP=vault-transit`. |
| `OLIVARES_KEY_WRAP_VAULT_MOUNT` | No | `transit` | Olivares AI Business edition only. Transit secrets engine mount path in Vault or OpenBao for `OLIVARES_KEY_WRAP=vault-transit`. |
| `OLIVARES_KEY_WRAP_VAULT_NAMESPACE` | No | none | Olivares AI Business edition only. Optional `X-Vault-Namespace` header sent on Vault or OpenBao auth and Transit calls for `OLIVARES_KEY_WRAP=vault-transit`. |
| `OLIVARES_KEY_WRAP_VAULT_ROLE_ID` | No | none | Olivares AI Business edition only. AppRole `role_id` required together with `OLIVARES_KEY_WRAP_VAULT_AUTH=approle` and `OLIVARES_KEY_WRAP_VAULT_SECRET_ID_FILE` (or `OLIVARES_KEY_WRAP_VAULT_SECRET_ID`). |
| `OLIVARES_KEY_WRAP_VAULT_SECRET_ID` | No | none | Olivares AI Business edition only. Inline AppRole `secret_id` for `OLIVARES_KEY_WRAP_VAULT_AUTH=approle`. Prefer `OLIVARES_KEY_WRAP_VAULT_SECRET_ID_FILE`. |
| `OLIVARES_KEY_WRAP_VAULT_SECRET_ID_FILE` | No | none | Olivares AI Business edition only. Path to the file holding the AppRole `secret_id` for `OLIVARES_KEY_WRAP_VAULT_AUTH=approle` (re-read per login; preferred over inline `OLIVARES_KEY_WRAP_VAULT_SECRET_ID`). Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`). Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_KEY_WRAP_VAULT_TLS_SERVER_NAME` | No | none | Olivares AI Business edition only. Optional TLS SNI and server-certificate hostname override for `OLIVARES_KEY_WRAP=vault-transit`. |
| `OLIVARES_KEY_WRAP_VAULT_TOKEN` | No | none | Olivares AI Business edition only. Inline Vault or OpenBao bearer token for `OLIVARES_KEY_WRAP_VAULT_AUTH=token`. Prefer `OLIVARES_KEY_WRAP_VAULT_TOKEN_FILE`. |
| `OLIVARES_KEY_WRAP_VAULT_TOKEN_FILE` | No | none | Olivares AI Business edition only. Path to the file holding the Vault or OpenBao bearer token for `OLIVARES_KEY_WRAP_VAULT_AUTH=token` (re-read on each call; preferred over inline `OLIVARES_KEY_WRAP_VAULT_TOKEN`). Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`). Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_LEDGER_CUSTODY` | No | none | Olivares AI Business edition only. Custody posture required of the ledger checkpoint signer, the ledger counterpart of the audit key posture. Community refuses to run with `hyok`; unset is valid in every edition. |
| `OLIVARES_LEDGER_KMS_AWS_KEY_ID` | No | none | Olivares AI Business edition only. Key identifier in AWS KMS. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_AWS_REGION` | No | none | Olivares AI Business edition only. Region of the AWS KMS key. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_AWS_SIGNING_ALG` | No | none | Olivares AI Business edition only. Signing algorithm requested from AWS KMS. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_AZURE_KEY_NAME` | No | none | Olivares AI Business edition only. Key name in Azure Key Vault. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_AZURE_KEY_VERSION` | No | none | Olivares AI Business edition only. Key version in Azure Key Vault. Unset uses the current version. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_AZURE_TOKEN` | No | none | Olivares AI Business edition only. Token used against Azure Key Vault. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_AZURE_TOKEN_FILE` | No | none | Olivares AI Business edition only. Path to the file holding the bearer token used against Azure Key Vault to sign audit checkpoints (re-read on each call). Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`). Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_LEDGER_KMS_AZURE_VAULT_URL` | No | none | Olivares AI Business edition only. Azure Key Vault URL. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_GCP_KEY` | No | none | Olivares AI Business edition only. Fully qualified key version name in Google Cloud KMS. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_GCP_TOKEN` | No | none | Olivares AI Business edition only. Token used against Google Cloud KMS. Used by the backend that signs audit checkpoints. |
| `OLIVARES_LEDGER_KMS_GCP_TOKEN_FILE` | No | none | Olivares AI Business edition only. Path to the file holding the token used against Google Cloud KMS. Used by the backend that signs audit checkpoints. Variables exported only in an operator's shell are unknown to the engine; keep such files under `/etc/olivares`. |
| `OLIVARES_LEDGER_SIGNER` | No | none | Olivares AI Business edition only. Off-box checkpoint signer to use: which key management backend signs audit checkpoints instead of a local key. Community refuses to run with any value except unset, `on-box` or `ed25519`. |
| `OLIVARES_LICENSE` | No | none | License document itself, inline, for deployments that cannot mount a file. |
| `OLIVARES_LICENSED_BUILD_RECHECK` | No | `1h` | In a container or pod whose licensed build is not yet offered for the image's version, how often the engine asks the license service again, as a Go duration. |
| `OLIVARES_LICENSE_PATH` | No | none | Path to the license document on disk. Takes effect before the inline form. |
| `OLIVARES_LICENSE_PUBKEY` | No | none | Public key the engine verifies the license signature against. |
| `OLIVARES_LICENSE_SERVICE` | No | `https://licenses.olivares.ai` | Base URL of the license activation service. Must be an HTTPS address (HTTP is accepted only for loopback addresses in tests). Licenses still verify against the public key embedded in the build. |
| `OLIVARES_LIVEINGEST_INSPECT_OBSERVED_REFS` | No | none | Set to `1` to make live ingest inspect observed references, which costs more per event. |
| `OLIVARES_LOGIN_ENFORCEMENT` | No | none | Break-glass switch, not a file path, for login enforcement (require-SSO and the login IP allow-list). Read by every build when the engine starts; a change takes effect after a restart. `off`, `0`, `false`, `no` or `disabled`, in any letter case and ignoring surrounding whitespace, selects the operator break-glass; unset or any other value leaves enforcement to the posture stored through the console. A build that links the enforcement component then stops enforcing that posture regardless of what is stored, and logs a warning. A build that does not link it records the same deliberate selection: the engine skips the startup refusal it would otherwise make when this deployment has enforcement history and a posture configured, and appends a durable operator-recovery event when the node is promoted. |
| `OLIVARES_LOGIN_TRUSTED_PROXIES` | No | none | Comma-separated IPv4/IPv6 proxy CIDRs trusted to supply X-Forwarded-For for the password-login throttle address, and X-Forwarded-Host and X-Forwarded-Proto for the address a request came to (passkey relying party, step-up default, same-origin check, links). Empty trusts none: those headers from any other peer are ignored. The --login-trusted-proxies flag takes precedence, including an explicit empty value. Invalid CIDRs or empty list entries refuse startup. Read once at startup; policy, session and audit keep the transport peer. See docs/SECURITY-HARDENING.md for the 8192-byte and 64-entry request bounds. |
| `OLIVARES_LOG_LEVEL` | No | none | Minimum log level the engine emits: `debug`, `info`, `warn` or `error`. |
| `OLIVARES_MCP_TASK_KILLSWITCH_SWEEP` | No | none | How often a running MCP task is re-checked against the kill switch, as a Go duration. |
| `OLIVARES_METRICS_ALLOWED_CIDRS` | No | none | Comma-separated CIDR ranges allowed to scrape the metrics endpoint. |
| `OLIVARES_METRICS_TOKEN` | No | none | Bearer token the metrics endpoint requires. Unset leaves the endpoint unauthenticated behind whatever the listener exposes. |
| `OLIVARES_MODEL_GATEWAY_CHAT_MODE` | No | `disabled` | Activation mode for synchronous governed Chat dispatch. Unset or `disabled` keeps it off; `development_precheck` opts into the existing non-atomic, fail-open routing precheck, not a hard monetary budget. Any other value stops startup. |
| `OLIVARES_MODEL_GATEWAY_PROFILES_CONFIG` | No | none | Path to the local JSON file of immutable model-gateway execution profiles. Unset loads no profiles; an unreadable or invalid file stops startup. |
| `OLIVARES_NHI_ACTUATORS_CONFIG` | No | none | Path to the JSON configuration of the actuators that act on non-human identities. |
| `OLIVARES_NIS2INCIDENT_CONFIG` | No | none | Path to the JSON configuration of NIS2 incident reporting. Read by the Olivares AI Business edition. |
| `OLIVARES_NOTIFY_CONFIG` | No | none | Path to the JSON list of notification destinations. Secret-bearing, so it stays out of the store. |
| `OLIVARES_NOTIFY_DISPATCH_INTERVAL` | No | none | How often queued notifications are dispatched, as a Go duration. `0` disables the pump. |
| `OLIVARES_OIDC_CLIENT_ID` | Yes | none | OIDC client id for this engine. Required when the protocol is `oidc`. |
| `OLIVARES_OIDC_CLIENT_SECRET` | Yes | none | OIDC client secret for this engine. Required when the protocol is `oidc`. |
| `OLIVARES_OIDC_GROUPS_CLAIM` | No | none | ID-token or UserInfo claim carrying group membership. Unset leaves group mapping off. |
| `OLIVARES_OIDC_ISSUER` | Yes | none | OIDC issuer URL. Required when the protocol is `oidc`. |
| `OLIVARES_OLLAMA_CONTAINER_IMAGE` | No | `docker.io/ollama/ollama:latest` | Image `olivares tool start ollama --container` runs through Podman or Docker, with the engine's models directory mounted at `/models`. On an AMD host with this unset, the ROCm build is used. Read at start; the value must be an image name, not an option. An NVIDIA GPU is given as `--gpus all`, which needs the NVIDIA container toolkit on the host (on Podman, its CDI spec from `nvidia-ctk cdi generate`); without it the start fails. |
| `OLIVARES_ONBOARDING_CONFIG` | No | none | Path to the JSON configuration of the onboarding readiness assessor. Read by the Olivares AI Business edition each time `olivares enterprise readiness` runs, not when the engine starts. `{}` selects the standard profile. Unset, or a file that cannot be read or parsed, makes that command report that onboarding readiness is not configured. |
| `OLIVARES_ORCH_CADENCE_INTERVAL` | No | none | How often the orchestration cadence loop runs, as a Go duration. `0` disables it. Read only by the Olivares AI Business edition; a Community binary refuses to serve while it is set. |
| `OLIVARES_ORCH_DISPATCH_CONFIG` | No | none | Path to the JSON configuration for orchestration dispatch targets. |
| `OLIVARES_ORCH_WORKFLOW_INTERVAL` | No | `15s` | How often the orchestration workflow loop advances waiting runs, as a Go duration. Read only by the Olivares AI Business edition; a Community binary refuses to serve while it is set. |
| `OLIVARES_ORCH_WORKFLOW_MAX` | No | none | Upper bound on concurrently advancing workflow runs. Read only by the Olivares AI Business edition; a Community binary refuses to serve while it is set. |
| `OLIVARES_ORCH_WORKFLOW_STEPS_MAX` | No | none | Upper bound on the steps one workflow run may take, which stops a loop from running forever. Read only by the Olivares AI Business edition; a Community binary refuses to serve while it is set. |
| `OLIVARES_OTA_PUBKEY` | No | none | Public key the engine verifies a downloaded update bundle against. |
| `OLIVARES_OTEL_ENABLED` | No | none | Set to a true value to export traces to the endpoint of `OLIVARES_OTEL_ENDPOINT` (Olivares AI Business). Setting an endpoint turns export on as well. The local traces of Olivares AI Engineer need no setting. |
| `OLIVARES_OTEL_ENDPOINT` | No | none | OTLP endpoint traces are exported to. Falls back to the standard `OTEL_EXPORTER_OTLP_ENDPOINT`. |
| `OLIVARES_OTEL_GENAI_COMPAT` | No | none | Set to a true value to also emit the generative-AI semantic-convention attributes on spans. |
| `OLIVARES_OTEL_INSECURE` | No | none | Set to a true value to export traces over plaintext. Local development only. |
| `OLIVARES_OTEL_PROTOCOL` | No | none | OTLP protocol used for export. Falls back to the standard `OTEL_EXPORTER_OTLP_PROTOCOL`. |
| `OLIVARES_OTEL_PROVIDER_BAGGAGE_ALLOWLIST` | No | `[]` | JSON array of exact HTTP(S) origin, baggage key and non-secret control values allowed through the mounted AnthropicHTTPClient; empty denies baggage. Invalid policy reports a bounded reason once at construction and suppresses baggage without blocking inference. |
| `OLIVARES_OTEL_SAMPLE_RATIO` | No | none | Fraction of traces sampled, between 0 and 1. |
| `OLIVARES_OTEL_SERVICE_NAME` | No | none | Service name reported on exported traces. |
| `OLIVARES_PDF_RENDER_TIMEOUT` | No | `30s` | Maximum time one render of a PDF report may take, by Chromium or by the built-in writer, as a positive Go duration with units. Read by the reporting add-on for each render; with a value that is not a positive duration the default is used and the log says so. Raise it on slow hosts where a render does not fit the default. |
| `OLIVARES_PDP_CEDAR_FILE` | No | none | Olivares AI Business edition only. Path to the Cedar policy file, for the `cedar` decision point. |
| `OLIVARES_PDP_ENGINE` | No | none | Olivares AI Business edition only. External policy decision point to add on top of the native engine: `cedar`, `opa` or `none`. Community refuses serving with `cedar`, `opa` or any other engine value; unset, blank or `none` is valid there. |
| `OLIVARES_PDP_OPA_PATH` | No | none | Olivares AI Business edition only. Package and rule of the decision, such as `olivares/allow`: the server then asks the Open Policy Agent endpoint for `/v1/data/olivares/allow`. |
| `OLIVARES_PDP_OPA_TOKEN` | No | none | Olivares AI Business edition only. Bearer token for the Open Policy Agent endpoint. |
| `OLIVARES_PDP_OPA_URL` | No | none | Olivares AI Business edition only. Base URL of the Open Policy Agent endpoint, for the `opa` decision point. |
| `OLIVARES_PG_DIRECT_DSN` | No | none | PostgreSQL direct primary connection string bypassing transaction poolers (such as PgBouncer) for session-locked leader election, migrations, DR coordination, and disposition barriers. Accepts a file:/env: reference; required when OLIVARES_PG_POOL_MODE=transaction. Maintenance and DR commands (dr restore, db directory, pg_dump over AdminDSN) always require direct primary DSNs. |
| `OLIVARES_PG_POOL_MODE` | No | `session` | PostgreSQL connection pooling mode: `session` or `transaction` (PgBouncer transaction pooling with tx-local search_path re-pinning and mandatory OLIVARES_PG_DIRECT_DSN separation). |
| `OLIVARES_PII_TOKENS_CONFIG` | No | none | Path to the JSON configuration of the reversible PII token flow for session MCP tools. Read only by the Olivares AI Business edition (AI Runtime Security). Unset leaves tool arguments and results untouched; a file that cannot be read or parsed makes the engine refuse every token restore and withhold every session tool result until the file is fixed and the engine is restarted. |
| `OLIVARES_PIV_CONFIG` | No | none | Path to the JSON configuration for Olivares AI Business Identity & Scale smart-card privileged login. Community refuses serving with this setting; data backup remains available. |
| `OLIVARES_PLAIN_HTTP_BEHIND_PROXY` | No | none | Serves plain HTTP on the API and gRPC listeners, for a server behind a reverse proxy that terminates TLS: `true` or `false`. It is `--insecure --insecure-allow-public-bind` as one setting, for a container. The server refuses to start with it unless `OLIVARES_PUBLIC_URL` is the https:// address of the proxy. Nothing on those ports is encrypted, so never publish them. `--insecure`, given with either value, wins over this variable. Read at start-up only, by `serve`. |
| `OLIVARES_PLUGIN` | No | none | Handshake cookie an out-of-process connector plugin must present. Set by the engine when it launches the plugin, not by the operator. |
| `OLIVARES_POLICY_MAX_STALENESS` | No | none | How stale a cached policy decision may be before it is refused, as a Go duration. |
| `OLIVARES_POLICY_SIGNING_KEY` | No | none | Policy bundle signing key, inline. Prefer the file form. |
| `OLIVARES_POLICY_SIGNING_KEY_FILE` | No | none | Path to the policy bundle signing key. |
| `OLIVARES_POLICY_SIGNING_KEY_WRAPPED_FILE` | No | none | Path to the policy signing key wrapped by a key management service. |
| `OLIVARES_PQC_POSTURE_CONFIG` | No | none | Path to the JSON configuration of the post-quantum posture assessor. Read by the Olivares AI Business edition each time `olivares enterprise pqc-posture` runs, not when the engine starts. `{}` selects CNSA 2.0 with a 2033 target year. Unset, or a file that cannot be read or parsed, makes that command report that PQC posture is not configured. |
| `OLIVARES_PRIVATE_TEMP_V1` | No | none | Set by the engine on a confined session's child, never by an operator: it carries the child's private temporary directories from its launch to its process init, which removes it before the session's program starts. A value a launch names itself is dropped. |
| `OLIVARES_PUBLIC_URL` | No | none | The address a browser reaches this console at, as scheme://host[:port]. It is what the startup panel prints and what the WebAuthn relying party is derived from, and it is independent of the listen address. The --public-url flag wins over this variable, and passing that flag empty clears it. Read at start-up only: a change takes a restart. Refused values are reported by field and failure class and are never echoed, and support bundles keep this value redacted. |
| `OLIVARES_RATELIMIT_CONFIG` | No | none | Path to the JSON rate-limit policy the engine applies to its own endpoints. Without it, each person of an organization writes up to 20 requests per second (bursts of 40) and reads up to 50 (bursts of 100), and the people of one organization together up to 1000 writes per second (bursts of 2000) and 2500 reads (bursts of 5000); the policy's tiers `default` and `organization` change them. |
| `OLIVARES_RATELIMIT_STORE` | No | none | Where rate-limit counters live, which decides whether limits are per replica or shared. |
| `OLIVARES_RENDER_INSPECTOR_CONFIG` | No | none | Path to the JSON policy file of the inspector for rendered MCP App content. Read only by the Olivares AI Business edition (AI Runtime Security). Unset leaves that inspection off; a file that cannot be read or parsed makes the inspector deny all rendered content until the file is fixed and the engine is restarted. |
| `OLIVARES_REPORTING_CONFIG` | No | none | Path to the JSON configuration of the reporting add-on. Read by the Olivares AI Business edition. |
| `OLIVARES_REPORTING_SCHEDULE_INTERVAL` | No | none | How often scheduled reports are generated, as a Go duration. |
| `OLIVARES_REPORT_CACHE_DIR` | No | none | No longer used: the server keeps generated reports in memory, for up to an hour. Remove the setting, and delete the report files an earlier version left in the directory. |
| `OLIVARES_REPORT_MAIL_DESTINATION` | No | none | Name of the email destination in the notification file that scheduled reports are mailed through, as the schedule's tenant: the destination's tenants list applies. Read only by the Olivares AI Business edition. Without it, or without a declared console address, a schedule refuses recipients. |
| `OLIVARES_RETENTION_GOVERNOR_CONFIG` | No | none | Path to the JSON configuration of the regulatory retention-floor governor. Read only by the Olivares AI Business edition (Regulated Operations), when the engine starts. Unset enforces no retention floor; a file that cannot be read or parsed floors every retention class at 100 years until the file is fixed and the engine is restarted. |
| `OLIVARES_RETENTION_SWEEP_INTERVAL` | No | none | How often the retention sweep deletes data past its retention window, as a Go duration. Read only by the Olivares AI Business edition; Community runs no sweep and ignores it. |
| `OLIVARES_RTBF_DEPTH_CONFIG` | No | none | Path to the JSON configuration of the RTBF crypto-shred coordinator. Read only by the Olivares AI Business edition (Regulated Operations), when the engine starts. Unset leaves open-core crypto-shredding unchanged; a file that cannot be read or parsed blocks every shred until the file is fixed and the engine is restarted. |
| `OLIVARES_SAML_ACS_URL` | Yes | none | Assertion consumer service URL of this service provider, where the identity provider posts the assertion. |
| `OLIVARES_SAML_EIDAS_MIN_LOA` | No | none | Minimum eIDAS Level of Assurance URI required on SAML assertions (`http://eidas.europa.eu/LoA/substantial` or `http://eidas.europa.eu/LoA/high`). Unset leaves eIDAS LoA enforcement off. |
| `OLIVARES_SAML_EMAIL_ATTRIBUTE` | No | none | Assertion attribute carrying the user's email. Unset tries the common attribute names. |
| `OLIVARES_SAML_GROUPS_ATTRIBUTE` | No | none | Multi-valued assertion attribute carrying group membership. Unset leaves group mapping off. |
| `OLIVARES_SAML_IDP_METADATA_URL` | No | none | Identity-provider metadata URL, from which the SAML endpoints and certificate are read. |
| `OLIVARES_SAML_IDP_SSO_URL` | No | none | Identity-provider single sign-on URL, for the path where metadata is not fetched. |
| `OLIVARES_SAML_SP_CERT_PEM` | No | none | Service-provider encryption certificate in PEM, published as the encryption key descriptor. |
| `OLIVARES_SAML_SP_ENTITY_ID` | Yes | none | Entity id this engine presents as the SAML service provider. Required when the protocol is `saml`. |
| `OLIVARES_SAML_SP_KEY_PEM` | No | none | Service-provider encryption private key in PEM, which decrypts encrypted assertions. |
| `OLIVARES_SAML_SP_SIGN_CERT_PEM` | No | none | Service-provider signing certificate in PEM, published as the signing key descriptor. |
| `OLIVARES_SAML_SP_SIGN_KEY_PEM` | No | none | Service-provider signing private key in PEM, which signs authentication requests. |
| `OLIVARES_SANDBOX_RUNTIME_CONFIG` | No | none | Path to the JSON configuration of the sandbox runtime that isolates agent execution. |
| `OLIVARES_SECRETREF_AWS_REGION` | No | none | Region used for AWS Secrets Manager references. Falls back to `AWS_REGION` and `AWS_DEFAULT_REGION`. |
| `OLIVARES_SECRETREF_AZURE_API_VERSION` | No | none | Azure Key Vault API version requested. |
| `OLIVARES_SECRETREF_AZURE_TOKEN` | No | none | Token used against Azure Key Vault. |
| `OLIVARES_SECRETREF_AZURE_TOKEN_FILE` | No | none | Path to the file holding the token used against Azure Key Vault for secret references. Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`) under `/etc/olivares`. |
| `OLIVARES_SECRETREF_AZURE_VAULT_URL` | No | none | Default Azure Key Vault URL for references that do not name one. |
| `OLIVARES_SECRETREF_GCP_ENDPOINT` | No | none | Endpoint override for Google Secret Manager. |
| `OLIVARES_SECRETREF_GCP_PROJECT` | No | none | Default Google Cloud project for Secret Manager references that do not name one. |
| `OLIVARES_SECRETREF_GCP_TOKEN` | No | none | Token used against Google Secret Manager. |
| `OLIVARES_SECRETREF_GCP_TOKEN_FILE` | No | none | Path to the file holding the token used against Google Secret Manager for secret references. Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`) under `/etc/olivares`. |
| `OLIVARES_SECRETREF_INFISICAL_ENV` | No | none | Default Infisical environment for references that do not name one. |
| `OLIVARES_SECRETREF_INFISICAL_TOKEN` | No | none | Token used against Infisical. |
| `OLIVARES_SECRETREF_INFISICAL_TOKEN_FILE` | No | none | Path to the file holding the token used against Infisical for secret references. Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`) under `/etc/olivares`. |
| `OLIVARES_SECRETREF_INFISICAL_URL` | No | none | Base URL of the Infisical server secret references resolve against. |
| `OLIVARES_SECRETREF_INFISICAL_WORKSPACE_ID` | No | none | Default Infisical workspace for references that do not name one. |
| `OLIVARES_SECRETREF_K8S_APISERVER` | No | none | Kubernetes API server secret references resolve against. |
| `OLIVARES_SECRETREF_K8S_CA_FILE` | No | none | Path to the certificate authority bundle used to verify the Kubernetes API. |
| `OLIVARES_SECRETREF_K8S_TOKEN_FILE` | No | none | Path to the service-account token file used against the Kubernetes API. |
| `OLIVARES_SECRETREF_VAULT_ADDR` | No | none | Address of the HashiCorp Vault server secret references resolve against. Falls back to `VAULT_ADDR`. |
| `OLIVARES_SECRETREF_VAULT_NAMESPACE` | No | none | Vault namespace secret references resolve in. Falls back to `VAULT_NAMESPACE`. |
| `OLIVARES_SECRETREF_VAULT_TOKEN` | No | none | Token used against HashiCorp Vault. |
| `OLIVARES_SECRETREF_VAULT_TOKEN_FILE` | No | none | Path to the file holding the token used against HashiCorp Vault for secret references. Keep owned by `olivares` (`0600`) or `root:olivares` (`0640`) under `/etc/olivares`. |
| `OLIVARES_SECRET_STORE_KEY` | No | none | Key that encrypts operator secrets held in the store. |
| `OLIVARES_SERVERTOOL_EGRESS_CONFIG` | No | none | Path to the JSON grants file of the egress gate for provider server tools (web search, web fetch, code execution) in the inline proxy. Read only by the Olivares AI Business edition (AI Runtime Security). Unset keeps those tools observe-only; a file that cannot be read or parsed denies every recognized egress server tool until the file is fixed and the engine is restarted. |
| `OLIVARES_SERVER_URL` | No | none | Base URL of the engine the CLI talks to, when `--server` is not given. |
| `OLIVARES_SESSIONS_AGENT_BOOTSTRAP_LISTEN` | No | none | Listen address of the agent enrollment endpoint, as `host:port`: the server-only TLS endpoint where a node agent enrolls with a one-use token before it holds a certificate. Read at startup. Set it together with `OLIVARES_SESSIONS_AGENT_LINK_LISTEN`: one without the other stops the start. With neither set, Olivares AI Business listens on `:7444` on every interface, and Olivares AI Engineer on loopback for this server's own node. A Community binary has no such listener and refuses to serve while it is set. |
| `OLIVARES_SESSIONS_AGENT_LINK_LISTEN` | No | none | Listen address of the agent link, as `host:port`: the mutual-TLS endpoint that enrolled node agents dial. Read at startup. Set it together with `OLIVARES_SESSIONS_AGENT_BOOTSTRAP_LISTEN`: one without the other stops the start. With neither set, Olivares AI Business listens on `:7443` on every interface, and Olivares AI Engineer on loopback for this server's own node. A Community binary has no such listener and refuses to serve while it is set. |
| `OLIVARES_SESSIONS_MANAGED_STOP_ADMISSION_TIMEOUT` | No | `10s` | Maximum time to admit a managed Stop request, as a positive Go duration with units. Read at startup; invalid or nonpositive values prevent startup. This does not bound process teardown. |
| `OLIVARES_SESSIONS_SFTP_LISTEN` | No | none | Address (`host:port`) on which the engine accepts SFTP and SCP to a folder. Unset, nothing listens and the console shows no Connect card. It needs the operating system's `sftp-server` (on Debian and Ubuntu the `openssh-sftp-server` package, which the Olivares package only suggests: install it with `sudo apt install --no-install-recommends openssh-sftp-server` so that it brings no SSH server; on the rpm family the `openssh-server` package, which you install yourself and which the Olivares package does not pull in) and Landlock; without them it stays off and says why in the log. With SELinux enforcing, choose a port that no other service has in `semanage port -l` and label it once before you restart; the SELinux guide and the server's log give the command that checks the port and labels it. |
| `OLIVARES_SESSION_BUDGET_AVAILABILITY` | No | none | Whether session budget enforcement is required, and what happens when the budget service cannot answer. |
| `OLIVARES_SESSION_CONFINEMENT` | No | `auto` | Whether session launches require full process and filesystem confinement (`required`) even on a single-person server, refusing to start when a private PID and mount namespace cannot be built instead of falling back to the host process view. `auto` (or unset) uses a private process view wherever available and allows the single-person fallback only where a host cannot mount a private `/proc`. |
| `OLIVARES_SESSION_CONTAINER_IMAGE` | No | `localhost/olivares-session:latest` | Image that container sessions (`isolation=container`) run in. It must hold what the tool shells out to, such as git and a shell, and run the host's tool program, which is mounted into it read-only. |
| `OLIVARES_SESSION_CONTAINER_RUNTIME` | No | `auto` | Container runtime for `isolation=container` and for `olivares tool start ollama --container`: `auto` uses podman, then docker, whichever is installed; `podman` or `docker` pins one; `off` turns both off. Read at engine start. |
| `OLIVARES_SESSION_CONTEXT_AVAILABILITY` | No | none | Whether session context governance is required, and what happens when the context service cannot answer. |
| `OLIVARES_SESSION_KILLSWITCH_SWEEP` | No | `15s` | How often an active session is re-checked against the kill switch, as a Go duration. `0` leaves only the check at launch. |
| `OLIVARES_SESSION_MAX_PER_USER` | No | `0` | Most sessions one person may have running at once; the next launch is refused with a 429 and one sentence. `0` sets no cap. Resuming a session counts as a launch. |
| `OLIVARES_SESSION_MEMORY_MAX` | No | `50%` | Memory ceiling of each session, as systemd's `MemoryMax=` takes it: `8G`, `50%` of the host's memory, or `infinity`. A session that passes it, swap included, is killed alone while the engine and the other sessions keep running. It needs a user manager for the engine's user (the deb and rpm packages enable one for `olivares`, and a user service installed with `--user` asks for one; elsewhere `sudo loginctl enable-linger <user>`) and a session confined by Landlock with a mount namespace of its own. The engine checks when it starts: a host that cannot give either starts sessions without the ceilings and says why, in the engine's log, on each session, in the console's security posture and in `olivares doctor` (session-ceilings), with the step that gives them. |
| `OLIVARES_SESSION_PEP_TOKEN_FILE` | No | none | Path to the file holding the token the session enforcement point requires. |
| `OLIVARES_SESSION_PEP_URL` | No | none | Base URL of the policy enforcement point a governed agent session calls before acting. |
| `OLIVARES_SESSION_RUNTIME_ANTIGRAVITY_BIN` | No | none | Pinned official Antigravity ACP (`agy_acp_server.par`) executable the session runtime may operate; unset, the Antigravity ACP build installed on this node is found when a session launches. |
| `OLIVARES_SESSION_RUNTIME_BASE_URL` | No | none | Base URL the launched session runtime calls back to. |
| `OLIVARES_SESSION_RUNTIME_CLAUDE_BIN` | No | `claude` | Executable the session runtime launches. |
| `OLIVARES_SESSION_RUNTIME_CODEX_BIN` | No | none | Explicit override selecting the official Codex executable instead of the newest verified managed install or `codex` on the engine's `PATH`. The driver is registered at boot even when unset; launch is refused if no executable resolves. |
| `OLIVARES_SESSION_RUNTIME_CURSOR_BIN` | No | none | Pinned official Cursor CLI (`agent`) executable the session runtime may operate; unset, the Cursor CLI installed on this node is found when a session launches. |
| `OLIVARES_SESSION_RUNTIME_GEMINI_BIN` | No | none | Pinned official Gemini CLI executable the session runtime may operate; unset, the Gemini CLI installed on this node is found when a session launches. |
| `OLIVARES_SESSION_RUNTIME_GROK_BIN` | No | none | Explicit override selecting the official Grok executable instead of the newest verified managed install or `grok` on the engine's `PATH`. The driver is registered at boot even when unset; launch is refused if no executable resolves. |
| `OLIVARES_SESSION_RUNTIME_OPENCODE_BIN` | No | none | Explicit override selecting the official OpenCode executable instead of the newest verified managed install or `opencode` on the engine's `PATH`. The driver is registered at boot even when unset; launch is refused if no executable resolves. |
| `OLIVARES_SESSION_RUNTIME_TOKEN_FILE` | No | none | Path to the file holding the session runtime's credential, refreshed by rotation. |
| `OLIVARES_SESSION_RUNTIME_TOKEN_TTL` | No | `15m` | Lifetime of a minted session runtime credential, as a Go duration. |
| `OLIVARES_SESSION_RUNTIME_WIF` | No | none | Whether the session runtime takes its credential from workload identity federation instead of a token file. |
| `OLIVARES_SESSION_RUNTIME_WIF_RULE` | No | none | Which federation rule the session runtime exchanges its workload identity under. |
| `OLIVARES_SESSION_STARTS_AT_ONCE` | No | `0` | How many session tools may be launched, and how many may initialize, at the same moment on this server. Starts beyond it wait in a queue, and a waiting session shows its place among the waiting sessions of the same person, in the console and in `olivares session show`. A person with no other session starting waits only for a place to launch, never for another person's tool to initialize, and a Claude Code session holds its place only while it is launched. Every other tool initializes once at a time in each tool home, whatever this says. `0` or unset lets the host decide: one per processor, at most one per GiB of memory, at least one. Read at engine start. |
| `OLIVARES_SESSION_TASKS_MAX` | No | `16384` | Most processes and threads one session may have, as systemd's `TasksMax=` takes it. Past it the session cannot fork. Applied through the same scope as `OLIVARES_SESSION_MEMORY_MAX`, on the same conditions; too small a value shows as "Failed to fork". |
| `OLIVARES_SESSION_TMP_MAX` | No | `1G` | Most that each of a session's and a terminal's own `/tmp` and `/var/tmp` may hold: a size with `K`, `M`, `G` or `T` (powers of 1024), from `1M`; each may also hold one file or directory per 4 KiB of it. Every confined session, terminal and tool command has a `/tmp` and a `/var/tmp` of its own, in memory, that no other session or terminal sees, its person's included, and that goes with it: a session's AI tool and its terminal each have their own, and share the session's folder and the person's `$TMPDIR`. A write past the limit fails in that session alone with "No space left on device", and what it holds counts toward `OLIVARES_SESSION_MEMORY_MAX`. A session in a container gets the same size limit (its number of files is the container runtime's default). On a host that cannot give a session a view of only its own processes, `/tmp` and `/var/tmp` stay the server's and are not writable, and the session's confinement says so. Any other value refuses every session launch, naming the setting. Read at each launch. |
| `OLIVARES_SESSION_WORKTREE_BRANCH_PREFIX` | No | `olivares/` | Prefix of the branch a session gets when it is started with a new git worktree; git checks the resulting branch name. |
| `OLIVARES_SESSION_WORKTREE_DIR` | No | none | Directory that holds the git worktrees of sessions started with a new worktree; the default is session-worktrees in the data directory. |
| `OLIVARES_SETUP_TOKEN` | No | none | The one-time setup token of the first page, chosen by whoever installs the server in place of the one it makes and prints in its log: at least 32 random characters, for example from `openssl rand -hex 32`. The server refuses to start with a short or guessable one. Read at start-up only while no account exists, and useless after that. Anyone who administers the container can read it there; `OLIVARES_SETUP_TOKEN_FILE` keeps it in a file. |
| `OLIVARES_SETUP_TOKEN_FILE` | No | none | Path to a file holding the setup token, for a Compose or Kubernetes secret, in place of `OLIVARES_SETUP_TOKEN`; the server refuses to start with both. |
| `OLIVARES_SIEM_FORWARD_INTERVAL` | No | none | How often signed ledger records are forwarded to the configured SIEM, as a Go duration. Read only by the Olivares AI Business edition; a Community binary refuses to serve while it is set. |
| `OLIVARES_SOURCES_CONFIG` | No | none | Path to the JSON file that wires real observation sources and identity roster providers before the engine starts. |
| `OLIVARES_SSO_PROTOCOL` | No | none | Single sign-on protocol to wire: `oidc` or `saml`. Unset means no federation, and the endpoints report it rather than half-wiring one. |
| `OLIVARES_SSO_SECRET_KEY` | No | none | Key that encrypts the federation client secret and service-provider private keys at rest. |
| `OLIVARES_TARGET_BINDING_KEY` | No | none | Key that binds an orchestration target to this deployment, inline. Prefer the file form. |
| `OLIVARES_TARGET_BINDING_KEY_FILE` | No | none | Path to the orchestration target binding key. |
| `OLIVARES_TENANT` | No | none | Default tenant for CLI commands, when `--tenant` is not given. |
| `OLIVARES_THREATINTEL_CONFIG` | No | none | Path to the JSON configuration of threat-intelligence ingest. Read by the Olivares AI Business edition. |
| `OLIVARES_THREATINTEL_SIGNING_KEY` | No | none | Signing key for threat-intelligence bundles the engine publishes. |
| `OLIVARES_TOKEN` | No | none | API token the CLI authenticates with, when no token flag such as `--token-file` is given. |
| `OLIVARES_TOOL_MIRROR_DIR` | No | none | Directory containing `tools-index.v1.json` and SHA-256 verified official AI tool archives for offline or air-gapped installation. Defaults to `<data-dir>/airgap/tools` when `OLIVARES_AIRGAP=1` is active. |
| `OLIVARES_TOOL_PIN_CONFIG` | No | none | Path to the optional JSON configuration (`require_pin_approval`) of the MCP tool-pin store, which the Olivares AI Business edition runs whether or not this is set. Read when the engine starts. Unset keeps trust on first use; a file that cannot be read or parsed requires operator approval for unknown tools until the file is fixed and the engine is restarted. |
| `OLIVARES_TOOL_RELEASE_CHECK` | No | none | Turns on the background check of each installed AI tool's newest release, which shows «Update to x» on the AI tools page. Off by default. On (`true` or `1`), a served, writable engine asks each installed tool's vendor release channel every 6 hours, starting at boot; nothing else is sent. Read when the engine starts. |
| `OLIVARES_TOTP_SEED_KEY` | No | none | Base64-encoded 32-byte key that seals TOTP seeds at rest. Set the same key on HA nodes; when unset, the engine creates a private totp-seed.key in its data directory. |
| `OLIVARES_UPDATE_CHANNEL` | No | none | Release channel the update check asks for, such as `stable`. |
| `OLIVARES_UPDATE_ENDPOINT` | No | none | Base URL the update check queries. Unset leaves the update check off. |
| `OLIVARES_UPGRADE_TOKEN` | No | none | Download token `olivares upgrade` presents when fetching a build from a credentialed repository. |
| `OLIVARES_VECTOR_API_KEY` | No | none | API key for the external vector index. |
| `OLIVARES_VECTOR_BACKEND` | No | none | Which vector index backs knowledge search. Unset keeps the in-process index, which is the air-gapped default. |
| `OLIVARES_VECTOR_DIM` | No | none | Vector dimension of the index, which has to match the embeddings model. |
| `OLIVARES_VECTOR_DSN` | No | none | Connection string for the external vector index. |
| `OLIVARES_VECTOR_NAMESPACE` | No | `knowledge_ann` | Table or collection the vector index writes to. |
| `OLIVARES_VECTOR_TIMEOUT` | No | none | Per-request timeout for the vector index, as a Go duration. |
| `OLIVARES_VOICE_CALL_CONFIG` | No | none | Path to the JSON configuration of the inbound voice webhook. |
| `OLIVARES_VOICE_DISPATCH_CONFIG` | No | none | Path to the JSON configuration of outbound voice dispatch. |
| `OLIVARES_WEBAUTHN_ORIGINS` | No | none | Comma-separated origins accepted for WebAuthn ceremonies. |
| `OLIVARES_WEBAUTHN_RPID` | No | none | WebAuthn relying-party id for the privileged-login flow. It has to match the site's registrable domain. |
| `OLIVARES_WEBAUTHN_RP_NAME` | No | none | Display name of the WebAuthn relying party, as shown by the authenticator. |
| `OLIVARES_WIF_BASE_URL` | No | none | Endpoint the workload identity exchange is performed against. |
| `OLIVARES_WIF_REFRESH_SLACK` | No | `60s` | How long before expiry a federated credential is refreshed, as a Go duration. |
| `OLIVARES_WIF_SPIFFE_SOCKET` | No | none | Path to the SPIFFE workload API socket the engine fetches its identity from. |
| `OLIVARES_WIF_TRUST_DOMAIN` | No | none | SPIFFE trust domain accepted for workload identity. |
| `OLIVARES_WORK_OUTBOX_INTERVAL` | No | none | How often the work-kernel outbox is drained, as a Go duration. `0` disables the pump. |
| `OLIVARES_WORK_SESSION_ID` | No | none | Session identity set by the engine in a launched tool; session show, events and peers resolve self or current from it. It does not grant permissions. |
| `OLIVARES_WORK_TOKEN` | No | none | The session's own scoped work credential, injected by the session launcher and read by work commands. Operators must not supply it. Its value is always redacted. |

### Variable families

These prefixes name families whose member variables are built at runtime: the per-provider and per-backend keys the engine composes from a provider name. The concrete members it composes are in the table above.

| Prefix | Required | Default | What it configures |
| --- | --- | --- | --- |
| `OLIVARES_CODEX_HOOK_` | No | none | Family prefix for the Codex hook client and server settings listed above. |
| `OLIVARES_CREDENTIAL_` | No | none | Family prefix for the variables the credential broker sets on a session's child to locate its helpers (the generated ssh configuration, one proxy URL per API credential). The session reads them; the engine does not. OLIVARES_CREDENTIAL_MINTER_CONFIG shares the prefix and is the engine's own input, documented on its own row. Olivares AI Business. |
| `OLIVARES_EMBEDDINGS` | No | none | Family stem for the unprefixed embeddings settings, which configure the OpenAI-compatible provider. |
| `OLIVARES_EMBEDDINGS_` | No | none | Family prefix from which the per-provider embeddings keys are built, by appending the provider name and then the setting. |
| `OLIVARES_GROK_HOOK_` | No | none | Family prefix for the Grok Build hook client and server settings listed above. |
| `OLIVARES_KEY_WRAP` | No | none | Olivares AI Business edition only (Olivares AI Engineer and Olivares AI Community do not include it). Key management backend that wraps signing keys and sealed operator configs: `aws-kms`, `gcp-kms`, `azure-kv`, `vault-transit` (tested against HashiCorp Vault 1.18.5 and OpenBao 2.7.4 Transit with `token` and `approle` auth), or `kmip` (tested against Cosmian KMS 5.30.0 over OASIS KMIP 2.1/2.0 with mutual TLS). Always run `olivares keys status --verify-envelopes` before removing any plaintext signing key. |
| `OLIVARES_KEY_WRAP_` | No | none | Olivares AI Business edition only. Family prefix from which the per-backend key-wrapping keys are built. |
| `OLIVARES_OTEL_` | No | none | Family prefix for the trace export settings listed above. |
| `OLIVARES_SAML_` | No | none | Family prefix for the SAML federation settings listed above. |
| `OLIVARES_SECRETREF_` | No | none | Family of settings for external secret-reference backends, including token-file references. |
| `OLIVARES_SESSION_RUNTIME_` | No | none | Family prefix for the session runtime settings listed above. |
| `OLIVARES_WORK_` | No | none | Family prefix for the per-run values the engine passes into a launched work session, including `OLIVARES_WORK_RUN_REF` (run reference) and `OLIVARES_WORK_SESSION_ID` (session reference). Set by the engine per run, not by the operator. |

<!-- END GENERATED olivares-env-reference -->

## Archivos de configuración de Olivares AI Engineer y Business

Tres capacidades de las ediciones de pago leen un archivo JSON que el operador de la plataforma escribe en el servidor
y nombra con una variable de entorno: la política de destinos de eventos (Olivares AI Engineer y
Olivares AI Business), y el inicio de sesión con tarjeta inteligente y los eventos CAEP salientes
(Olivares AI Business). En una instalación deb o rpm, define la variable en `/etc/olivares/olivares.env`, deja el
archivo legible para la cuenta `olivares` (por ejemplo en `/etc/olivares/`, propietario `root`, grupo `olivares`, modo
`0640`) y reinicia el servicio. El motor lee cada archivo al arrancar. Un archivo nombrado que no se puede leer, o que
no es JSON válido, detiene el arranque con un mensaje que nombra la variable y la ruta. El motor ignora una clave que
no conoce, así que comprueba la ortografía con los ejemplos siguientes.

### Destinos de eventos: `OLIVARES_EVENTING_EGRESS_POLICY`

Los webhooks (Olivares AI Engineer y Olivares AI Business) y las suscripciones de SIEM (Olivares AI Business) envían
eventos a destinos que elige un tenant. En un servidor recién instalado, toda suscripción de ese tipo se rechaza hasta
que el operador escribe esta política: el rechazo dice que un operador de la plataforma debe autorizar antes los
destinos de eventos. El archivo permite destinos:

```json
{
  "default": {
    "allow": [
      { "host": "siem.example.com", "ports": [{ "low": 443, "high": 443 }] },
      { "host": "*.hooks.example.com" },
      { "cidr": "10.20.0.0/16" }
    ]
  },
  "tenants": {
    "<tenant id>": { "allow": [{ "host": "soc.example.net" }] }
  }
}
```

- `default` se aplica a todo tenant sin entrada en `tenants`. Una entrada en `tenants`, con el ID del tenant como
  clave, sustituye la política por defecto para ese tenant: no se suma a ella. Un archivo sin `default` ni `tenants` se
  rechaza. Una clave de `tenants` que no sea un ID de tenant también se rechaza. Una lista `allow` vacía no permite nada.
- Cada regla define exactamente uno de `host` o `cidr`. `host` es un nombre de host: `example.com` permite solo ese
  host, y `*.example.com` permite sus subdominios pero no `example.com`. `cidr` permite los destinos cuyas direcciones
  están en esa red. `ports`, una lista de rangos `low`–`high`, limita la regla a esos puertos; sin ella se permite
  cualquier puerto.
- Un destino cuyo nombre se resuelve en una dirección privada, de loopback u otra reservada se rechaza aunque una regla
  `host` permita el nombre. Para entregar a un SIEM en tu propia red, añade una regla `cidr` que cubra su dirección,
  como `10.20.0.15/32`.

Comprueba el archivo antes de reiniciar el servidor: `config validate` lo lee como el servidor y nombra la regla que
este rechazaría.

```sh
sudo env OLIVARES_EVENTING_EGRESS_POLICY=/etc/olivares/eventing-egress.json olivares config validate
```

En un servidor instalado desde una versión publicada, la política se aplica desde el primer arranque, y
`sudo olivares eventing egress status --data-dir /var/lib/olivares` muestra
`mode: enforced (as classified; not yet decided)` y, por tenant, cuántos destinos registrados bloquearía la
aplicación. Para dejar esa decisión registrada para siempre, de modo que el modo ya no pueda pasar a `policy_optional`
(en el que una política ausente permite cualquier destino), ejecuta estos dos comandos con la ruta definida en
`/etc/olivares/olivares.env`. Leen ese archivo solo para el directorio de datos, así que `sudo env` les da la ruta de
la política que tiene el servicio:

```sh
sudo env OLIVARES_EVENTING_EGRESS_POLICY=/etc/olivares/eventing-egress.json olivares eventing egress actuate --data-dir /var/lib/olivares --mode enforced --reason "<change reference>" --assert-writers-upgraded
sudo env OLIVARES_EVENTING_EGRESS_POLICY=/etc/olivares/eventing-egress.json olivares eventing egress status --data-dir /var/lib/olivares
```

`--assert-writers-upgraded` deja constancia de que todo servidor que escribe suscripciones ejecuta esta versión.
`actuate` responde `egress destination control is now enforced`, y `status` muestra después
`mode: enforced (committed to enforcement — one-way)` y el archivo de política. La decisión no se puede deshacer;
ejecutar `actuate` otra vez responde `nothing to do`. Sin la ruta de la política en el entorno del comando, `actuate`
se niega porque no hay ninguna política de destinos configurada. `actuate` abre el almacén como lo hace el motor y tardó
de dos a seis minutos en un servidor con 4 GiB de memoria; `status` lee el almacén directamente sin arrancar un motor y
responde en segundos. El servicio sigue funcionando y no necesita reiniciarse.

### Inicio de sesión con tarjeta inteligente: `OLIVARES_PIV_CONFIG`

Una tarjeta inteligente PIV o CAC eleva la sesión de una persona que ya inició sesión al nivel de garantía
privilegiado, como hace una llave de seguridad, con el certificado de cliente de la tarjeta. El archivo nombra las
autoridades de certificación que emiten las tarjetas y etiqueta sujetos de certificado:

```json
{
  "client_ca_file": "/etc/olivares/piv-ca.pem",
  "cert_role_map": [
    { "subject_regexp": "^CN=[^,]+,OU=Platform Operators,O=Example$", "role": "platform-operator" }
  ],
  "allow_ocsp_unknown": false
}
```

- `client_ca_file` es obligatorio: un archivo PEM con al menos un certificado de CA, legible para la cuenta `olivares`.
  Sin él, el arranque se detiene con `is missing client_ca_file`; un archivo que no se puede leer o que no contiene
  ningún certificado también lo detiene, y el mensaje nombra ese archivo.
- Cada entrada de `cert_role_map` necesita un `subject_regexp`, una expresión regular de Go que se compara con el
  sujeto del certificado en la forma `CN=…,OU=…,O=…`, y un `role`; la primera entrada que coincide da la etiqueta que
  informa el estado de la tarjeta. La etiqueta no concede nada: lo que la persona puede hacer sigue dependiendo de su
  rol en la organización. Una entrada con una expresión no válida o sin rol detiene el arranque.
- `allow_ocsp_unknown: true` deja pasar una tarjeta cuando no se puede contactar con su respondedor OCSP. Mantenlo en
  `false` fuera de un laboratorio.

Con el archivo en su sitio, el listener HTTPS pide a los navegadores un certificado de cliente opcional; necesita TLS,
así que un servidor arrancado con `--insecure` no ofrece la vía de tarjeta inteligente. Cuando el servicio falla al
arrancar varias veces seguidas, systemd deja de intentarlo (`Start request repeated too quickly`): ejecuta
`sudo systemctl reset-failed olivares` antes del siguiente `sudo systemctl restart olivares`.

### Eventos CAEP salientes: `OLIVARES_CAEP_TRANSMITTER_CONFIG`

El transmisor CAEP firma Security Event Tokens de riesgo de agentes (el cortacircuitos suspendió un agente, se revocó
una sesión de agente) y los envía a receptores de Shared Signals (RFC 8935). Un administrador del sistema puede
configurarlo en la consola, en **AI Runtime Security**, con los nombres de secretos guardados en lugar de los valores.
La variable tiene prioridad sobre esos ajustes. Contiene la ruta al archivo, o el propio JSON:

```json
{
  "issuer": "https://olivares.example.com",
  "private_key_b64": "<base64 of a 32-byte Ed25519 seed>",
  "receivers": [
    {
      "url": "https://ssf.example.com/events",
      "audience": "https://ssf.example.com",
      "auth_header": "Bearer <token>"
    }
  ]
}
```

- Sin `receivers`, el transmisor queda apagado y el motor registra `caep-tx: no receivers configured`; un objeto vacío
  `{}` es válido y hace lo mismo.
- `issuer` es por defecto `urn:olivares:caep-transmitter`.
- `audience` es el `aud` de los eventos para ese receptor. Por defecto es la `url`.
- Sin `private_key_b64`, el motor firma con una clave que genera en cada arranque y registra su clave pública; los
  receptores tendrían que aprender una clave nueva tras cada reinicio, así que define una semilla fija. Una semilla que
  no sea de 32 bytes en base64 estándar deja el transmisor apagado, con un aviso en el registro.
- El archivo contiene un secreto: mantenlo en `0640`, `root:olivares`.

Cuando un preset los incluye, `olivares enterprise enable` deja preparadas plantillas de los archivos de tarjeta
inteligente y CAEP con estas claves, que rellenas antes de que surtan efecto.

## Selección de almacén

El motor selecciona su motor de almacén desde `--engine`.

| Motor | Cuándo usarlo | Notas |
| --- | --- | --- |
| `sqlite` (por defecto) | Binario único, nodo único, instalaciones en entorno aislado. | Almacén embebido en Go puro; cero dependencias externas. Sin `--dsn`, el fichero del almacén vive en el directorio de datos. |
| `postgres` | Despliegues multi-tenant y de escalado horizontal. | Añade aislamiento de tenant con seguridad a nivel de fila. Requiere un rol de aplicación de mínimo privilegio. |

SQLite es el valor por defecto y no necesita servicio externo. Elegir `postgres` opta por el respaldo de seguridad a nivel de fila que aísla a los tenants: el motor **se niega a arrancar** contra un superusuario de Postgres o un rol `BYPASSRLS` salvo que ese guard se sobrescriba explícitamente, porque tal rol desactivaría el respaldo de aislamiento de tenant. El overlay de Postgres de Compose aprovisiona el rol de aplicación de mínimo privilegio en la primera inicialización para que ese respaldo sea real.

:::tip[El almacén por defecto es intencionadamente aburrido]
SQLite no es aquí un valor por defecto de juguete. Es el almacén listo para entornos aislados, de cero dependencias, para la topología de nodo único, y es el almacén que ejecuta el despliegue de un solo comando con Docker Compose. Pásate a Postgres cuando necesites aislamiento multi-tenant o escala horizontal, no antes. Consulta [autoalojamiento](/es/how-to/self-hosting/) y [la visión general de la arquitectura](/es/explanation/architecture/overview/).
:::

## Intervalo de checkpoint de auditoría

El ledger de auditoría es append-only, hash-chained y anclado por checkpoints firmados con Ed25519. `--checkpoint-interval` controla cada cuánto se escribe un checkpoint firmado sobre cada cadena de tenant (por defecto `1h`; `0` desactiva el checkpointing). Se escribe un checkpoint final de apagado antes de que el almacén se cierre, de modo que la cadena queda anclada también en un apagado limpio además de en el intervalo. El motor también escribe uno al terminar la configuración inicial y cada vez que arranca, de modo que un servidor nuevo queda atestiguado desde sus primeras entradas. El camino de exportación firmada y reenvío se cubre en reenviar la auditoría a Splunk (Olivares AI Business).

## Valores por defecto seguros

Estas son las posturas en efecto sin configuración más allá de `serve`. Son la postura de seguridad por defecto del producto, no un endurecimiento opcional.

| Área | Por defecto | Qué significa |
| --- | --- | --- |
| Credenciales | Ninguna de fábrica | No existe ningún usuario o contraseña por defecto. En el primer arranque sin usuarios, el motor acuña un token de configuración de un solo uso y lo imprime solo por salida estándar — nunca en los logs. |
| Configuración de primer arranque | Token de un solo uso | El administrador crea el primer usuario con ese token y luego inicia sesión. El token se muestra una vez y es de un solo uso. |
| Transporte | TLS activado | HTTP y gRPC sirven sobre TLS por defecto; se genera un certificado autofirmado en el directorio de datos si no se suministra ninguno, y se registran tanto su huella de certificado como su valor `--pin-sha256`. |
| Dirección de enlace | Todas las interfaces | `--listen` y `--grpc-listen` enlazan por defecto a `:8443` y `:8444`. Restringe el motor a su propio host deliberadamente, con `--listen 127.0.0.1:8443 --grpc-listen 127.0.0.1:8444`. |
| Modo texto plano | Off | `--insecure` es la única forma de servir en texto plano, y el camino gRPC falla cerrado en lugar de degradarse. Pensado solo para desarrollo en localhost. |
| Sembrado de demo | Off | `--seed-demo` está desactivado por defecto y rechaza cualquier enlace no-loopback porque acuña un administrador de demo con contraseña pública. |
| Telemetría a casa | Off | El motor no llama a casa: no hay canal de telemetría hacia el proveedor y no se envía nada como efecto de ejecutar. Las conexiones salientes existen hacia las fuentes que configures, más `olivares upgrade` cuando lo ejecutas, y el arrendamiento de licencia de un servidor activado con una licencia Engineer o Business. `olivares upgrade` llega al canal de actualizaciones salvo que `--endpoint` o `--bundle` lo apunten a otro sitio. Esto es lo que hace posible la [instalación en entorno aislado](/es/how-to/air-gap-install/) con cero egress. |

:::caution[Alcanzable por defecto, restringido por intención]
Los enlaces por defecto aceptan conexiones en todas las interfaces: esto es un servidor, y lo que lo protege es TLS activado, cero credenciales por defecto y un token de un solo uso. Restringirlo es la decisión deliberada del operador — `--listen 127.0.0.1:8443` para el binario, `OLIVARES_BIND=127.0.0.1` para el stack de Compose. Nunca emparejes un enlace no-loopback con `--insecure`: el motor rechaza esa combinación.
:::

### Primer arranque, en la práctica

En una instalación nueva el motor imprime un bloque `FIRST-BOOT SETUP` por salida estándar que contiene el token de configuración de un solo uso. El administrador lo usa para crear el primer usuario y luego se autentica. Bajo Docker Compose el token se lee de los logs del contenedor:

```sh
docker compose -f deploy/compose/docker-compose.yml up -d
docker compose -f deploy/compose/docker-compose.yml logs olivares | sed -n '/FIRST-BOOT SETUP/,/========================/p'
# then open https://localhost:8443 (self-signed TLS by default)
```

El endpoint de configuración y el endpoint de login forman parte del contrato OpenAPI del producto; consulta la [referencia de la API](/reference/api/). El modelo de tokens opacos de sesión y de clave de API que hay detrás de ellos se describe en [el modelo de seguridad](/es/explanation/security/security-model/).

## Qué no cubre esta página

Esta es la superficie de configuración verificada y común. **No** enumera todos los flags avanzados para topologías multi-nodo y de TLS mutuo — esos pertenecen a los despliegues distribuidos y en entornos aislados descritos en [la visión general de la arquitectura](/es/explanation/architecture/overview/) y listados en su totalidad en la [referencia de CLI](/es/reference/cli/). Cuando un ajuste está en fase de diseño o es específico de una topología, se documenta allí en lugar de presentarse aquí como un mando estable.

Para los límites de lo que el producto observa y dónde la cobertura está escalonada por niveles, lee [Límites](/es/start/honesty-and-limits/).
