---
title: Identidad
description: Postura de identidad de solo lectura y federación de identidad de cargas de trabajo, que se pueden seleccionar por separado de la gobernanza.
---

**Edición:** todas las ediciones, desde Olivares AI Community.

`identity` es el módulo de postura de identidad de solo lectura. Está **seleccionado por defecto**
en una instalación nueva y requiere [gobernanza](/es/reference/modules/vi-governance/). Su
descriptor es `olivares.identity-console`; su nombre seleccionable y su espacio de nombres de API
son `identity`. Compartir el paquete de gobernanza no lo convierte en el mismo módulo que la
gobernanza.

La página **Personas** de la consola muestra cada persona, su rol y su última actividad:

<img class="light:sl-hidden" src="/console/identity-dark.png" alt="Personas: cada persona con su rol, sus cuentas de las herramientas de IA y su última actividad, junto a lo que puede hacer cada rol.">
<img class="dark:sl-hidden" src="/console/identity-light.png" alt="Personas: cada persona con su rol, sus cuentas de las herramientas de IA y su última actividad, junto a lo que puede hacer cada rol.">

Todas las ediciones sirven el estado de conexión del inicio de sesión con el proveedor de identidad de una organización en `/v1/m/identity/sso`; configurar ese proveedor es de Olivares AI Business. La federación de identidad de cargas de trabajo (WIF), la postura de claves externas y la residencia del espacio de trabajo requieren Olivares AI Business: por debajo de Olivares AI Business, sus rutas (`/v1/m/identity/wif`, `/v1/m/identity/external-keys` y `/v1/m/identity/residency`) responden `403 edition_required` y nombran Olivares AI Business, y la consola oculta sus vistas. El ciclo de vida de identidades gestionadas, que sirve la gobernanza, también es de Olivares AI Business; véase el final de esta página. Seleccionar `identity` no añade una capacidad de Olivares AI Business a una compilación de Olivares AI Community.

En Olivares AI Business, el grafo de WIF distingue la configuración declarada de la observada
cuando hay una fuente en vivo disponible. La presencia de un certificado es un booleano; la
respuesta no expone el contenido de los certificados, las claves del proveedor ni los tokens de
identidad.

Son vistas de solo lectura. No crean ni editan objetos de federación del proveedor. Los
proveedores de postura sin configurar informan de su disponibilidad y del motivo; un grafo
declarado vacío no demuestra que haya una federación en vivo configurada. Las rutas requieren
`governance:idposture:read`.

Usa **Ajustes > Módulos** en la consola, o el CLI:

```sh
olivares modules ls
olivares modules on identity
olivares modules off identity
```

El ciclo de vida de identidades gestionadas y la autorización de directorio son capacidades de
gobernanza de Olivares AI Business. Consulta la [referencia del CLI](/es/reference/cli/#command-olivares-identity)
para los comandos de postura.

Con Olivares AI Business, `olivares identity wif` lee el grafo de federación.
