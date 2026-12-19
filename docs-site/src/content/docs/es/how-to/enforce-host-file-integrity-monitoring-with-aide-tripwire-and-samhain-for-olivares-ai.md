---
title: "Aplicar supervisión de integridad de archivos (FIM) en el host con AIDE, Tripwire y Samhain para Olivares AI"
description: >-
  Implemente supervisión criptográfica de integridad de archivos (FIM) en el host con AIDE,
  Tripwire Enterprise y Samhain sobre binarios de Olivares AI, unidades systemd, configuración
  en /etc/olivares/, módulos SELinux y almacenes de confianza con líneas base firmadas fuera del host.
---

Los despliegues autoalojados de Olivares AI protegen los eventos de la aplicación mediante
un libro mayor de auditoría de solo anexión, encadenado por hash y firmado con Ed25519. La
**supervisión de integridad de archivos en el host (FIM)** añade un control independiente
en el sistema operativo: detecta alteraciones no autorizadas en el binario de Olivares AI,
las unidades systemd, los archivos de configuración en `/etc/olivares/`, los módulos de
políticas SELinux y los paquetes de confianza del sistema, incluso si la modificación se
produce fuera de la ruta normal de ejecución del motor.

:::note[Límite de integración honesto]
Olivares AI **no** incluye un complemento nativo, agente ni subcomando CLI integrado para
AIDE, Tripwire Enterprise o Samhain. El FIM de host se ejecuta en la capa del sistema
operativo junto con Olivares AI y complementa la
[verificación de versiones](/es/how-to/verify-a-release/) y el
[endurecimiento de un despliegue](/es/how-to/security-hardening/).
:::

## 1. Definir qué supervisar y qué excluir

Un FIM eficaz en un host de Olivares AI separa los artefactos inmutables o sujetos a
control de cambios de las rutas de ejecución con alta escritura. Supervisar directorios de
espacios de trabajo activos o archivos de base de datos mutables genera fatiga por alertas
y oculta manipulaciones reales.

| Ruta del host | Política FIM recomendada | Motivo |
|---|---|---|
| `/usr/bin/olivares` o `/usr/local/bin/olivares` | Hash criptográfico estricto (`SHA-256`/`SHA-512`), permisos, propietario, grupo, inodo, contexto SELinux y xattrs | Detecta reemplazos no autorizados del binario entre actualizaciones planificadas. |
| `/etc/systemd/system/olivares*.service`, `/usr/lib/systemd/system/olivares*.service` y directorios drop-in | Hash estricto, permisos, propietario y contexto SELinux | Evita cambios silenciosos en `ExecStart`, archivos de entorno o directivas de aislamiento. |
| `/etc/olivares/` (incluido `/etc/olivares/olivares.env`) | Hash estricto, permisos (`0600`/`0640`), propietario y contexto SELinux | Protege parámetros TLS, DSN de base de datos, direcciones de escucha y gobernanza. |
| `/var/lib/selinux/targeted/active/modules/` y `/usr/share/selinux/packages/` | Hash estricto, permisos, propietario y contexto SELinux | Detecta debilitamiento no autorizado de políticas SELinux o transiciones sin confinamiento. |
| `/etc/pki/ca-trust/source/anchors/`, `/usr/local/share/ca-certificates/` y `/etc/ssl/certs/` | Hash estricto, permisos y propietario | Detecta inyección de CA no autorizadas que afecten a APIs de modelos o mTLS de colectores. |
| `/var/lib/olivares/tls.crt` y archivos estáticos de CA de colectores | Hash estricto, permisos y propietario (actualizar línea base en rotaciones programadas) | Protege el material criptográfico estático sin supervisar el estado volátil de la base de datos. |
| Directorios de espacios de trabajo activos, archivos mutables DB/WAL/SHM en `/var/lib/olivares/`, `/var/lib/olivares/backups/`, `/var/log/olivares/` | **Excluir** del FIM criptográfico | Las escrituras legítimas frecuentes causan tormentas de alertas; proteja estos datos con permisos del SO, SELinux y [copias de seguridad](/es/how-to/backup-and-restore/). |

## 2. Opción A: AIDE (Advanced Intrusion Detection Environment)

AIDE encaja en hosts RHEL, Rocky Linux, Debian y Ubuntu con Olivares AI cuando se busca
verificación criptográfica ligera gestionada por paquetes sin un agente comercial.

### Configurar reglas específicas de AIDE

Cree `/etc/aide/aide.conf.d/90-olivares-ai.conf` (o inclúyalo en `/etc/aide.conf` en
distribuciones basadas en RHEL) con una regla estricta sin `MD5` heredado y exclusiones
explícitas para espacios de trabajo activos y estado mutable:

