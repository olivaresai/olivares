---
title: "Registrar enclaves autoalojados de Olivares AI en NetBox y Nautobot (IPAM/DCIM)"
description: >-
  Modela servidores de Olivares AI, nodos de inferencia GPU, VLAN y VRF
  aisladas, campos personalizados de caducidad de certificados TLS y prefijos
  de salida permitidos en NetBox o Nautobot, automatiza cortafuegos y DNS,
  habilita consultas de solo lectura sin secretos y concilia desviaciones.
---

Cuando operas Olivares AI sobre servidores dedicados del plano de control, nodos de inferencia GPU y enclaves de red segmentados, las hojas de cálculo y los inventarios manuales se desactualizan con rapidez. Registrar tu topología de Olivares AI en **NetBox** o **Nautobot** convierte tu base de datos IPAM/DCIM en la **Fuente de Verdad (Source of Truth, SoT)** autoritativa para direccionamiento, aislamiento por VLAN/VRF, ciclo de vida de certificados y listas blancas de salida.

Esta guía explica cómo modelar despliegues de Olivares AI en NetBox o Nautobot, generar configuraciones de cortafuegos y DNS desde ese modelo, ofrecer consultas de inventario de solo lectura sin colocar tokens API dentro de las sandboxes de los agentes y detectar desviaciones de forma continua.

## 1. Modelar servidores de Olivares AI, nodos GPU, VLAN y VRF

Empieza representando los límites físicos y lógicos de cada enclave de Olivares AI para que cada host, puerto de escucha y segmento de red tenga un propietario explícito.

### Taxonomía DCIM e IPAM recomendada

| Tipo de objeto | Convención de nombres | Función en un enclave de Olivares AI |
| --- | --- | --- |
| **VRF** | `vrf-ai-enclave-prod` | Aísla las tablas de enrutamiento del plano de control y de inferencia de Olivares AI respecto a las redes corporativas generales. |
| **VLAN** | `vlan-410-ai-control`, `vlan-420-ai-gpu` | Separa el servidor Go de Olivares AI (TCP `8443` HTTPS/SSE/WebSocket y `8444` gRPC) del tráfico este-oeste de inferencia GPU. |
| **Prefijo** | `10.240.10.0/24`, `10.240.20.0/24` | Asigna subredes deterministas para hosts del plano de control y nodos GPU, además de reservas `/32` para IP virtuales. |
| **Device Role** | `olivares-control-plane`, `olivares-gpu-node` | Distingue los hosts que ejecutan el servicio systemd `olivares` o nodos Kubernetes del hardware GPU dedicado a inferencia. |
| **Service** | `olivares-https (8443/tcp)`, `olivares-grpc (8444/tcp)` | Documenta los sockets en escucha en cada dispositivo o VM para generar reglas de cortafuegos automáticamente. |

En despliegues sobre Linux, alinea la IP primaria de cada dispositivo o máquina virtual con el nombre DNS configurado en `OLIVARES_PUBLIC_URL` (por ejemplo, `https://ai.example.lan:8443` o `https://ai.example.lan` detrás de un proxy inverso).

## 2. Rastrear caducidad de certificados TLS y prefijos de salida permitidos

Tanto NetBox como Nautobot ofrecen **Custom Fields**, **Tags** y **Config Contexts** para que los equipos de seguridad y redes controlen el estado de los certificados y los destinos de salida permitidos junto al registro de cada host.

### Campos personalizados para seguimiento TLS

Crea los siguientes campos personalizados vinculados a `dcim.device` y `virtualization.virtualmachine` (acotados al rol `olivares-control-plane`):

- `olivares_public_url` (`text`): URL HTTPS canónica servida a los usuarios, llaves de acceso (passkeys) y callbacks OIDC/SAML.
- `tls_ca_mode` (`select`: `local-ca`, `enterprise-pki`, `acme-dns`): Indica si el host sirve la `Olivares AI local CA`, una cadena PEM cargada manualmente o un certificado renovado por ACME.
- `tls_cert_expiry` (`date`): Fecha `notAfter` del certificado rellenada a partir de `olivares certificate show` o una sonda TLS automatizada.
- `tls_cert_sha256` (`text`): Huella SHA-256 del certificado activo o de la CA para verificación fuera de banda.

