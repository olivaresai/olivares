---
title: Open core y licencias
description: >-
  Open core: Olivares AI Community es AGPL-3.0-only, el SDK y los conectores son
  Apache-2.0, y las ediciones Olivares AI Engineer y Olivares AI Business son comerciales. El binario AGPL
  no limita a nadie por número de personas, pero no
  incluye las capacidades de las ediciones de pago. Qué significa para quienes hacen self-hosting y para los autores de
  conectores.
---

Olivares AI es **open core**. Olivares AI Community se publica bajo la GNU Affero General
Public License: sesiones y chat, tus propios proveedores, un terminal, archivos, cambios y Git,
con usuarios ilimitados, cuentas locales y roles integrados. Olivares AI Engineer y Olivares AI
Olivares AI Business añaden capacidades que una licencia en tu servidor activa. Sus módulos están en el árbol público
`modules/` y el binario Olivares AI Community los rechaza por debajo de su edición; el resto del código comercial no
está en el repositorio público. Olivares AI Business incluye cuatro familias de capacidades en una suscripción.
Olivares AI Enterprise cubre el alcance negociado. Una licencia comercial ofrece la excepción legal al copyleft.

## La frontera de licencia

Las licencias siguen el árbol de fuentes. Cada fichero lleva una cabecera SPDX, y la
frontera se aplica en CI (un conector nunca puede importar el motor):

| Ruta | Licencia | Qué es |
|---|---|---|
| `core/` | **AGPL-3.0-only** | el motor: ingesta, bus de eventos, modelo de datos, runtime de módulos, API, authz, auditoría |
| `modules/` | **AGPL-3.0-only** | los 33 paquetes de módulos que forman los 37 módulos seleccionables (inventario, el mapa R/RW, FinOps, evals, guardrails, …) |
| `web/` | **AGPL-3.0-only** | la interfaz React |
| `sdk/` | **Apache-2.0** | las interfaces de conector/módulo, el contrato gRPC y los tipos compartidos |
| `connectors/` | **Apache-2.0** | los conectores (Claude, OpenAI, pgAudit, eBPF, cloud, Slack, SIEM, …) |
| overlay privado | **comercial** | el código comercial más allá de los módulos de Engineer y Business en `modules/`, entregado como binarios con licencia y ausente de este repositorio (`LicenseRef-Olivares-Commercial`) |

El sitio de documentación que estás leyendo forma parte del producto AGPL. Qué capacidad va en qué edición se escribe en un solo lugar, `docs/editions.md` en el repositorio; esta página no lo repite.

## Qué significa esto para ti

- **Self-hosting del producto (AGPL).** Puedes ejecutar, estudiar, modificar y
  redistribuir Olivares AI Community bajo la AGPL. Se aplica la cláusula de uso en red
  de la AGPL: si ofreces una versión modificada a terceros a través de una red, debes
  ofrecerles tu código fuente modificado. Para self-hosting interno esto rara vez es
  un problema; si quieres construir un producto *encima de* Olivares AI sin esa
  obligación, la licencia comercial existe exactamente para eso.
- **Construir conectores (Apache-2.0).** El SDK y los conectores son **Apache-2.0** —
  permisiva, sin copyleft. Puedes escribir un conector, mantenerlo propietario y
  distribuirlo como quieras. La frontera arquitectónica que hace esto seguro está
  aplicada: un conector Apache-2.0 **nunca importa el motor AGPL**; depende únicamente
  del SDK. Eso mantiene el ecosistema de conectores libre de la fricción del copyleft.
- **Una licencia comercial.** Las organizaciones que necesitan una excepción a
  las obligaciones de la AGPL pueden contactar con **enterprise@olivares.ai**.
  Olivares AI Business incluye las cuatro familias de capacidades indicadas abajo en una
  suscripción. Las condiciones de Olivares AI Enterprise se negocian; las familias no se venden por separado.

## Ediciones y precios

Las tres ediciones son Olivares AI Community, Olivares AI Engineer y Olivares AI Business.

| Edición | Precio | Alcance |
| --- | --- | --- |
| Olivares AI Community | Gratis, AGPL-3.0-only | Usuarios ilimitados; cuentas locales y roles integrados. Sin licencia. |
| Olivares AI Engineer | 19 USD/mes o 190 USD/año | Usuarios ilimitados; un servidor activo a la vez. Todo lo de Olivares AI Community y, además, lo que gestiona una persona avanzada o un equipo pequeño: el cockpit, el access map, reglas, skills, conocimiento, servidores MCP, uso y límites, proveedores compartidos y los secretos que usan los agentes. |
| Olivares AI Business | 99 USD/mes o 990 USD/año | Usuarios ilimitados; una entidad legal; una instancia activa a la vez. Todo lo de Olivares AI Engineer y, además, lo que necesita una empresa: inicio de sesión con la identidad de la organización, departamentos, supervisión de otras personas, exportación y retención del registro, cumplimiento y la flota. |

Con Olivares AI Enterprise, la empresa acuerda por contrato las capacidades y el servicio que necesita además de lo que incluye Olivares AI Business. El contrato puede cubrir varias entidades, más despliegues, mirrors air-gap, LTS personalizado y credenciales upstream acotadas emitidas por intercambio de tokens OAuth 2.0 (RFC 8693).

Olivares AI Server es la imagen de instalación que prepara una máquina con Olivares AI Community.

Olivares AI Business incluye **Regulated Operations**, **AI Runtime Security**,
**Compliance Packs** e **Identity & Scale**. Una licencia Business habilita las cuatro.
Puedes activar o desactivar cada familia; ninguna se vende por separado.
Los módulos de Business están en el árbol público `modules/` y el binario Community los rechaza
por debajo de su edición; la implementación privada se distribuye como
binarios comerciales, fuera del repositorio público.

