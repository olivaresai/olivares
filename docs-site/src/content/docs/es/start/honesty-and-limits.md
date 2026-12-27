---
title: Límites
description: >-
  Qué no hace Olivares AI hoy: la IA que necesita, los servidores en los que funciona, sus límites de
  tamaño, lo que no está terminado y los certificados que no tiene.
---

Esta página dice qué no hace Olivares AI.
La versión actual es **<!-- release -->1.0.6<!-- /release -->**.

## La IA

- **Olivares AI no tiene un modelo de IA propio.** Tú pones una cuenta o una clave para cada
  herramienta, o ejecutas un modelo local.
- **Claude, Gemini, GPT y Grok funcionan en los servidores de sus fabricantes.** Lo que les preguntas
  sale de tu servidor. Solo un modelo que ejecutas tú, por ejemplo con Ollama o vLLM, lo deja todo en
  tus máquinas y funciona sin acceso a internet.
- **Cada persona usa su propia cuenta o su propia clave.** Para que varias personas usen una misma
  clave, añádela como clave de la organización con Olivares AI Engineer.
- **Grok Build, Cursor CLI, GitHub Copilot y Muse Code no usan las claves que guardas.** Funcionan con
  su propio inicio de sesión. [Herramientas compatibles](/es/reference/supported-tools/) muestra lo que
  puede hacer cada una.
- **Olivares AI no entrena ni ajusta modelos.**

## El servidor

- **Las sesiones necesitan Linux.** En Windows, usa WSL 2 o Docker Desktop. En macOS, usa Docker
  Desktop: un servidor que se ejecuta directamente en macOS no inicia ninguna sesión y responde
  HTTP 502.
- **Una sesión que Linux no puede confinar no se inicia.** `olivares doctor` dice qué necesita el
  servidor.
- **Olivares AI no es un cortafuegos.** Tu router, tu cortafuegos y tu DNS deciden a qué llega una
  sesión en tu red.
- **Una instalación es un servidor.** Un servidor de reserva, los colectores remotos y Kubernetes están
  en Olivares AI Business.
- **No hay versión alojada.** El servidor lo ejecutas tú.
- **El servidor no se actualiza solo.** El gestor de paquetes de tu sistema puede
  [actualizarlo por ti](/es/how-to/install-from-packages/#actualizaciones-automáticas).
- **Una versión anterior no abre una base de datos que cambió una versión más nueva.** Haz una
  [copia de seguridad](/es/how-to/backup-and-restore/) antes de cada actualización.

## Tamaños

| Qué | Límite |
|---|---|
| Personas | Ninguno, en ninguna edición |
| Sesiones a la vez | Ninguno por defecto. `OLIVARES_SESSION_MAX_PER_USER` pone uno por persona |
| Memoria de una sesión | La mitad de la memoria del servidor por defecto, donde el servidor puede aplicarlo. `OLIVARES_SESSION_MEMORY_MAX` lo cambia |
| Imagen en un mensaje | 3.75 MiB cada una, hasta 100 en un mensaje |
| Documento en un mensaje | 64 MiB |
| Archivo que abres en la consola o subes a una carpeta | 5 MiB por defecto. `olivares agent workspace add --max-read` pone otro límite a una carpeta |

## Sin terminar

- **La mayoría de las rutas de módulos de la API son beta.** Las {{core-paths}} rutas de la
  [API estable](/reference/api/) no se rompen dentro de 1.x. Las [rutas beta](/reference/api-beta/)
  pueden cambiar en cualquier versión.
- **Las bibliotecas de cliente no están en npm, PyPI ni Maven Central.**
  [Tómalas del repositorio](/es/how-to/use-the-client-sdks/).
- **El mapa de acceso (Olivares AI Engineer) no adivina.** Algunos almacenes, como Redis, SQLite y D1,
  no registran quién leyó o escribió: ahí el mapa dice `unknown`. Cuando varios agentes comparten una
  cuenta, dice `approximate`.
- **Deploy (Olivares AI Business) no cambia nada hasta que conectas un ejecutor.** Antes de eso,
  planifica cada cambio y pide aprobación.
- **Splunk (Olivares AI Business) recibe el registro por HEC o por un Universal Forwarder.** No hay
  salida nativa de Splunk a Splunk.

## Certificados y soporte

- **No hay informe SOC 2, ni certificado ISO 27001, ni prueba de penetración de un tercero.**
  [Confianza y compras](/es/explanation/security/trust-and-procurement/) dice qué puedes comprobar tú.
- **Olivares AI Community no tiene servicio de soporte.** Pregunta en
  [GitHub Discussions](https://github.com/olivaresai/olivares/discussions). Olivares AI Business incluye
  soporte por correo.

Si un comando no hace lo que dice esta documentación,
[abre una incidencia](https://github.com/olivaresai/olivares/issues). Si es un problema de seguridad,
escribe a **security@olivares.ai**.
