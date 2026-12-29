---
title: "Configurar el aislamiento del servicio systemd y el registro estructurado en journald"
description: >-
  Guía empresarial para endurecer la unidad systemd de Olivares AI mediante
  drop-ins, permisos de mínimo privilegio, aislamiento seccomp y de espacios
  de nombres, y canalizaciones estructuradas en UTC logfmt y JSON de journald.
---

## Resumen ejecutivo

En despliegues Linux empaquetados, Olivares AI se ejecuta como la unidad systemd `olivares.service` bajo la cuenta dedicada `olivares` con `NoNewPrivileges=true`, el conjunto mínimo de capacidades `CAP_NET_BIND_SERVICE`, `ProtectSystem=full`, restricción de espacios de nombres (`user net mnt pid ipc uts`), un filtro seccomp con `SystemCallErrorNumber=EPERM` y `UMask=0027`. El motor emite un único formato logfmt estructurado en UTC (`time=…Z level=… msg=…`) controlado por `OLIVARES_LOG_LEVEL` en stdout/stderr, que `systemd-journald` captura para consultas JSON estructuradas (`journalctl -o json`) y envío a SIEM. Utilice archivos drop-in en `/etc/systemd/system/olivares.service.d/` y `/etc/olivares/olivares.env` para que las actualizaciones de paquetes nunca sobrescriban su endurecimiento local.

## Arquitectura y requisitos previos

La unidad empaquetada separa los archivos inmutables del sistema operativo, la configuración del operador, los sockets en tiempo de ejecución y el estado persistente en límites diferenciados:

| Ruta | Propietario / Modo | Función |
|---|---|---|
| `/usr/lib/systemd/system/olivares.service` | `root:root` (`0644`) | Unidad base empaquetada por RPM/DEB; nunca la edite directamente |
| `/etc/systemd/system/olivares.service.d/*.conf` | `root:root` (`0644`) | Sobrescrituras drop-in locales aplicadas sobre la unidad base |
| `/etc/olivares/olivares.env` | `root:olivares` (`0640`) | Archivo de entorno `config\|noreplace` cargado con `EnvironmentFile=-/etc/olivares/olivares.env` |
| `/var/lib/olivares` | `olivares:olivares` (`0750`) | `StateDirectory=olivares` que almacena el almacén, la clave de firma de auditoría y el material TLS |
| `/run/olivares` | `olivares:olivares` (`0755`) | `RuntimeDirectory=olivares` que publica `console.json` y `tls.crt` no secretos; los sockets de proxy por sesión permanecen en subdirectorios `0700` |

**Requisitos previos:**

- Una instalación Linux empaquetada de Olivares AI gestionada por systemd (`systemctl status olivares`).
- Privilegios de `root` o `sudo` en el host.
- `jq` instalado si desea filtrar `journalctl -o json` localmente.

## Paso 1: Auditar la postura de aislamiento empaquetada de systemd

La unidad base `olivares.service` incluye directivas de defensa en profundidad ajustadas tanto para el motor como para sus procesos hijos de sesión confinados:

| Directiva | Valor empaquetado | Motivo operativo |
|---|---|---|
| `User=` / `Group=` / `UMask=` | `olivares` / `olivares` / `0027` | Aísla los archivos del motor de otras cuentas locales |
| `CapabilityBoundingSet=` / `AmbientCapabilities=` | `CAP_NET_BIND_SERVICE` | Permite enlazar puertos inferiores a 1024 (como 443); se elimina antes de lanzar procesos hijos de sesión |
| `NoNewPrivileges=` | `true` | Impide la escalada de privilegios mediante binarios setuid/setgid o capacidades de archivo |
| `ProtectSystem=` / `ProtectHome=` / `PrivateTmp=` | `full` / `false` / `false` | Mantiene el sistema operativo en solo lectura mientras el motor aplica reglas Landlock por carpeta a sesiones e hijos MCP |
| `PrivateDevices=` / `DeviceAllow=` | `true` / `/dev/net/tun rw` | Oculta dispositivos del host pero permite a `pasta` o `slirp4netns` adjuntar pilas de red de sesión en espacio de usuario mediante `BindPaths=-/dev/net/tun` |
| `ProtectClock=` / `ProtectKernelModules=` / `ProtectControlGroups=` | `true` | Bloquea manipulación de reloj, módulos y cgroups; `ReadOnlyPaths=-/sys/fs/bpf -/sys/kernel/debug -/sys/kernel/tracing` protege sistemas de archivos del kernel sin cubrir `/proc` |
| `RestrictNamespaces=` | `user net mnt pid ipc uts` | Permite únicamente los tipos de espacio de nombres requeridos para el aislamiento de sesiones y `pasta` |
| `MemoryDenyWriteExecute=` | `false` | Necesario para la ejecución JIT de Node/V8 en los entornos de ejecución de agentes y MCP |
| `SystemCallFilter=` / `SystemCallErrorNumber=` | `@system-service` + syscalls de Landlock/sesión / `EPERM` | Rechaza llamadas privilegiadas con `EPERM` en lugar de terminar shells interactivos y herramientas |
| `KillMode=` / `TimeoutStopSec=` | `mixed` / `90s` | Concede al motor hasta 89 segundos para drenar listeners, escribir el punto de control final de auditoría, detener sesiones, vaciar trazas y cerrar el almacén |
| `Restart=` / `RestartPreventExitStatus=` | `on-failure` / `15` | Reinicia fallos transitorios (5 intentos en 120 segundos), pero detiene los reinicios ante el código de salida 15 (rechazo de configuración o almacén que requiere acción del operador) |