### ¿Puedo comprar una familia de capacidades por separado?

No. Las cuatro familias nombradas están incluidas en la suscripción Olivares AI Business.
Elige facturación mensual o anual en [Precios](https://olivares.ai/pricing).

### ¿Y si necesito más de una instancia activa a la vez?

Contacta con **enterprise@olivares.ai** para un alcance Olivares AI Enterprise. Una licencia
Olivares AI Engineer o Olivares AI Business está activa en un servidor a la vez; puedes liberar un servidor en el portal de clientes para trasladar la licencia a otro servidor cuando expire el arrendamiento actual de 72 horas del servidor anterior (consulta las [Condiciones de compra](https://olivares.ai/legal/terms-of-purchase)). Olivares AI Enterprise cubre varias instancias
activas a la vez.


## Qué es abierto y qué es comercial

El binario abierto es Olivares AI Community; las ediciones de pago añaden capacidades que no incluye. El cockpit, el access map,
el inventario, las skills, el conocimiento, las evals y el sandbox son Engineer: la compilación abierta responde
`403 edition_required` nombrando Olivares AI Engineer, y lo que guardaste sigue siendo legible donde la página del módulo
lo indica. Los presupuestos y el análisis de gasto de FinOps, los frameworks y informes de cumplimiento, el envío a SIEM
y el enrutamiento de líder HA activo-pasivo son Business: la compilación abierta los rechaza y nombra Business (una ruta
de API responde `403 edition_required` o `501 business_required`, un comando de CLI sale con código 9, un interruptor de enrutamiento de líder HA impide que el
servidor arranque). Hay dos límites que merece la pena destacar porque la compilación abierta responde por ellos con honestidad en lugar de fingirlos:

- **SSO** — configurar el inicio de sesión con un proveedor de identidad OIDC o SAML 2.0 es de **Olivares AI Business**
  (línea base); por debajo de Olivares AI Business responde `403 edition_required`. La compilación Community no inicia sesión a nadie por SSO (un inicio de sesión responde `501 sso_not_configured`); un proveedor de identidad almacenado antes sigue siendo legible y aún se puede eliminar. Varios IdP activos
  (por tenant / por dominio), el mapeo de grupos al iniciar sesión, la exigencia de SSO y el servidor SCIM
  entrante también son de Olivares AI Business; activar un segundo IdP activo devuelve `multi_idp_requires_enterprise`.
- **Cuentas de usuario** — **ilimitadas en todas las ediciones**. Ni el binario de
  comunidad ni los comerciales imponen límite de asientos: ningún estado de licencia
  (válida, caducada, ausente) limita, desactiva ni borra una cuenta.

Consulta [Límites](/es/start/honesty-and-limits/) para el panorama
completo de qué es abierto y qué es comercial.

## La licencia nunca limita el producto abierto

Esto es importante y deliberado: en el binario abierto (AGPL), la validación de licencia es
**solo atestación**. El motor registra quién tiene una licencia y su estado; **nunca desactiva,
degrada ni bloquea** ninguna petición, ningún módulo ni el arranque por una comprobación de licencia, y se ejecuta
**sin conexión** (una firma Ed25519, sin servidor de licencias), por lo que el producto abierto funciona
air-gapped. El único lugar donde la licencia se *consume* en lugar de mostrarse es la compilación con licencia, para habilitar las capacidades que cubre la licencia comercial: una licencia de Olivares AI Engineer u Olivares AI Business comprada en línea verifica su firma Ed25519 localmente, activa el servidor en línea con `licenses.olivares.ai` (aprobado una vez en el portal de clientes) y renueva un arrendamiento de 72 horas cada 12 horas, mientras que una licencia de contrato sin conexión de Olivares AI Enterprise no hace ninguna llamada al servicio de licencias. Ninguna de las dos es nunca una comprobación en el binario abierto. Nunca limita usuarios: las cuentas son ilimitadas en todas las ediciones.
Así, la compilación abierta no tiene tope por licencia; lo que cambia en la edición con licencia son las capacidades que ejecuta además de Community,
no una clave de licencia que apague funciones de Community dentro del mismo binario.
Las respuestas `403 edition_required` descritas arriba no son una comprobación de licencia: el binario abierto
se compila como Olivares AI Community, que no incluye las capacidades de Olivares AI Engineer y Olivares AI
Business, y una licencia instalada en él no las añade.

## Por qué este modelo

La edición abierta hace lo que una persona necesita para trabajar con un agente sobre una
carpeta, y ninguna edición la limita por número de personas. Permisivo-para-todo (MIT/Apache en el
core) regalaría el core sin base comercial. Las licencias source-available no OSS (BSL, SSPL y similares) matarían la
adopción open source que es el objetivo de un ecosistema de conectores extensible. Así que el modelo es **open core**:
un producto copyleft creíble por sí solo, un SDK permisivo que mantiene el ecosistema de conectores sin fricción, y ediciones
comerciales que añaden capacidades que Community no incluye, más una excepción comercial limpia.

## Contribuir

Las contribuciones se aceptan bajo los términos de contribución del proyecto (el
repositorio incluye tanto un DCO como un CLA, además de una política de marca). Consulta
la guía `CONTRIBUTING` del repositorio para conocer el proceso actual.

## Relacionado

- [Instalar una licencia y pasar a Olivares AI Business](/es/how-to/install-a-license/) — dónde se
  guarda una licencia adquirida y cómo hacer el cambio in-place de Olivares AI Community → Olivares AI Business.
  Esta página explica el modelo; la otra detalla los pasos.
- [Modelo de seguridad](/es/explanation/security/security-model/) — por qué las licencias
  solo de atestación importan para un servidor air-gapped.
