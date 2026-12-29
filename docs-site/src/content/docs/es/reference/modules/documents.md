---
title: Documentos
description: Conversión local a Markdown con MarkItDown; conserva los originales, con OCR local opcional.
---

**Edición:** todas las ediciones, desde Olivares AI Community.

Conversión local a Markdown con MarkItDown; conserva los originales, con OCR local opcional.

Microsoft MarkItDown convierte localmente documentos PDF, DOCX, PPTX, XLSX, HTML, CSV, JSON, XML, EPUB y ZIP. Adjunta uno en el compositor de la sesión, súbelo a Mis archivos o menciona un documento en la carpeta de la sesión con `@ruta` (`@"ruta con espacios.pdf"` si contiene espacios). El agente recibe Markdown como contenido documental no confiable. Los adjuntos de imagen conservan su entrega nativa como imagen mientras el OCR está desactivado.

La conversión preserva el original y crea un archivo Markdown complementario a su lado; las subidas y menciones en sesión usan un nombre único para no sobrescribir archivos anteriores. El módulo Documentos viene habilitado en instalaciones nuevas y puede desactivarse en Configuración > Módulos. Si el módulo está desactivado o falta el conversor, se rechazan las subidas explícitas y las conversiones por CLI. Los adjuntos convertidos con anterioridad siguen disponibles.

Solo las menciones de documentos binarios (PDF, DOCX, PPTX, XLSX, EPUB y ZIP) se expanden automáticamente. Los formatos de texto como JSON permanecen como texto plano. Si una mención no puede abrirse, convertirse o guardarse de forma segura con su archivo Markdown complementario, el mensaje se envía tal cual sin expandirla. Las menciones nunca se expanden de forma recursiva dentro del contenido convertido.

En el host del motor, `olivares files convert report.pdf` crea `report.pdf.md` e imprime su ruta. `--json` imprime `{"path":"..."}`. Nunca reemplaza un archivo complementario existente. Los códigos de salida son 0 en caso de éxito, 1 si falla la conversión y 2 si los argumentos no son válidos.

El conversor empaquetado no tiene acceso a la red, complementos ni credenciales de proveedores. El motor le pasa únicamente los bytes acotados del documento por stdin, nunca una carpeta del usuario. Se requieren Linux Landlock ABI 3 o posterior y el filtro de llamadas al sistema sin red. Donde SELinux está en modo enforcing, y en Debian y Ubuntu con AppArmor, el conversor se ejecuta además en un dominio o con un perfil propio (`olivares_documents_t`, `olivares-documents`); `olivares doctor` lo indica en `document-converter-confinement`, y las reglas de AppArmor propias van en `/etc/apparmor.d/local/olivares-documents`. La conversión tiene un techo de 64 MiB de entrada y salida. El proceso conversor cuenta con un límite de 30 segundos de reloj, 25 segundos de CPU y 768 MiB de espacio de direcciones. Con OCR configurado, cada página enviada al endpoint de OCR dispone de 60 segundos (5 para conectar) y la conversión completa, incluido el OCR, finaliza a los 120 segundos. El compositor permite adjuntar documentos de hasta 64 MiB; las imágenes mantienen el límite de 3,75 MiB de las herramientas. La falta de dependencias de formato, los fallos de confinamiento y los resultados vacíos en formatos no escaneados producen error.

Las imágenes ISO de Server y de contenedor incluyen el cierre de dependencias de Python fijado por hash desde `modules/documents/requirements.txt`; no se instalan paquetes de Python durante la conversión. MarkItDown tiene licencia MIT; las licencias de las dependencias viajan con los metadatos de distribución instalados.

## Scanned pages and OCR

El OCR es opcional y está desactivado por defecto. Habilita Scanned documents (OCR) en Configuración > Módulos después de que un administrador defina `document_ocr` en el archivo JSON existente `OLIVARES_SOURCES_CONFIG` del motor. Desactivar el OCR restablece la conversión con MarkItDown e impide las solicitudes de OCR. El módulo Documentos sigue siendo la única vía de conversión y puede deshabilitarse en Configuración > Módulos. Por ejemplo, incorpora este campo en dicho archivo usando el digest del modelo ya aprovisionado:

```json
{
  "document_ocr": {
    "endpoint": "http://127.0.0.1:10000/v1",
    "model": "Unlimited-OCR-2@sha256:<64 lowercase hex digits>"
  }
}
```

Aprovisiona Unlimited-OCR 2 mediante la vía de aprovisionamiento de modelos del despliegue antes de activar este ajuste. Verifica y fija los pesos por SHA-256 y sirve esa instantánea inmutable mediante SGLang con el `--served-model-name` calificado por digest correspondiente. La conversión nunca instala paquetes ni descarga pesos, tampoco al iniciar una sesión. El endpoint está controlado por el administrador; el alias servido declara la instantánea fijada de ese despliegue, no constituye una atestación remota de sus pesos. El código y los pesos del modelo tienen licencia MIT. Sigue las [instrucciones de despliegue del proyecto original](https://github.com/baidu/Unlimited-OCR) para el wheel de SGLang y la configuración de GPU requeridos. La inferencia en CPU es solo para pruebas de una página.

Solo se envían a OCR las páginas sin texto. El proceso auxiliar sin red detecta las capas de texto de los PDF y renderiza esas páginas con las dependencias de PDF ya empaquetadas. Las imágenes se decodifican y redimensionan en el mismo proceso confinado. Con OCR activado, los archivos complementarios de PDF conservan los números de página y las páginas con texto. Sin endpoint, los PDF usan la salida y los límites originales de MarkItDown; un PDF sin texto extraído falla con el error explícito `this page has no text layer; OCR is off (Settings > Modules)` y no realiza ninguna solicitud de red. La entrega nativa de imágenes adjuntas se mantiene hasta que el OCR esté configurado y el módulo Documentos esté en ejecución; con OCR configurado, el agente recibe el archivo Markdown complementario de la imagen.

El endpoint debe usar una dirección de loopback, `localhost` o una IP literal asignada a este host del motor. Los endpoints remotos de OCR se rechazan. Los proxies y las redirecciones están deshabilitados. Se rechazan credenciales en la URL, cadenas de consulta y fragmentos. Los fallos del endpoint, las respuestas vacías y las salidas que superen el tamaño máximo rechazan la conversión con un error explícito. La entrada y la salida siguen acotadas a 64 MiB; las imágenes renderizadas se limitan a 2048 píxeles en su lado más largo.

Las conversiones locales por CLI usan la misma vía: `olivares files convert scan.pdf --ocr-endpoint http://127.0.0.1:10000/v1 --ocr-model Unlimited-OCR-2@sha256:<digest>`. El endpoint debe ser local; la opción del modelo declara la instantánea aprovisionada y no verifica los pesos servidos. Sin opciones, el OCR permanece desactivado. Los originales se conservan en ambos modos.