```text
# /etc/aide/aide.conf.d/90-olivares-ai.conf
# Regla estricta de criptografía y metadatos para artefactos de Olivares AI
OLIVARES_STRICT = p+i+n+u+g+s+b+m+c+sha256+sha512+selinux+xattrs

# Binarios y unidades systemd
/usr/bin/olivares$ OLIVARES_STRICT
/usr/local/bin/olivares$ OLIVARES_STRICT
/etc/systemd/system/olivares.* OLIVARES_STRICT
/usr/lib/systemd/system/olivares.* OLIVARES_STRICT

# Archivos de configuración y entorno
/etc/olivares OLIVARES_STRICT

# Módulos de políticas SELinux y almacenes de confianza del sistema
/var/lib/selinux/targeted/active/modules OLIVARES_STRICT
/usr/share/selinux/packages OLIVARES_STRICT
/etc/pki/ca-trust/source/anchors OLIVARES_STRICT
/usr/local/share/ca-certificates OLIVARES_STRICT

# Certificados TLS estáticos (actualizar línea base en rotación planificada)
/var/lib/olivares/tls\.crt$ OLIVARES_STRICT

# Excluir estado mutable, copias de seguridad, registros y espacios de trabajo activos
!/var/lib/olivares/backups
!/var/lib/olivares/.*\.(db|db-wal|db-shm|sqlite|sqlite-wal|sqlite-shm)$
!/var/log/olivares
!/srv/olivares-workspaces
```

### Inicializar, firmar y guardar la línea base fuera del host

Nunca confíe únicamente en una base de datos AIDE sin firmar almacenada en el mismo host
supervisado. Firme la línea base con una clave GPG fuera de línea o respaldada por KMS y
copie tanto la base de datos como su firma independiente a almacenamiento inmutable fuera
del host (como S3 con Object Lock o un servidor de verificación de solo lectura):

```bash
# 1. Crear la línea base inmediatamente tras verificar la versión de Olivares AI
sudo aide --config=/etc/aide/aide.conf --init
sudo mv /var/lib/aide/aide.db.new.gz /var/lib/aide/aide.db.gz
sudo chmod 0600 /var/lib/aide/aide.db.gz

# 2. Firmar la línea base fuera del host (transferir a estación de firma o pipeline HSM/KMS)
gpg --armor --detach-sign --output aide.db.gz.asc /var/lib/aide/aide.db.gz

# 3. Archivar aide.db.gz y aide.db.gz.asc en almacenamiento inmutable fuera del host
```

### Programar comprobaciones y enviar alertas al SIEM

Ejecute AIDE mediante un temporizador systemd (`olivares-aide-check.timer`) cuyo servicio
valide la firma independiente con la clave pública fijada antes de ejecutar `aide --check`.
Emita un evento syslog estructurado (`logger -t olivares-fim -p authpriv.alert`) ante
cualquier código de salida distinto de cero (`1`-`7` indican entradas añadidas, eliminadas
o modificadas) y reenvíelo a su SIEM junto con la exportación de auditoría de Olivares AI
(reenviar auditoría a Splunk (Olivares AI Business) o
enviar a su SIEM (Olivares AI Business)).

## 3. Opción B: Tripwire Enterprise

En entornos regulados que ya utilizan **Tripwire Enterprise**, centralizar las líneas base
en la Tripwire Enterprise Console elimina la gestión manual de archivos firmados localmente
en cada host de Olivares AI.

1. **Crear un grupo de reglas para Olivares AI.** Defina reglas de sistema de archivos para
   `/usr/bin/olivares` (o `/usr/local/bin/olivares`), `/etc/systemd/system/olivares*`,
   `/usr/lib/systemd/system/olivares*`, `/etc/olivares/`,
   `/var/lib/selinux/targeted/active/modules/` y almacenes de CA con hash SHA-256, permisos,
   propietario y contexto SELinux.
2. **Aplicar exclusiones explícitas.** Excluya espacios de trabajo activos,
   `/var/lib/olivares/backups/` y archivos SQLite/WAL para evitar ruido operativo.
3. **Mantener las líneas base autorizadas fuera del host.** Los agentes envían hashes por
   TLS mutuo a la consola central, fuera del alcance de un host comprometido.
4. **Integrar aprobaciones de cambios y alertas SIEM.** Vincule tickets aprobados a las
   actualizaciones planificadas de Olivares AI y configure acciones syslog/CEF hacia su SIEM
   ante cualquier cambio no autorizado de alta gravedad.

## 4. Opción C: Samhain (modo cliente-servidor)

**Samhain** ofrece un demonio FIM ligero para Linux con arquitectura cliente-servidor
(`yule`), configuraciones firmadas y funciones opcionales de sigilo.

### Configurar `/etc/samhainrc`

```ini
# /etc/samhainrc (extracto para un host de Olivares AI)
[ReadOnly]
file = /usr/bin/olivares
file = /usr/local/bin/olivares
dir  = 2/etc/olivares
dir  = 2/etc/systemd/system
dir  = 2/usr/lib/systemd/system
dir  = 3/var/lib/selinux/targeted/active/modules
dir  = 2/etc/pki/ca-trust/source/anchors
dir  = 2/usr/local/share/ca-certificates

[IgnoreAll]
dir  = -1/var/lib/olivares/backups
dir  = -1/srv/olivares-workspaces
dir  = -1/var/log/olivares

[Misc]
Daemon = yes
SetCheckSum = SHA256
SetLoopTime = 3600

[Log]
SyslogSeverity = err
ExportSeverity = err
```

