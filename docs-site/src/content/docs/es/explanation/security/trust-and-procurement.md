---
title: Confianza y compras
description: >-
  Lo que el equipo de seguridad de un comprador puede comprobar hoy: preparación para
  certificaciones (sin afirmaciones), el alcance de una prueba de penetración, soporte,
  accesibilidad y evidencia de cumplimiento legible por máquina, y lo que todavía no
  existe.
---

Esta página es el punto de entrada para los equipos de seguridad, cumplimiento y
compras que evalúan Olivares AI. En el código y en el texto se aplica una regla:
**declara lo que está construido y es verificable; nunca afirmes una certificación que no
existe.** En Olivares AI Business, el módulo de cumplimiento informa de un requisito
respaldado solo por evidencia de diseño como `by_design`, nunca `satisfied`, y cada
framework del catálogo lleva un aviso que dice qué no demuestra la correspondencia.

:::note[Estado actual, sin sorpresas]
Olivares AI **no posee ningún informe SOC 2, ningún certificado ISO/IEC 27001 ni
42001**, **no ha sido sometido todavía a una prueba de penetración de terceros** y
**no** figura en el CSA STAR Registry. No hay fecha para ninguno de ellos. Lo que existe es
un paquete de preparación que puedes comprobar: relaciona requisitos con capacidades del
producto y con evidencia. FedRAMP/ATO queda explícitamente fuera del alcance del producto
autoalojado.
:::

## El paquete de confianza

El paquete completo orientado al comprador vive en el repositorio bajo `docs/trust/`:

- **Preparación para certificaciones** — requisitos de SOC 2 Type II, ISO/IEC 27001:2022
  e ISO/IEC 42001:2023, cada uno con la capacidad del producto y la evidencia que lo
  respalda. Incluye lo que un auditor pregunta sobre la IA: registros de prompts e
  interacciones, versiones de los modelos, linaje y la lista de proveedores de LLM. Los
  documentos dicen qué evidencia necesita una edición de pago.
- **Banco de respuestas a cuestionarios** — respuestas de proveedor para los dominios del
  Shared Assessments SIG 2026, con la fecha de su última revisión. El paquete también
  incluye autoevaluaciones con los cuestionarios CSA CAIQ v4 y AI-CAIQ.
- **Pruebas de penetración** — no se ha hecho ninguna prueba de terceros ni hay ninguna
  contratada, así que no hay fecha. El documento dice qué cubrirá una prueba y qué
  recibirán los clientes. Los hallazgos seguirán los objetivos de remediación de CVE
  publicados en `SECURITY.md`.
- **Arquitectura de referencia** — topologías de despliegue (nodo único, HA
  activo-pasivo, multirregión, air-gapped), zonas de confianza, mediciones de
  dimensionamiento fechadas con límites de carga, estimaciones de planificación,
  objetivos de RPO/RTO y la superficie de integración con IdP/SIEM/ITSM/KMS.
- **Artefactos de compra para la UE** — una plantilla para la documentación técnica del
  Anexo IV del Reglamento de IA de la UE, que dice qué evidencia da el servidor y qué
  escribes tú, y una correspondencia cláusula por cláusula con las cláusulas
  contractuales modelo MCC-AI de la Comisión (variantes High-Risk y Light).
- **Caso de seguridad del agente** — una plantilla de argumento estructurado de estilo
  CAE, prospectiva, con columnas de riesgo residual.
- **Riesgo de proveedor único** — qué pasa si el proveedor desaparece. Olivares AI
  Community, la compilación AGPL, sigue funcionando: no necesita clave de licencia, nunca
  llama al proveedor y puedes volver a compilarla desde el código público. Olivares AI
  Engineer y Olivares AI Business se compilan por separado y se distribuyen de forma
  privada. Una licencia comprada en línea renueva un arrendamiento de 72 horas con nuestro
  servicio de licencias. Sin ese servicio, las funciones de pago se detienen cuando
  termina el arrendamiento; el servidor, las funciones de Community y tus datos se
  mantienen.

## Lo que puedes verificar sin confiar en nosotros