### Roles de prefijo y etiquetas para listas blancas de salida

En lugar de repartir listas de IP manualmente en cada cortafuegos, modela los destinos salientes aprobados como prefijos IPAM etiquetados con `olivares-egress-allow`:

- **Proveedores de identidad (OIDC/SAML):** Prefijo o contexto de configuración FQDN dedicado a los endpoints del IdP corporativo.
- **Proveedores de modelos e inferencia interna:** Prefijos para las API de LLM aprobadas o tu VLAN interna de inferencia GPU (`10.240.20.0/24`).
- **Colectores SIEM y telemetría:** Prefijos para reenvío de registros de auditoría y objetivos de recolección Prometheus.
- **Repositorios y réplicas de paquetes:** Prefijos para repositorios firmados o réplicas internas en entornos aislados.

## 3. Automatizar cortafuegos y DNS desde la Fuente de Verdad

Con los dispositivos, servicios y prefijos de salida modelados en NetBox o Nautobot, utiliza sus API GraphQL o REST para renderizar configuraciones deterministas en lugar de editar reglas a mano.

### Consultar los endpoints del enclave mediante GraphQL

Tanto NetBox como Nautobot exponen endpoints GraphQL (`/graphql/`) que devuelven hosts del plano de control, IP primarias y prefijos de salida en una sola solicitud:

```graphql
query OlivaresEnclaveIntent {
  device_list(role: "olivares-control-plane", status: "active") {
    name
    primary_ip4 { address }
    custom_field_data
  }
  prefix_list(tag: "olivares-egress-allow", status: "active") {
    prefix
    description
  }
}
```

Integra la salida JSON en tu flujo de gestión de configuración (Ansible, Terraform o plantillas ejecutadas en CI) para:

1. **Publicar registros DNS internos:** Genera registros `A` y `PTR` coherentes con `olivares_public_url` para que los navegadores y las llaves de acceso resuelvan el nombre exacto del certificado.
2. **Generar reglas de cortafuegos de host y perímetro:** Permite TCP `8443` entrante (o `443` mediante proxy) desde subredes de usuarios autorizados, limita TCP `8444` únicamente a subredes de colectores registrados y restringe la salida de `vlan-410-ai-control` estrictamente a los prefijos etiquetados `olivares-egress-allow`.
3. **Actualizar backends de proxy inverso o Kubernetes Gateway:** Mantén sincronizadas las listas de IP de destino cada vez que sustituyas un nodo del plano de control.

## 4. Habilitar consultas de inventario de solo lectura sin secretos para agentes

Los agentes de programación y operaciones suelen necesitar responder preguntas de infraestructura («¿En qué VLAN está `olivares-prod-01`?» o «¿Qué prefijos de salida están aprobados?») sin recibir credenciales capaces de modificar la red ni fugarse desde una sandbox.

Aplica un patrón de **sandbox sin secretos (zero-secret)**:

1. **Crea un token estrictamente de solo lectura en NetBox o Nautobot:** Asocia el token a un grupo con permisos únicamente de lectura (`view`) sobre `dcim`, `ipam` y `virtualization`, excluyendo secretos, usuarios y acciones de escritura.
2. **Mantén el token fuera de las sandboxes de agentes:** Almacena el token de NetBox/Nautobot solo en un conector gobernado del lado del servidor o en una pasarela HTTP/MCP de solo lectura externa al entorno de ejecución del agente. Nunca inyectes el token en variables de entorno de un contenedor o shell de agente.
3. **Aplica políticas restrict-only y RBAC de Olivares AI:** Controla mediante RBAC qué roles pueden invocar la herramienta de consulta de inventario, impón métodos HTTP de solo lectura (`GET` o consultas GraphQL de lectura) y registra cada consulta y su actor en el registro de auditoría estructurado de Olivares AI.

## 5. Conciliar desviaciones entre enclaves activos y la Fuente de Verdad

