---
title: Dónde encaja Olivares AI con tu IdP
description: >-
  Olivares AI no es un proveedor de identidad. Cada edición tiene sus propias
  cuentas. Olivares AI Business permite además iniciar sesión con tu proveedor de
  identidad y lee las identidades de tus personas y agentes.
sidebar:
  order: 3
---

Olivares AI no es un proveedor de identidad (IdP) y no sustituye al tuyo. Esta página explica cómo
inician sesión las personas en cada edición y qué lee el servidor de tu directorio.

## Personas

- **Cada edición tiene sus propias cuentas.** Una persona inicia sesión con una contraseña o una
  passkey, y el servidor guarda la cuenta. El número de cuentas no tiene límite.
- **Olivares AI Business conecta tu proveedor de identidad.** Las personas inician sesión con un
  proveedor OIDC o SAML, por ejemplo Keycloak, Okta o Microsoft Entra ID.
- **Identity & Scale, una familia de Olivares AI Business, conecta tu directorio.** Añade LDAP y
  Active Directory, varios proveedores a la vez, grupos que dan un rol y SCIM: quien sale de tu
  directorio también pierde el acceso a Olivares AI.

En Olivares AI Community y Olivares AI Engineer, las personas inician sesión con las cuentas del
servidor. Si intentas añadir un proveedor de identidad, el servidor lo rechaza e indica la edición
que lo incluye.

<img class="light:sl-hidden" src="/overview/06-identity-dark.webp" alt="Personas en Olivares AI Business: cada persona con su rol, sus cuentas y su última actividad, junto a lo que puede hacer cada rol.">
<img class="dark:sl-hidden" src="/overview/06-identity-light.webp" alt="Personas en Olivares AI Business: cada persona con su rol, sus cuentas y su última actividad, junto a lo que puede hacer cada rol.">

## Agentes

Las plataformas en la nube ya dan a cada agente su propia identidad. Con Identity & Scale, Olivares
AI Business lee esas identidades:

| Registro | Qué lee el servidor |
|---|---|
| Microsoft Entra Agent ID | Los agentes y sus blueprints, propietarios y patrocinadores. Un blueprint que inicia sesión con un secreto se registra como hallazgo |
| AWS AgentCore Identity | Los agentes y sus identidades de carga de trabajo |
| Google Agent Identity | Los agentes y su SPIFFE ID |
| SPIRE | Las cargas de trabajo registradas en tu servidor SPIRE, a partir de una exportación que tú proporcionas |

Esto no cambia nada en el registro. Sin una credencial, el servidor no lee nada.

El [mapa de acceso](/es/reference/glossary/#mapa-de-acceso), desde Olivares AI Engineer, muestra qué identidad hay detrás de cada
acceso y [con qué seguridad lo sabe](/es/reference/glossary/#atribución) el servidor.

## Qué no cambia

Conservas tu proveedor de identidad, tu directorio y tu registro de agentes. Nada sale de ellos: el
servidor se ejecuta en tu propia infraestructura y los lee directamente.

No hay telemetría obligatoria. Olivares AI Community nunca llama a Olivares AI. Olivares AI Engineer
y Olivares AI Business comprados en línea renuevan su licencia con `licenses.olivares.ai`, y un
contrato de Olivares AI Enterprise puede incluir una licencia que no necesita ninguna llamada.
[Qué sale de tu red](/es/explanation/security/security-model/#autoalojado-el-cliente-decide-qué-cruza-su-perímetro)
recoge todos los casos.
