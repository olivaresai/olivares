---
title: "Ingesta en vivo"
description: >-
  La parte del servidor que pasa datos sobre las sesiones en marcha a otros módulos. Nunca pasa el
  contenido de un prompt, de una respuesta o de un archivo.
---

**Edición:** todas las ediciones, desde Olivares AI Community.

La ingesta en vivo pasa datos sobre las sesiones en marcha a otros módulos. No tiene página ni API
propias, y las sesiones no la necesitan. Un administrador la activa o desactiva en
**Ajustes > Módulos**.

| Qué pasa | Quién lo usa | Cuándo |
|---|---|---|
| Los nombres de lo que usa una sesión: la ruta de un archivo, una dirección web sin su consulta, el nombre de un programa, una herramienta MCP | Los guardrails de Olivares AI Engineer, que buscan secretos y datos personales en esos nombres | Solo cuando lo activas |
| El coste de las llamadas a modelos que hace el propio servidor | Las cifras de coste de la consola | Siempre |

Solo pasa nombres y números. El contenido de los prompts, las respuestas, los archivos y los comandos se
queda donde está.

## Buscar secretos en los nombres

Con Olivares AI Engineer instalado desde un paquete, define la variable en el servidor y reinícialo:

```bash
echo 'OLIVARES_LIVEINGEST_INSPECT_OBSERVED_REFS=1' | sudo tee -a /etc/olivares/olivares.env
sudo systemctl restart olivares
```

Los guardrails pueden entonces encontrar un secreto en la ruta de un archivo. No encuentran un secreto
dentro de un archivo, de un prompt o de una respuesta, porque la ingesta en vivo no pasa ese contenido.

## Relacionado

- [Todos los módulos](/es/reference/modules/overview/)
- [Variables de entorno](/es/reference/configuration/)