Una Fuente de Verdad pierde valor si la infraestructura real diverge de ella. Ejecuta una tarea programada de conciliación (mediante temporizador systemd, CronJob de Kubernetes o Nautobot Job) que compare el estado vivo de Olivares AI frente a NetBox/Nautobot:

```sh
# Ejemplo: leer la caducidad del certificado activo en un host de Olivares AI
olivares certificate show
openssl s_client -connect ai.example.lan:8443 -servername ai.example.lan </dev/null 2>/dev/null \
  | openssl x509 -noout -enddate -fingerprint -sha256
```

Concilia cuatro clases de desviación:

- **Desviación de caducidad de certificados:** Compara la fecha real `notAfter` con `tls_cert_expiry` en NetBox/Nautobot y emite una alerta si el certificado caduca en menos de 30 días o si la huella cambió inesperadamente.
- **Desviación de salud y direcciones de hosts:** Contrasta los hosts activos y la salida de `olivares readyz` / `olivares doctor` con los dispositivos en estado `active` del rol `olivares-control-plane`.
- **Puertos no gestionados:** Señala cualquier host de `vlan-410-ai-control` que exponga puertos distintos de `8443/tcp` y `8444/tcp`.
- **Desviación de prefijos de salida:** Compara los conjuntos activos del cortafuegos (`nft list ruleset` o exportaciones ACL perimetrales) con los prefijos `olivares-egress-allow` y rechaza reglas no documentadas.

## 6. NetBox frente a Nautobot para enclaves de Olivares AI

| Capacidad | NetBox | Nautobot |
| --- | --- | --- |
| **Modelo IPAM/DCIM base** | Sitios, racks, dispositivos, VRF, VLAN, prefijos y servicios maduros de fábrica. | Derivado de NetBox con jerarquías flexibles de ubicación y modelos nativos de estados y relaciones. |
| **Consultas GraphQL y API** | API GraphQL de solo lectura y API REST completa para CI/CD y consultas de lectura. | Consultas GraphQL guardadas y API REST orientadas a pipelines de automatización de red. |
| **Automatización y conciliación** | Event Rules, Webhooks y Custom Scripts para validación y disparadores externos. | Framework integrado de Jobs con sincronización Git para conciliación programada de desviaciones. |
| **Validación y gobierno de datos** | Custom Validation Rules, Custom Fields e historial completo de cambios de objetos. | Aplicación Data Validation Engine, Custom Fields y restricciones de relación avanzadas. |
| **Mejor encaje para Olivares AI** | Equipos que ya estandarizan en NetBox para DCIM de centro de datos y flujos ligeros con webhooks. | Equipos que buscan Jobs programados integrados, contextos de configuración en Git y agregación SoT nativa. |

## Lista de verificación

- [ ] Cada host del plano de control y nodo GPU de Olivares AI está registrado con VRF, VLAN, IP primaria y `Device Role` explícitos.
- [ ] Los campos personalizados (`olivares_public_url`, `tls_ca_mode`, `tls_cert_expiry`, `tls_cert_sha256`) están completos y coinciden con `olivares certificate show`.
- [ ] Todos los destinos salientes aprobados (IdP, proveedores de modelos, SIEM, réplicas) llevan la etiqueta `olivares-egress-allow` y generan las reglas de cortafuegos.
- [ ] Los registros DNS internos para `OLIVARES_PUBLIC_URL` se generan desde IPAM y resuelven correctamente desde las subredes de clientes.
- [ ] Las consultas de inventario de agentes usan un token de solo lectura (`view`) almacenado fuera de la sandbox, protegido por RBAC de Olivares AI y registrado en auditoría.
- [ ] La conciliación programada comprueba caducidad de certificados, puertos activos y conjuntos de salida frente a la Fuente de Verdad.

## Documentación relacionada

- [Instalar Olivares AI en tu red](/es/how-to/install-on-your-network/)
- [Cambiar el puerto y el certificado](/es/how-to/change-port-and-certificate/)
- [Endurecimiento de seguridad](/es/how-to/security-hardening/)
- [Guía de autoalojamiento](/es/how-to/self-hosting/)
