---
title: "Módulo XX — multi-tenancy y gestión de organizaciones"
description: >-
  De quién son los datos de un servidor, cómo los mantiene separados y qué separa
  a los equipos dentro de una organización, por edición.
---

El módulo XX mantiene los datos de una organización separados de los de otra. Esta separación está en
todas las ediciones. Un servidor tiene una organización; varias organizaciones en un servidor forman
parte de Olivares AI Enterprise.

## La organización

La configuración inicial del servidor crea la organización. Las personas, los espacios de trabajo, las
carpetas, las sesiones, los proveedores y el registro firmado son suyos. En las demás ediciones, el
servidor rechaza una segunda organización y nombra Olivares AI Enterprise.

## Los equipos dentro de la organización

| Para separar | Usa | Desde |
|---|---|---|
| Lo que puede hacer una persona | Los roles incluidos: Lector, Desarrollador, Administrador y Propietario | Olivares AI Community |
| Los archivos de cada proyecto | Espacios de trabajo y carpetas, que comparten las personas del servidor | Olivares AI Community |
| Una carpeta para una persona | Una carpeta concedida a esa persona, para leer o para trabajar | Olivares AI Engineer |
| Una persona que solo necesita sus carpetas | El rol Miembro: sesiones y el explorador de archivos en las carpetas que se le dan, sin terminal, sin Git y sin datos de toda la organización | Olivares AI Business |
| Un equipo o un departamento | Grupos y departamentos: miembros, administradores propios, un límite de permisos y las carpetas y los proveedores que se les conceden | Olivares AI Business |

[Identidad, permisos y gobernanza](/es/reference/modules/vi-governance/) describe los roles y los
permisos.

## Cómo se mantienen separados los datos

Cada registro lleva el identificador de su organización, `tenant_id`. El servidor averigua la
organización por la cuenta o el token de la petición, y una cuenta solo llega a las organizaciones a
las que pertenece. La base de datos lo comprueba otra vez:

- **PostgreSQL** tiene seguridad a nivel de fila en cada tabla con `tenant_id`, también para el
  propietario de la tabla. Una consulta sin organización falla; no devuelve un resultado vacío.
- **SQLite** no tiene seguridad a nivel de fila. El servidor añade la organización a cada consulta, y
  un disparador detiene una escritura para otra organización.

Cada vez que arranca, el servidor comprueba que todas esas tablas tienen su protección. Si falta en
alguna, el servidor no arranca.

## Límites

- **Un solo rol de base de datos en PostgreSQL.** Si un rol lo hace todo, es el propietario de las
  tablas y puede quitarles la protección. `olivares db init --owner-role` hace propietario a un segundo
  rol. Los pasos están en la
  [guía de PostgreSQL](/es/how-to/configure-postgresql-connection-pooling-and-major-version-upgrades/).
- **El archivo en SQLite.** Quien puede leer el archivo de la base de datos puede leerlo entero.
  Protege el directorio de datos con los permisos del sistema y un disco cifrado.
