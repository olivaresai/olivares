---
title: "Receta: el kill switch del estate (y cómo ensayarlo)"
description: >-
  Detén todos los agentes, o uno solo, con un clic. Para volver a arrancar necesitas a otros dos
  administradores y una revisión. Practícalo antes de necesitarlo.
sidebar:
  order: 5
---

Un administrador puede detener todos los agentes de IA del servidor, solo y sin una aprobación. Para
volver a arrancar, otros dos administradores deben aprobarlo y después una persona revisa lo que ha
pasado. Todas las ediciones incluyen el kill switch.

<img class="light:sl-hidden" src="/console/killswitch-dark.png" alt="La página Kill switch: los botones para detener un agente o todos los agentes, qué hace una parada y las sesiones en curso." />
<img class="dark:sl-hidden" src="/console/killswitch-light.png" alt="La página Kill switch: los botones para detener un agente o todos los agentes, qué hace una parada y las sesiones en curso." />

:::caution[Necesitas tres cuentas de administrador]
Quien pide volver a arrancar no puede aprobarlo, y no hay otra forma de hacerlo. Con menos cuentas,
detén la sesión en su lugar (`olivares session stop <nombre>`) o crea antes las cuentas. También
puedes crearlas después de una parada:

```sh
olivares users create --email '<correo>' --password-file '<archivo>' --member-of '<id-de-la-organización>' --role admin
```
:::

## Qué hace una parada

- Las sesiones abiertas terminan. Sus carpetas quedan como están.
- El servidor rechaza todas las acciones de los agentes: llamadas a herramientas, llamadas MCP,
  programaciones, voz, llamadas a modelos, despliegues y entrega de eventos.
- Se cancelan las solicitudes de aprobación de las sesiones y de las acciones de los agentes. Una
  solicitud que hizo una persona fuera de una sesión se mantiene.
- El registro firmado guarda quién detuvo los agentes, cuándo y por qué.

La consola sigue funcionando. Una parada abarca todos los agentes o un solo agente. Olivares AI Business
también puede detener las sesiones de una persona, un grupo, un proveedor o un nodo.

El servidor también termina las sesiones abiertas cuando no puede leer si hay una parada activa, por
ejemplo mientras PostgreSQL no responde. Cuando puede leerlo de nuevo y ninguna parada las abarca, las
sesiones continúan solas, como después de reiniciar el servidor.

## Detener

1. Mientras una sesión trabaja, la barra inferior de la consola muestra **Detener todo**. La página
   **Seguridad > Kill switch** siempre tiene **Parar todos los agentes** y **Detener un agente…**.
2. Escribe el motivo si tienes tiempo y confirma.

Un script puede detener los agentes con un token que tenga el rol `admin`. En este ejemplo,
`olivares-ca.crt` es [la autoridad de certificación de tu servidor](/es/how-to/install-on-your-network/#3-confía-en-la-autoridad-del-servidor-desde-la-segunda-máquina)
y el archivo `admin.header` contiene la línea `Authorization: Bearer <token>`:

```sh
curl --cacert olivares-ca.crt -H @admin.header -H 'Content-Type: application/json' \
  -d '{"scope_kind":"estate","reason":"Un agente borra archivos"}' \
  https://<nombre>:8443/v1/m/governance/killswitch
```

Para un solo agente, envía `"scope_kind":"agent"` y el ID del agente en `"scope_ref"`. La API exige un
motivo. Responde `409` si la misma parada ya está activa. Para ver qué está detenido, ejecuta
`olivares governance killswitch state`.

## Volver a arrancar

1. En **Seguridad > Kill switch**, busca la parada en **Historial**, selecciona **Reactivar** y después
   **Solicitar reactivación**.
2. Otros dos administradores aprueban la solicitud en **Reglas > Aprobaciones**.
3. Selecciona **Comprobar estado**. Los agentes pueden volver a trabajar. Una sesión que terminó sigue
   terminada hasta que alguien la reanude.
4. Una persona que no haya detenido, pedido ni completado esto selecciona **Revisar** y escribe lo que
   pasó. Puede hacerlo uno de los dos que aprobaron. Hasta entonces puedes volver a detener, pero no
   volver a arrancar.

**Descargar paquete de evidencias** guarda el incidente en un archivo: la parada, las solicitudes
canceladas, las dos aprobaciones y lo que anotó el registro.

## Practícalo

Hazlo en un día tranquilo, por ejemplo una vez por trimestre:

1. Detén un agente que no haga nada importante. Comprueba que su siguiente llamada a una herramienta se
   rechaza.
2. Vuelve a arrancarlo con otros dos administradores y escribe la revisión.
3. Guarda el paquete de evidencias. Después ejecuta `olivares audit verify` para comprobar que el
   registro está intacto.
