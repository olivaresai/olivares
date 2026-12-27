---
title: Evidencia del Reglamento de IA de la UE a partir de datos de runtime
description: >-
  Qué pide el Reglamento de IA de la UE, qué registros guarda ya un servidor de
  Olivares AI, qué tienes que escribir tú y desde qué fecha se aplican las reglas
  de alto riesgo.
---

El Reglamento de IA de la UE (Reglamento (UE) 2024/1689) pide registros: qué hizo un sistema de IA, quién
lo vigiló y quién podía detenerlo. Un servidor que inicia las herramientas y registra su trabajo ya tiene
muchos de ellos.

:::caution[No es asesoramiento legal]
Ningún archivo de Olivares AI es un certificado. Tus obligaciones dependen de dos preguntas para tu
asesoría jurídica: ¿tu sistema es de alto riesgo?, ¿eres su proveedor o el responsable de su despliegue?
:::

## Qué te da Olivares AI

| Artículo | La ley pide | Olivares AI te da | Edición |
|---|---|---|---|
| 4 | Medidas para que tu personal entienda mejor la IA | Un archivo con tus condiciones de uso de la IA, quién las aceptó y cuándo, y la formación que registraste | Business |
| 9 | Un sistema de gestión de riesgos | Un nivel de riesgo sugerido para cada agente. Decide una persona | Business |
| 11 y anexo IV | Documentación técnica | Un archivo por cada sistema de IA. Marca las secciones que tienes que escribir tú | Business |
| 12 | Registros automáticos de lo que ocurre | El [registro firmado](/es/reference/glossary/#registro-firmado-ledger). `olivares audit verify` muestra si alguien lo cambió | Todas las ediciones |
| 14 | Personas que puedan vigilar y detener el sistema | [Aprobaciones](/es/how-to/cookbook/hitl-approvals/) antes de una acción, y el [kill switch](/es/how-to/cookbook/kill-switch-drill/) | Todas las ediciones |
| 15 | Precisión, solidez y seguridad | Los resultados de las pruebas que haces a las respuestas de un modelo (evaluaciones) | Engineer |
| 19 y 26 | Registros automáticos guardados al menos seis meses | El registro firmado se queda en tu servidor y ninguna programación de retención lo borra | Todas las ediciones |
| 72 | Un plan para vigilar el sistema en uso | Hallazgos de seguridad, alertas y accesos que nadie esperaba | Engineer |

Cada edición incluye las anteriores: Community, Engineer, Business.

## Qué escribes tú

- La finalidad del sistema, su diseño y los motivos de tus decisiones.
- Los datos con los que se entrenó, su calidad y sus sesgos, y la potencia de cálculo que hizo falta.
- El aviso a las personas de que hablan con una IA y la marca del contenido generado por IA (artículo 50).
- La declaración UE de conformidad (artículo 47).

## Desde qué fecha

El Reglamento (UE) 2026/1744 aplazó las reglas para los sistemas de alto riesgo: al **2 de diciembre de
2027** para los del anexo III y al **2 de agosto de 2028** para los del anexo I. Otros artículos tienen sus
propias fechas. Olivares AI Business las muestra, cada una con su fuente, en
**Cumplimiento > Calendario regulatorio**, y `olivares compliance calendar --framework eu_ai_act` imprime
la misma lista.

## Obtén los archivos

Necesitas Olivares AI Business.

- **Paquete de evidencia.** En **Cumplimiento > Evidencia**, elige el Reglamento de IA de la UE y exporta
  el paquete en JSON, CSV u OSCAL. El paquete va sellado, así que un cambio posterior se nota.
- **Archivo del anexo IV.** Envía tus propias notas, en JSON, a
  `POST /v1/m/compliance/eu-ai-act/annex-iv?system_ref=<system>`. Las secciones que el servidor no puede
  rellenar dicen `operator_input_required`. Descarga el archivo de
  `GET /v1/m/compliance/eu-ai-act/annex-iv/{id}/export`.
- **Archivo de alfabetización en IA.** `GET /v1/m/compliance/eu-ai-act/literacy/export` lo devuelve en JSON
  o CSV.

La consola todavía no tiene una página para los dos últimos. Un servidor con Olivares AI Business describe
estas rutas en `/openapi.beta.json`.

## Dónde están los registros

En tu propio servidor, en una base de datos que gestionas tú. Tú decides adónde envías una copia. Lo que
las personas preguntan a una herramienta va al fabricante de su modelo: [Límites](/es/start/honesty-and-limits/) dice cuáles.