:::note[Por qué se omiten `ProtectKernelTunables` y `ProtectKernelLogs`]
Ambas directivas montan capas de solo lectura sobre entradas dentro de `/proc`, lo que impide que el kernel Linux conceda un `/proc` privado a los procesos hijos de sesión confinados. En su lugar, la unidad empaquetada protege los sistemas de archivos del kernel con `ReadOnlyPaths=-/sys/fs/bpf -/sys/kernel/debug -/sys/kernel/tracing`, oculta `/dev/kmsg` con `PrivateDevices=true` y filtra `syslog(2)` mediante seccomp.
:::

Inspeccione la unidad efectiva y todos los drop-ins activos antes de aplicar cambios:

```bash
systemctl cat olivares
```

## Paso 2: Endurecer `/etc/olivares/olivares.env` y los permisos de secretos

Genere o actualice `/etc/olivares/olivares.env` con `sudo olivares setup` o `sudo olivares config generate` en lugar de escribir credenciales sin cifrar en el archivo de entorno. Mantenga los secretos en archivos independientes `0600` propiedad de `olivares:olivares` (o `root:olivares` con `0640`) y referéncielos con `file:<ruta>` o `store:<nombre>`.

1. Restrinja propietario y permisos en `/etc/olivares/olivares.env`:

   ```bash
   sudo chown root:olivares /etc/olivares/olivares.env
   sudo chmod 0640 /etc/olivares/olivares.env
   ```

2. Configure de forma explícita red, proxy y nivel de registro en `/etc/olivares/olivares.env`:

   ```ini
   # Restringir listeners a loopback detrás de un proxy inverso local,
   # o suministrar su propio certificado y clave TLS.
   OLIVARES_EXTRA_ARGS="--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444 --tls-cert=/etc/olivares/tls.crt --tls-key=/etc/olivares/tls.key"

   # Origen exacto del navegador (scheme://host[:port], sin ruta ni consulta).
   OLIVARES_PUBLIC_URL=https://olivares.example.com

   # CIDRs de proxy separados por comas confiables para X-Forwarded-Host y X-Forwarded-Proto.
   OLIVARES_LOGIN_TRUSTED_PROXIES=127.0.0.1/32

   # Nivel mínimo de registro del motor: debug, info (predeterminado), warn o error.
   OLIVARES_LOG_LEVEL=info
   ```

3. Verifique los permisos de su clave privada TLS si utiliza certificados propios:

   ```bash
   sudo chown root:olivares /etc/olivares/tls.key
   sudo chmod 0640 /etc/olivares/tls.key
   ```

## Paso 3: Aplicar sobrescrituras drop-in específicas del sitio

Utilice siempre `systemctl edit olivares` para crear `/etc/systemd/system/olivares.service.d/override.conf`. Nunca modifique `/usr/lib/systemd/system/olivares.service` directamente.

```bash
sudo systemctl edit olivares
```

Añada solo las directivas necesarias para su entorno, por ejemplo rutas de escritura adicionales para espacios de trabajo, límites de recursos y ajuste de límite de tasa en journald:

```ini
[Service]
# Permitir escritura en un directorio de espacios de trabajo adicional fuera de /var/lib/olivares.
ReadWritePaths=/srv/olivares-workspaces

# Acotar descriptores de archivos y procesos para operación multi-tenant predecible.
LimitNOFILE=65536
TasksMax=4096

# Evitar que journald descarte ráfagas de errores estructurados durante incidentes.
LogRateLimitIntervalSec=30s
LogRateLimitBurst=10000
```

:::caution[Nunca borre `SystemCallErrorNumber=EPERM`]
Si una unidad personalizada o un drop-in vacía `SystemCallErrorNumber=` o lo cambia a `SIGSYS`, las llamadas rechazadas como `setfsuid` cerrarán de inmediato los shells de sesión interactivos. Conserve siempre `SystemCallErrorNumber=EPERM`.
:::

Recargue systemd y reinicie el servicio:

```bash
sudo systemctl daemon-reload
sudo systemctl restart olivares
```

Si la unidad alcanzó previamente `StartLimitBurst=5` mientras corregía un error de configuración, reinicie primero el contador de fallos:

```bash
sudo systemctl reset-failed olivares
sudo systemctl start olivares
```

## Paso 4: Configurar almacenamiento persistente en journald y consultas JSON

Olivares AI escribe cada registro del motor en un único formato logfmt en UTC (`time=2026-11-18T14:10:36.000Z level=INFO msg=…`) controlado por `OLIVARES_LOG_LEVEL` (`debug`, `info`, `warn`, `error`; `--quiet` fuerza `error` en una invocación concreta de la CLI). Systemd captura stdout y stderr en `systemd-journald` junto con metadatos de la unidad (`_SYSTEMD_UNIT`, `_PID`, `PRIORITY`, `__REALTIME_TIMESTAMP`), mientras el motor mantiene además un búfer circular en memoria de 2.000 líneas para la consola.

1. Active el almacenamiento persistente y acotado creando `/etc/systemd/journald.conf.d/olivares.conf`:

   ```bash
   sudo mkdir -p /etc/systemd/journald.conf.d
   sudo tee /etc/systemd/journald.conf.d/olivares.conf >/dev/null <<'EOF'
   [Journal]
   Storage=persistent
   Compress=yes
   SystemMaxUse=2G
   SystemKeepFree=4G
   MaxFileSec=1day
   MaxRetentionSec=30day
   EOF
   sudo systemctl restart systemd-journald
   ```

2. Consulte registros legibles en ISO-8601 UTC del motor y sus scopes transitorios de sesión:

   ```bash
   journalctl -u olivares -u 'run-*.scope' --since "2 hours ago" --no-pager -o short-iso
   ```

3. Extraiga JSON estructurado desde journald para canalizaciones SIEM o análisis local con `jq`:

   ```bash
   journalctl -u olivares --since "1 hour ago" --no-pager -o json \
     | jq -c '{ts: .["__REALTIME_TIMESTAMP"], pid: ._PID, unit: ._SYSTEMD_UNIT, msg: .MESSAGE}'
   ```

4. Filtre específicamente eventos `WARN` y `ERROR` del motor:

   ```bash
   journalctl -u olivares --since "24 hours ago" --no-pager -o json \
     | jq -r 'select(.MESSAGE | test("level=(WARN|ERROR)")) | .MESSAGE'
   ```

## Paso 5: Verificar aislamiento, estado del servicio y registro

Ejecute las siguientes comprobaciones tras aplicar drop-ins o cambios en journald:

```bash
# 1. Validar sintaxis de la unidad y fusión de drop-ins
sudo systemd-analyze verify /usr/lib/systemd/system/olivares.service

# 2. Confirmar propiedades activas de endurecimiento en la unidad en ejecución
systemctl show olivares \
  -p LoadState -p ActiveState -p SubState \
  -p User -p Group -p UMask \
  -p NoNewPrivileges -p CapabilityBoundingSet \
  -p ProtectSystem -p RestrictNamespaces -p SystemCallErrorNumber

# 3. Inspeccionar el estado sd_notify y las líneas logfmt recientes
systemctl status olivares --no-pager

# 4. Ejecutar el diagnóstico integrado del host (verifica unidad, drop-ins, permisos y syscall errno)
sudo olivares doctor
```

Valores esperados:

- `SystemCallErrorNumber=1` (`EPERM`)
- `CapabilityBoundingSet=cap_net_bind_service`
- `NoNewPrivileges=yes`
- `sudo olivares doctor` finaliza con código `0` y con `service-unit`, `service-account`, `ownership` y `service-syscall-errno` en estado `pass`.

## Resolución de problemas