### Operar con servidor central `yule` y bases de datos firmadas

En producción, despliegue Samhain en **modo cliente-servidor** para que el servidor central
`yule` aloje la configuración y base de datos firmadas con GPG y reciba informes
autenticados. Reenvíe las alertas de `yule` por syslog o CEF a su SIEM para correlacionarlas
con el libro mayor de auditoría externo de Olivares AI.

## 5. Flujo de control de cambios para actualizaciones planificadas

Las actualizaciones y rotaciones de certificados modifican legítimamente archivos
supervisados. Siga una secuencia repetible:

1. **Verificar primero la versión.** Confirme sumas de verificación, firmas y procedencia
   antes de instalar un nuevo binario o paquete de Olivares AI
   ([verificar la descarga](/es/how-to/verify-a-release/)).
2. **Aplicar la actualización en una ventana registrada.** Siga
   [actualización y reversión](/es/how-to/upgrade-and-rollback/) o la
   [instalación desde paquetes](/es/how-to/install-from-packages/).
3. **Inspeccionar la diferencia FIM.** Ejecute una comprobación inmediata y confirme que
   solo cambiaron los hashes esperados.
4. **Regenerar y volver a firmar fuera del host.** Genere la nueva base de datos FIM,
   fírmela fuera del host (o promueva la versión aprobada en Tripwire/Samhain `yule`) y
   conserve la anterior en almacenamiento inmutable para análisis forense.

## 6. Lista de verificación

- [ ] Una edición de prueba controlada (por ejemplo, un archivo de prueba en `/etc/olivares/`) dispara una alerta en el SIEM dentro de un intervalo de comprobación.
- [ ] Crear, modificar y borrar archivos en directorios de espacios de trabajo activos y `/var/lib/olivares/backups/` genera **cero** alertas FIM.
- [ ] Alterar la base de datos local de AIDE/Samhain sin volver a firmarla provoca un fallo de verificación de firma antes del análisis.
- [ ] El almacenamiento inmutable fuera del host conserva la línea base firmada actual y al menos la de la versión anterior.
- [ ] El acceso administrativo al host para gestionar políticas FIM no utiliza SSH público.

## 7. Solución de problemas

| Síntoma | Causa probable | Resolución |
|---|---|---|
| Cientos de alertas por hora bajo `/var/lib/olivares/` o rutas de trabajo | Archivos SQLite/WAL mutables, copias de seguridad o espacios de trabajo incluidos en reglas recursivas | Añada exclusiones explícitas (`!` en AIDE, `[IgnoreAll]` en Samhain o exclusiones en Tripwire) para espacios de trabajo, copias de seguridad y `*.db-wal`/`*.db-shm`. |
| Alertas inesperadas justo tras parches del SO o actualización de Olivares AI | La línea base FIM no se actualizó durante la ventana de cambio | Verifique las rutas frente al gestor de paquetes (`rpm -V` / `debsums`) y sumas de verificación, luego regenere y firme la línea base. |
| AIDE notifica errores de atributos `selinux` o `xattrs` | Binario de AIDE compilado sin soporte SELinux/xattr o sistema de archivos sin xattrs | Compruebe con `aide --version` que incluye `WITH_SELINUX` y `WITH_XATTR`; retire los atributos no soportados solo en distribuciones sin SELinux. |
| La validación de firma local de AIDE/Samhain falla antes de analizar | Base de datos local dañada, alterada o actualizada sin firma | Recupere la última línea base firmada desde el almacenamiento inmutable externo, compare hashes e investigue una posible manipulación. |
| Se detecta deriva local pero no llega alerta al SIEM | Desajuste de facility syslog, bloqueo de SELinux o pérdida de syslog UDP | Envíe alertas FIM por syslog TLS o reenvío estructurado de archivo y verifique la ingesta con un cambio canario controlado. |

## Relacionado

- [Endurecer un despliegue](/es/how-to/security-hardening/): postura base de seguridad para Olivares AI.
- [Verificar la descarga](/es/how-to/verify-a-release/): comprobación criptográfica previa a instalar o actualizar.
- [Actualización y reversión](/es/how-to/upgrade-and-rollback/): procedimiento de mantenimiento antes de regenerar la línea base FIM.
- Reenviar auditoría a Splunk (Olivares AI Business) y enviar a su SIEM (Olivares AI Business): correlación entre auditoría de aplicación y alertas FIM.
- [Modelo de seguridad](/es/explanation/security/security-model/) y [modelo de amenazas](/es/explanation/security/threat-model/): límites de confianza y supuestos de compromiso del host.
