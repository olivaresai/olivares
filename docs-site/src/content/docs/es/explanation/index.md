---
title: "Explicación"
description: "Arquitectura, access map, seguridad, despliegue y licencias de Olivares AI."
---

Aquí están las explicaciones de arquitectura, seguridad y licencias.
Para instrucciones, usa el [tutorial](/es/tutorials/getting-started/single-node/) o las
[guías](/es/how-to/connect-claude-code/). Los detalles de las interfaces están en la
[referencia](/es/reference/); los tipos de página se explican en
[Cómo está organizada la documentación](/es/start/how-the-docs-are-organized/).

:::note[Límites]
Algunas capacidades son parciales o están planificadas. Consulta cada página y los
[límites](/es/start/honesty-and-limits/) antes de usarlas.
:::

## Una plataforma modular: motor + módulos + conectores

El binario Go `olivares` incluye la consola, servida desde el mismo origen que la API.
El motor ofrece la ingesta, un bus de eventos en el proceso, el SDK de conectores, el runtime de
módulos, el almacenamiento multiinquilino, las API REST y gRPC, la autenticación, la autorización y
el registro de auditoría de solo anexado. Los módulos usan esos servicios; los conectores los
alimentan a través del SDK y no importan el núcleo.

SQLite es el almacén por defecto para un solo nodo y para entornos aislados. PostgreSQL añade
seguridad a nivel de fila para despliegues multiinquilino. NATS es un enlace opcional del bus de
eventos. Los 33 módulos tienen distintos grados de madurez; el registro de modelos propios y el
fine-tuning están planificados.

La [visión general de la arquitectura](/es/explanation/architecture/overview/) describe el motor,
el modelo de datos y las topologías de despliegue.

## El access map: read-first, minimal-data, Permitted-vs-Observed

El access map R/RW muestra qué agente lee o escribe cada recurso:

- **Read-first.** El mapa observa mediante telemetría, registros de auditoría nativos y un respaldo
  eBPF en el kernel: está fuera de la ruta de datos, nunca dentro. No hace de proxy, no intercepta
  ni detiene el tráfico en vivo.
- **Minimal-data.** Guarda solo la relación (agente → recurso, lectura o escritura) junto con la
  fuente de la señal y un nivel de confianza. No guarda contenidos, secretos ni datos personales.

La diferencia Permitted-vs-Observed compara el acceso declarado con la actividad observada. La ruta
cooperativa de alta fidelidad es Claude Code mediante OpenTelemetry más la introspección MCP,
corroborada por la auditoría nativa del almacén (por ejemplo, pgAudit clasificando lecturas y
escrituras, o CloudTrail mostrando accesos de solo lectura al almacenamiento de objetos); el
respaldo no cooperativo es eBPF en el kernel. Las anotaciones MCP se tratan como no fiables según
la especificación MCP y se corroboran, nunca se creen por sí solas.

:::caution[La cobertura es escalonada]
La fidelidad depende de la fuente. Es limpia para bases de datos SQL, almacenes de objetos y data
warehouses; con pérdidas para sistemas como bases de datos documentales y vectoriales, y no se
puede lograr de forma pasiva en algunos almacenes (por ejemplo Redis, SQLite o D1). El mapa muestra
su nivel de confianza en lugar de inventar una atribución que no tiene.
:::

→ Lee el [modelo de seguridad](/es/explanation/security/security-model/) para la postura y el
[modelo de amenazas](/es/explanation/security/threat-model/) para los supuestos y los límites.

## Self-hosted y open-core

Los colectores se ejecutan en la infraestructura del cliente. El motor se despliega como un binario,
con colectores distribuidos mediante gRPC y mTLS más PostgreSQL, o en un entorno aislado con una
licencia sin conexión. Una opción gestionada queda para el futuro.

El motor, los módulos y la consola son AGPL-3.0-only. El SDK y los conectores son Apache-2.0; los
módulos comerciales están aparte.
[Open core y licencias](/es/explanation/open-core-and-licensing/) explica el límite.

## Decisiones de arquitectura

## Regulación

[Evidencias para el EU AI Act](/es/explanation/eu-ai-act-evidence/) describe las evidencias en
tiempo de ejecución para la documentación técnica.