El servidor es tuyo, así que puedes comprobar estos puntos directamente:

- **Releases:** firmas cosign, SBOM, procedencia SLSA Build L3 (SLSA v1.2), OpenVEX — consulta
  [Verificar una release](/es/how-to/verify-a-release/).
- **Contacto de seguridad y divulgación:** el canal de reporte, el plazo de divulgación
  coordinada y los objetivos de remediación de CVE se publican en `SECURITY.md` y se anuncian de
  forma legible por máquinas en [`/.well-known/security.txt`](https://olivares.ai/.well-known/security.txt)
  (RFC 9116), de modo que un escáner o un investigador encuentra el canal sin preguntar.
- **Evidencia de manipulación:** el audit ledger append-only, hash-chained y firmado
  por evento se verifica offline — consulta el
  [modelo de seguridad](/es/explanation/security/security-model/).
- **Evidencia de cumplimiento en vivo (Olivares AI Business):** el estado de los
  frameworks, el análisis de brechas, los paquetes de evidencia sellados
  (JSON/CSV/OSCAL), los AIBOM de modelos (CycloneDX 1.6 / SPDX 3.0.1 AI profile) y el
  calendario regulatorio son respuestas de API que un script puede leer. El producto
  guarda las fechas y las correspondencias como datos con versión fijada. Las model cards
  están en Olivares AI Engineer.
- **Afirmaciones operativas:** distingue objetivos operativos, mediciones
  históricas acotadas y compromisos con el cliente. Los objetivos de SLO y RPO/RTO
  no son líneas base medidas; las observaciones de dimensionamiento solo se aplican
  a la carga y plataforma registradas. Los tiempos medidos de restauración SQLite
  no cualifican la recuperación PostgreSQL ni una reconstrucción completa con
  claves, permisos y reconciliación de efectos externos. Consulta el estado de
  cualificación, la procedencia y los límites en `deploy/support-matrix.md`,
  `docs/17-PRODUCTION-READINESS-SLO.md` y `docs/SIZING-AND-CAPACITY.md`.

## Soporte y accesibilidad

- Olivares AI Business incluye soporte por correo electrónico en horario laboral, con el mejor
  esfuerzo posible y sin objetivo de respuesta. Olivares AI Enterprise añade objetivos no
  vinculantes de primera respuesta acordados en el contrato. El modelo de soporte
  y la vía de escalado se publican en `SUPPORT.md` y en la
  [oferta actual](https://olivares.ai/pricing); la cadena de escalado tiene hoy
  una sola persona de profundidad.
- El informe de conformidad de accesibilidad es una autoevaluación con
  **VPAT 2.5Rev INT** (WCAG 2.1/2.2 AA + Revised Section 508 + EN 301 549 V3.2.1) en
  `docs/accessibility/VPAT-olivares-admin.md`. Ninguna persona ha probado todavía la
  consola con un lector de pantalla, y el informe lo dice.
- La consola está disponible en 11 idiomas: inglés, español, alemán, francés, italiano,
  japonés, coreano, ruso, chino, ucraniano y portugués. El documento de idiomas del
  paquete de confianza dice qué traducciones esperan todavía la revisión de un hablante
  nativo.

## Centro de confianza público

El [Centro de confianza](https://olivares.ai/trust) del sitio web del producto explica la
misma evidencia de cada release en una página pública: procedencia SLSA Build L3, firmas
cosign, el SBOM, avisos OpenVEX y el script de verificación. Si tienes una licencia
comercial, el [portal de cliente](https://licenses.olivares.ai/portal) también muestra los
pasos de verificación de la release actual.

## Adónde ir a continuación

- [Modelo de seguridad](/es/explanation/security/security-model/) — cómo se defiende la
  plataforma a sí misma.
- [Modelo de amenazas](/es/explanation/security/threat-model/) — adversarios y fronteras
  de confianza.
- [Límites](/es/start/honesty-and-limits/) — qué funciona hoy frente a lo
  que está planificado, en todo el producto.
- [Centro de confianza](https://olivares.ai/trust) — verificación pública de la
  cadena de suministro y estado de cumplimiento.