| Síntoma | Diagnóstico | Solución |
|---|---|---|
| `olivares.service` deja de reiniciarse tras un cambio de configuración | `systemctl status olivares` muestra `status=15` (`RestartPreventExitStatus=15`) o `start-limit-hit` | Revise `journalctl -u olivares -n 50 --no-pager`, corrija la configuración o el almacén, ejecute `sudo systemctl reset-failed olivares` y luego `sudo systemctl start olivares` |
| Las terminales de sesión interactivas se cierran al instante al iniciar | `sudo olivares doctor` marca `service-syscall-errno` o `systemctl show olivares -p SystemCallErrorNumber` aparece vacío | Restaure `SystemCallErrorNumber=EPERM` en su drop-in o elimine sobrescrituras conflictivas y ejecute `sudo systemctl daemon-reload && sudo systemctl restart olivares` |
| El servicio se niega a arrancar tras un rollback interrumpido | `ExecCondition` detectó `/var/lib/olivares-snapshots/rollback-in-progress` y omitió la unidad | Vuelva a ejecutar el procedimiento de rollback para completar la restauración del volumen y eliminar el archivo marcador |
| `olivares doctor` advierte sobre `service-overrides` | Existe `/etc/systemd/system/olivares.service.d/agentops.conf` procedente de un diseño AgentOps nativo | Revise el drop-in con `systemctl cat olivares` para confirmar que `HOME` y `ReadWritePaths` coinciden con su diseño; los drop-ins editados manualmente se conservan en las actualizaciones |
| `OLIVARES_LOG_LEVEL=debug` no muestra registros adicionales | Valor mal escrito o servicio no reiniciado tras editar `/etc/olivares/olivares.env` | Establezca `OLIVARES_LOG_LEVEL=debug` (valores válidos: `debug`, `info`, `warn`, `error`) y ejecute `sudo systemctl restart olivares` |

## Notas de seguridad y gobernanza

- **Visibilidad del journal y tokens de primer arranque:** En la mayoría de distribuciones Linux, los miembros de `adm`, `wheel` o `systemd-journal` pueden leer el diario del sistema. Por ello, Olivares AI nunca imprime el token de configuración de primer arranque en journald; genérelo interactivamente en el host con `sudo olivares first-boot --data-dir=/var/lib/olivares --new-token`.
- **Sin secretos en texto plano en archivos de entorno:** Mantenga `OLIVARES_EXTRA_ARGS` y `/etc/olivares/olivares.env` libres de contraseñas o tokens en línea. Use referencias `file:<ruta>` o `store:<nombre>` para que ni `systemctl show` ni las exportaciones de diagnóstico expongan valores secretos.
- **Puntos de control de auditoría ordenados:** Conserve `KillMode=mixed` y `TimeoutStopSec=90s` para que el motor siempre tenga tiempo de escribir su punto de control final de auditoría y registrar la detención de sesiones antes de recibir `SIGKILL`.

## Preguntas frecuentes (FAQ)

### ¿Tiene `olivares serve` una bandera `--log-format=json`?

No. El motor estandariza un único formato logfmt en UTC (`time=…Z level=… msg=…`) en `serve` y `quickstart` para que las marcas temporales y los campos nunca diverjan entre modos. Utilice `journalctl -u olivares -o json` (o un reenviador SIEM de journald como Fluent Bit, Vector o rsyslog) para consumir sobres JSON estructurados con todos los metadatos de systemd.

### ¿Debo editar `/usr/lib/systemd/system/olivares.service` directamente?

No. Las actualizaciones de paquetes sobrescriben los archivos de `/usr/lib/systemd/system/`. Coloque todas las personalizaciones en `/etc/systemd/system/olivares.service.d/override.conf` mediante `sudo systemctl edit olivares` y en `/etc/olivares/olivares.env`.

### ¿Cómo recargo los certificados TLS sin interrumpir las sesiones activas?

`olivares.service` define `ExecReload=/usr/bin/env sh -c 'kill -HUP "$MAINPID"'`. Ejecute `sudo systemctl reload olivares` después de actualizar los archivos referenciados por `--tls-cert` y `--tls-key`. Los cambios en variables de entorno de `/etc/olivares/olivares.env` (como `OLIVARES_PUBLIC_URL`, `OLIVARES_LOGIN_TRUSTED_PROXIES` o `OLIVARES_LOG_LEVEL`) requieren un reinicio completo con `sudo systemctl restart olivares`.
