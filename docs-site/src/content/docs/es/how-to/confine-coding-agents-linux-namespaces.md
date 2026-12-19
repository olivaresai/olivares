---
title: "Confinar agentes de programación con namespaces de Linux"
description: >-
  Cómo Olivares AI aísla cada sesión de agente mediante namespaces de usuario,
  montaje y red de Linux, Landlock, seccomp-BPF, pasta/slirp4netns, SELinux y
  AppArmor.
---

Ejecutar herramientas autónomas de programación en un host Linux compartido
exige límites estrictos a nivel de sistema operativo entre sesiones, usuarios y
el motor del host. **Olivares AI Community** incluye confinamiento completo del
sistema operativo para cada sesión por defecto: cada usuario mantiene su propio
home privado y las sesiones quedan aisladas del host y de otros usuarios.

## Capas de confinamiento por sesión

Cada sesión Linux iniciada por Olivares AI pasa por un helper de confinamiento
dedicado que apila varias primitivas de aislamiento del kernel:

| Capa | Mecanismo | Qué bloquea |
|---|---|---|
| **Namespaces de usuario y montaje** | Namespaces de usuario y montaje nuevos por sesión | Aísla la visibilidad del sistema de archivos y las asignaciones UID/GID respecto al host y otras sesiones. |
| **Landlock LSM** | Conjunto de reglas Landlock del kernel (Linux 5.13+) | Restringe el acceso al sistema de archivos a concesiones explícitas `ReadOnly`, `ReadWrite`, `Protect`, `Sealed` y `NoDelete` (con excepciones `KeepWritable` como el renombrado de ficheros de bloqueo en `.git`). |
| **Capacidades y `no_new_privs`** | `PR_SET_NO_NEW_PRIVS` y conjuntos de capacidades vaciados | Impide la escalada de privilegios mediante binarios setuid o capacidades Linux retenidas. |
| **Seccomp-BPF** | Filtro de syscalls en `amd64` y `arm64` | Bloquea `setns`, `unshare`, `ptrace`, `process_vm_readv`, `process_vm_writev`, `pidfd_getfd`, `io_uring_*`, `clone3`, llamadas ABI x32 y pares de sockets datagrama `AF_UNIX` no conectados. |
| **Namespace de red** | Netns aislado con direccionamiento link-local `169.254.1.0/24` | Aísla los sockets de la sesión frente al loopback del host (`127.0.0.1`), metadatos cloud (`169.254.169.254`) y `10.0.2.0/24`. |

## Enrutamiento de red con `pasta` (`passt`) y `slirp4netns`

Para sesiones con acceso a red, el motor conecta una pila de red en espacio de
usuario sobre `/dev/net/tun` dentro del namespace de red de la sesión:

- **`pasta` (de `passt`)** es la opción preferida cuando está instalada. El
  motor la ejecuta con `--no-map-gw` y sin reenvíos de puertos entrantes
  (`-T`/`-U`).
- **`slirp4netns`** se usa como respaldo si `pasta` no está disponible, lanzado
  con `--disable-host-loopback`.

Como el loopback del host nunca se mapea dentro del namespace de la sesión, un
agente no puede alcanzar bases de datos locales ni listeners internos del motor
directamente. Las consultas DNS a `169.254.1.3` se reenvían al resolvedor del
host, mientras que el tráfico HTTP(S) pasa por el proxy de salida de sesión
para que las claves de proveedor permanezcan en el servidor. En modo sin
conexión, la sesión mantiene un namespace de red vacío sin ruta externa.

## SELinux en EL 10, Fedora y openSUSE

En distribuciones basadas en RPM con SELinux en modo `targeted` enforcing, el
paquete `olivares-selinux` instala el módulo de política `olivares` (prioridad
200) junto con `container-selinux` y `passt-selinux`:

- Confina el motor de Olivares AI, los helpers de sesión, terminales,
  herramientas de IA y directorios de datos en dominios propios sin reetiquetar
  otros servicios del host.
- Usa `passt-selinux` (`pasta_t`) para que `pasta` pueda adjuntar red en
  espacio de usuario a los namespaces de sesión bajo modo enforcing.
- Expone booleanos como `olivares_engine_bind_http` (puerto `8443`) y
  `olivares_engine_connect_local_models` (puertos `1234`, `8000`, `8080`),
  ambos activados por defecto.

Comprueba el estado de SELinux en el host:

```bash
getenforce
semodule -l | grep -E 'olivares|passt'
```

## AppArmor en Ubuntu 24.04+ y Debian 13+

Ubuntu 24.04+ y los kernels recientes de Debian restringen por defecto los
namespaces de usuario sin privilegios. Olivares AI incluye un perfil AppArmor
(`olivares-engine` para `/usr/bin/olivares`) que concede `userns` al sandbox de
sesión del motor manteniendo intacta la restricción global del host.

Comprueba que el perfil está cargado:

```bash
sudo aa-status | grep olivares-engine
```

## Verificar requisitos del host

1. **Landlock del kernel:** ejecuta Linux 5.13 o superior con `landlock`
   habilitado en la lista LSM del kernel.
2. **Dispositivo TUN:** asegúrate de que `/dev/net/tun` existe (y pásalo con
   `--device /dev/net/tun` si ejecutas el motor en contenedor).
3. **Pila de red en espacio de usuario:** instala `passt` (que provee `pasta`)
   o `slirp4netns`.
4. **Control de acceso obligatorio:** mantén SELinux en `Enforcing` en EL 10 /
   Fedora / openSUSE, o mantén activo el perfil AppArmor `olivares-engine` en
   Ubuntu 24.04+ / Debian 13+.

## Relacionado

- [Endurecer un despliegue](/es/how-to/security-hardening/): valores seguros
  por defecto y puertas de aprobación.
- [Modelo de amenazas](/es/explanation/security/threat-model/): activos,
  fronteras de confianza y niveles de cobertura.
