---
title: Open core y licencias
description: >-
  Olivares AI Community es gratis y de código abierto bajo AGPL-3.0-only. El SDK, los conectores y
  las bibliotecas cliente son Apache-2.0. Olivares AI Engineer, Business y Enterprise son comerciales.
---

Olivares AI Community es gratis y de código abierto, para cualquier número de personas. Olivares AI
Engineer, Olivares AI Business y Olivares AI Enterprise añaden capacidades que activa una licencia. Su
código es privado y no está en el repositorio público.

## Qué es código abierto

Cada archivo fuente dice su licencia en las primeras líneas.

| Carpeta | Licencia | Qué contiene |
|---|---|---|
| `cmd/`, `core/` | **AGPL-3.0-only** | El servidor y su línea de comandos |
| `modules/` | **AGPL-3.0-only** | Los módulos de Community, como sesiones, archivos, aprobaciones, documentos y publicación con Git |
| `web/` | **AGPL-3.0-only** | La consola |
| `sdk/`, `connectors/`, `clients/` | **Apache-2.0** | El SDK, los conectores y las bibliotecas cliente |
| Fuera del repositorio | **Comercial** | Las ediciones de pago, que se entregan como programas y paquetes firmados |

## Qué te permiten las licencias

- **Ejecutarlo en tu propio servidor.** Puedes usar, estudiar, cambiar y compartir Olivares AI
  Community. Si lo cambias y otras personas usan tu versión a través de una red, la AGPL dice que debes
  ofrecerles tu código cambiado. Si lo ejecutas tal cual, esta obligación no se aplica.
- **Escribir un conector.** El SDK es Apache-2.0, así que tú eliges la licencia de tu conector, y puede
  ser privada. Un conector usa el SDK y nunca importa el código del servidor.
- **Crear un producto encima sin las obligaciones de la AGPL.** Escribe a **enterprise@olivares.ai**
  para pedir una licencia comercial.

## Cuánto cuesta cada edición

| Edición | Precio | Qué te da |
|---|---|---|
| Olivares AI Community | Gratis | Sesiones con las herramientas de IA oficiales, archivos, terminal, Git, tus propias aprobaciones, el registro firmado y copias de seguridad. Sin licencia. |
| Olivares AI Engineer | 19 USD al mes o 190 USD al año | Todo lo de Community, más claves de la organización compartidas, skills, conocimiento, servidores MCP, reglas, el mapa de acceso, y uso y límites. Un servidor activo a la vez. |
| Olivares AI Business | 99 USD al mes o 990 USD al año | Todo lo de Engineer, más inicio de sesión con la identidad de la organización, departamentos, presupuestos, cumplimiento, exportación del registro, alta disponibilidad y la flota. Una entidad legal y un servidor activo a la vez. |
| Olivares AI Enterprise | Por contrato | Todo lo de Business, más lo que diga el contrato, como varias organizaciones, varios servidores activos, instalación sin acceso a internet y versiones de larga duración. |

El precio es por servidor, nunca por persona: ninguna edición limita el número de usuarios. Una licencia
está activa en un servidor a la vez, y puedes
[moverla a otro servidor](/es/how-to/install-a-license/#mover-la-licencia-a-otro-servidor).

Olivares AI Business incluye cuatro familias de capacidades: **Regulated Operations**,
**AI Runtime Security**, **Compliance Packs** e **Identity & Scale**. Un administrador activa o
desactiva cada una. Ninguna se vende por separado.

Olivares AI Server es la imagen de instalación que prepara una máquina con Olivares AI Community.

[`docs/editions.md`](https://github.com/olivaresai/olivares/blob/main/docs/editions.md) enumera cada
capacidad con su edición. La [página de precios](https://olivares.ai/pricing) tiene los precios actuales.

## Qué hace una licencia

**Olivares AI Community no necesita licencia y no se conecta con nosotros.** No contiene el código de las
ediciones de pago. Si le pides una capacidad de pago, la respuesta nombra la edición: la API responde
`403 edition_required` o `501 business_required`, y la línea de comandos termina con el código 9. Una
licencia no añade código a ese programa:
[instala en su lugar el programa de las ediciones de pago](/es/how-to/install-a-license/). Tus datos se
quedan donde están.

**Una licencia comprada en línea necesita una activación.** Tu servidor comprueba la licencia por sí mismo
y después renueva cada 12 horas, aproximadamente, un arrendamiento de 72 horas con
`licenses.olivares.ai`. Si no puede llegar a esa dirección, las capacidades de pago funcionan hasta que
termina el arrendamiento.

**Un contrato de Olivares AI Enterprise puede incluir una licencia sin conexión.** Un servidor con esa
licencia no se conecta con nosotros.

**Cuando una licencia termina, conservas tus datos.** Las capacidades de pago rechazan trabajo nuevo.
Community sigue funcionando, ninguna cuenta se limita ni se borra, y puedes leer, exportar y eliminar lo
que guardaste.

## Por qué este modelo

La AGPL mantiene abierto el producto: quien ofrece una versión cambiada debe compartir el cambio.
Apache-2.0 en el SDK y los conectores permite que cualquiera conecte una herramienta con sus propias
condiciones. Las ediciones de pago pagan el trabajo.

## Contribuir

Firma cada commit (DCO) y firma una vez el acuerdo de contribución (CLA) antes de que se acepte tu primer
cambio. La
[guía de contribución](https://github.com/olivaresai/olivares/blob/main/.github/CONTRIBUTING.md) tiene
los pasos.

## Relacionado

- [Instalar una licencia](/es/how-to/install-a-license/): activarla, cambiar al programa de pago y moverla.
- [Límites](/es/start/honesty-and-limits/): lo que Olivares AI no hace.
- [Modelo de seguridad](/es/explanation/security/security-model/): cómo protege el servidor lo que guarda.
