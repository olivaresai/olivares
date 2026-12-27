---
title: "Configurar passkeys de hardware y aseguramiento step-up"
description: >-
  Configura passkeys de hardware WebAuthn/FIDO2, fija la relying party y los
  proxies de confianza, exige un nivel mínimo de AAL step-up para acciones
  privilegiadas y verifica la recuperación auditada de passkeys en Olivares AI.
---

**Edición:** Las cuentas locales, los passkeys de hardware WebAuthn/FIDO2, TOTP, la política administrativa de step-up (`GET/PUT /v1/auth/step-up-policy`), la recuperación local de passkeys en el host (`olivares admin recover`) y la verificación del registro de auditoría a prueba de manipulación (`olivares audit verify`) están incluidos en **todas las ediciones**: **Olivares AI Community**, **Olivares AI Engineer**, **Olivares AI Business** y **Olivares AI Enterprise**. El inicio de sesión federado OIDC/SAML con mapeo de MFA ascendente a AAL2 y la degradación de aseguramiento de sesión CAEP requieren **Olivares AI Business** o **Olivares AI Enterprise**.

## Por qué exigir passkeys de hardware y step-up

Las contraseñas comprometidas, las cookies de sesión robadas por phishing y los tokens portadores filtrados son la vía más rápida para alterar secretos, políticas de gobernanza, proveedores de identidad o certificados TLS. Olivares AI separa la **observación de solo lectura** de la **aplicación cerrada por denegación (deny-closed)**:

- **La observación es de solo lectura:** Listar passkeys registrados (`GET /v1/auth/webauthn/credentials`) o consultar la política activa (`GET /v1/auth/step-up-policy`) devuelve únicamente metadatos, nunca material de clave privada ni secretos.
- **La aplicación de step-up deniega en cerrado:** Cuando una acción privilegiada evalúa `StepUpSatisfied`, un almacén de políticas ilegible falla en cerrado a `passkey` (AAL3) y responde con HTTP `503 policy_unavailable` en lugar de debilitar la puerta. Los tokens portadores de API (`AAL 0`) nunca satisfacen step-up bajo ninguna política. El aseguramiento `AAL3` expira tras una ventana estricta de 15 minutos (`StepUpTTL`) y se degrada automáticamente a `AAL1`. Del mismo modo, los controles en tiempo de ejecución -el PEP del hook de Claude Code y las llamadas gestionadas a herramientas MCP- deniegan en cerrado si la sesión se revoca o el motor no es accesible.

## Niveles de aseguramiento y políticas de step-up

Olivares AI adopta el vocabulario AAL de NIST SP 800-63B-4 como objetivo de ingeniería (sin declarar conformidad formal NIST/FIPS):

| Nivel | Cómo se establece | Vigencia y límites |
|---|---|---|
| `AAL1` | Inicio de sesión con contraseña o inicio federado sin claims MFA verificados | Aseguramiento base de la sesión; nunca satisface step-up `totp` ni `passkey`. |
| `AAL2` | MFA ascendente OIDC/SAML verificado (`amr: ["mfa"]`, `acr` configurado o SAML `https://refeds.org/profile/mfa`; **Business/Enterprise**) | Satisface la política `totp` cuando `sso` + `mfa` están presentes; nunca satisface `passkey` (AAL3). |
| `AAL3` | Ceremonia WebAuthn/FIDO2 de primera parte con verificación de usuario (`POST /v1/auth/webauthn/authenticate`) o certificado cliente PIV/CAC validado | Ventana estricta de 15 minutos (`StepUpTTL`); al vencer, el aseguramiento efectivo vuelve automáticamente a `AAL1`. |

La política global `admin_step_up` define qué exigen las acciones administrativas más allá del inicio de sesión inicial:

| Valor de política | Requisito para acciones privilegiadas | Protección contra bloqueo |
|---|---|---|
| `none` | Sesión humana activa (`AAL1`+); las rutas que solo aceptan a una persona rechazan los tokens de API con cualquier valor de la política | Mientras nunca se haya guardado una política (`default: true`), `default_asks` sigue solicitando passkey a administradores que ya tengan uno operativo en la dirección actual de la consola. |
| `totp` | Sesión iniciada con TOTP, elevada en el sitio con `POST /v1/auth/totp/step-up`, MFA SSO `AAL2` verificado o `AAL3` reciente | Activar `totp` exige que la sesión actual ya haya demostrado TOTP (si no, `409 totp_sign_in_required`). |
| `passkey` | Step-up reciente `AAL3` con passkey de hardware o PIV dentro de la ventana de 15 minutos (`StepUpTTL`) | Activar `passkey` exige tener un passkey registrado (`409 passkey_not_enrolled`) y una prueba reciente en la dirección actual de la consola (`403 step_up_required`). |

## Paso 1: Fijar la URL de la consola y la relying party WebAuthn

Las ceremonias WebAuthn se vinculan criptográficamente al identificador de relying party (un dominio limpio, nunca una dirección IP) y al origen exacto del navegador (`scheme://host[:port]`).

1. **Declara la URL canónica de la consola** en `/etc/olivares/olivares.env` (o con `--public-url` al iniciar):

   ```bash
   OLIVARES_PUBLIC_URL=https://olivares.example.com
   ```

   Con `OLIVARES_PUBLIC_URL` definida, Olivares AI deriva la relying party (`olivares.example.com`) y el origen (`https://olivares.example.com`). Si la dirección declarada es una IP o un nombre de etiqueta única (distinto de `localhost`), las ceremonias WebAuthn fallan explícitamente con HTTP `503` en lugar de confiar silenciosamente en la cabecera `Host`.

2. **Opcionalmente fija parámetros explícitos de WebAuthn RP** (por ejemplo, para múltiples orígenes o un nombre visible personalizado en el autenticador):

   ```bash
   OLIVARES_WEBAUTHN_RPID=example.com
   OLIVARES_WEBAUTHN_ORIGINS=https://olivares.example.com
   OLIVARES_WEBAUTHN_RP_NAME="Olivares AI"
   ```

   Los valores explícitos se validan de forma estricta al arranque: dominios inválidos, direcciones IP u orígenes vacíos rechazan el inicio en lugar de recurrir a valores por defecto.

3. **Si la consola está detrás de un proxy inverso**, declara los CIDR de confianza para que `X-Forwarded-Host` y `X-Forwarded-Proto` solo se acepten desde tu proxy:

   ```bash
   OLIVARES_LOGIN_TRUSTED_PROXIES=10.0.10.0/24
   ```

   También puedes pasar `--login-trusted-proxies 10.0.10.0/24` al iniciar y reiniciar el servicio tras los cambios:

   ```bash
   sudo systemctl restart olivares
   ```

## Paso 2: Registrar passkeys de hardware primario y de respaldo

Cada administrador debe registrar **al menos dos autenticadores de hardware independientes** (una llave FIDO2 de uso diario y una llave de respaldo custodiada fuera de línea) antes de exigir la política `passkey`.

1. Inicia sesión en la Consola de Olivares AI en `https://olivares.example.com` con una sesión de administrador (no con un token de API).
2. Abre los ajustes de seguridad de tu cuenta y registra tu llave principal. El navegador ejecuta la ceremonia en dos llamadas:
   - `POST /v1/auth/webauthn/register/options`: emite el reto de creación WebAuthn (`{"publicKey": ...}`).
   - `POST /v1/auth/webauthn/register`: verifica la atestación con verificación de usuario, guarda la credencial (`{"credential": ..., "name": "YubiKey Primary"}`) y registra `auth.webauthn.register` en el libro de auditoría.
3. Repite de inmediato el registro con una segunda llave de hardware (`"YubiKey Backup"`).
4. Verifica las credenciales registradas (solo metadatos: `id`, `name`, `created_at` y `backup_eligible`):

   ```bash
   curl -fsS \
     --cookie /path/to/session-cookies.txt \
     "https://olivares.example.com/v1/auth/webauthn/credentials"
   ```

5. Prueba el inicio de sesión descubrible con passkey en una ventana privada (`POST /v1/auth/webauthn/sign-in/options` y `POST /v1/auth/webauthn/sign-in`). Como las opciones no incluyen lista de permitidos, nunca revelan si una cuenta existe.

:::note[Protección del último passkey]
Cuando `admin_step_up` está en `passkey`, `DELETE /v1/auth/webauthn/credentials/{id}` exige step-up activo y rechaza eliminar el **último passkey** del administrador para evitar bloqueos. Registra siempre una llave de reemplazo antes de borrar una llave perdida o rotada.
:::

## Paso 3: Exigir aseguramiento mínimo step-up para acciones privilegiadas

1. **Consulta la política actual de step-up** (requiere autoridad de administración del sistema):

   ```bash
   curl -fsS \
     --cookie /path/to/session-cookies.txt \
     "https://olivares.example.com/v1/auth/step-up-policy"
   ```

2. **Eleva tu sesión activa a `AAL3` en el sitio** completando una aserción WebAuthn (`POST /v1/auth/webauthn/authenticate/options` seguido de `POST /v1/auth/webauthn/authenticate`, que responde `{"ok": true, "aal": 3}` y registra `auth.stepup`).

3. **Establece la política global en `passkey`**:

   ```bash
   curl -fsS -X PUT \
     --cookie /path/to/session-cookies.txt \
     -H "Content-Type: application/json" \
     -d '{"admin_step_up":"passkey"}' \
     "https://olivares.example.com/v1/auth/step-up-policy"
   ```

   El cambio surte efecto de inmediato en el nodo escritor y se propaga en el resto de nodos dentro del TTL de caché de 5 segundos. Reducir o desactivar la política después exige cumplir primero el nivel vigente.

### Superficies privilegiadas protegidas por step-up

| Superficie | Endpoints de ejemplo | Requisito |
|---|---|---|
| Bóveda y secretos sellados | `PUT /v1/console/secrets`, `DELETE /v1/console/secrets` | `AAL3` obligatorio en escrituras |
| Políticas de step-up y TOTP | `PUT /v1/auth/step-up-policy`, `DELETE /v1/auth/totp` | Step-up / `AAL3` obligatorio; auditado como `auth.stepup.policy` |
| Federación / postura SSO | `DELETE /v1/console/sso/require-sso` | Superadmin + step-up |
| Miembros, roles e invitaciones | `POST /v1/memberships`, `DELETE /v1/members/{id}`, `DELETE /v1/invites/{id}` | Step-up administrativo de la persona con sesión iniciada; un token de API actúa dentro de su rol |
| Grupos, concesiones, roles personalizados y políticas Cedar (Olivares AI Business) | `PUT /v1/groups/{id}/role`, `PUT /v1/groups/{id}/members/{user_id}`, `PUT /v1/m/governance/rbac/roles/{name}`, publicar, revertir o desactivar una política Cedar | Step-up administrativo de la persona con sesión iniciada; un token de API actúa dentro de su rol. `POST /v1/m/governance/rbac/grants` lo pide solo cuando la concesión permite administrar |
| Personas y grupos por SCIM (Olivares AI Business) | `POST /v1/scim/v2/Users`, `PUT`, `PATCH` o `DELETE /v1/scim/v2/Users/{id}`, `PUT` o `PATCH /v1/scim/v2/Groups/{id}` | Step-up administrativo de la persona con sesión iniciada; el token de API del proveedor de identidad actúa dentro de su rol |
| Compartir una bóveda (Olivares AI Business) | `PUT /v1/m/governance/vaults/{id}/shares` | Step-up administrativo; los tokens de API se rechazan |
| Tokens de API que pueden administrar (`admin`, `owner` o superadmin) | `POST /v1/tokens`, `POST /v1/tokens/{id}/rotate`, `POST /v1/auth/token-exchange` | Step-up administrativo de la persona con sesión iniciada que obtiene el token |
| Dirección del servidor, TLS y ACME | `PUT /v1/server/address`, `PUT /v1/server/certificate`, `PUT /v1/server/acme` | Administración del sistema + step-up `totp`/`passkey` (`409 address_strands_passkeys` evita dejar passkeys huérfanos) |
| Copias de seguridad DR y autenticadores | `DELETE /v1/console/dr/backups/{id}`, `DELETE /v1/auth/webauthn/credentials/{id}` | Step-up / `AAL3` obligatorio; auditado |

## Paso 4: Verificar la recuperación de cuenta y la pista de auditoría

Si un administrador pierde su único passkey de hardware con `admin_step_up` en `passkey`, recupera la cuenta localmente en el host del motor sin debilitar jamás la política global:

1. **Detén primero el servicio `olivares`.** El almacén tiene un único escritor, en SQLite y en PostgreSQL:

   ```bash
   sudo systemctl stop olivares
   ```

2. **Ejecuta la recuperación local de passkeys** indicando operador y motivo:

   ```bash
   sudo olivares admin recover \
     --email ops@example.com \
     --actor secops-oncall \
     --reason "INC-2026-104: lost primary hardware key" \
     --yes
   ```

   En una única transacción auditada (`auth.webauthn.recover`), este comando elimina todos los passkeys del usuario y revoca todas sus sesiones activas. Deja intactos la política de step-up, otros usuarios, la contraseña y los tokens de API, e imprime los ID de tokens activos para revocar cualquiera sospechoso con `olivares tokens revoke <token-id>`.

3. **Inicia de nuevo el motor.** El administrador inicia sesión con su contraseña, registra un nuevo passkey de hardware y realiza el step-up.

4. **Verifica la pista de auditoría a prueba de manipulación**:

   ```bash
   olivares audit ls --system --limit 25
   olivares audit verify
   ```

   Confirma que `auth.webauthn.register`, `auth.stepup`, `auth.stepup.policy` y (tras un simulacro) `auth.webauthn.recover` constan en el libro del sistema y que `olivares audit verify` valida la cadena sin rupturas.

:::caution[Obtén los tokens de API administrativos desde una sesión elevada]
Un token de API tiene `AAL 0` y nunca satisface un step-up, ya sea `admin_step_up` `none`, `totp` o `passkey`. Lo que puede hacer depende de la ruta:

- **Las rutas que solo aceptan a una persona** rechazan todos los tokens de API con `403 step_up_required`: por ejemplo, el alta de personas y el restablecimiento de contraseñas, la configuración de SSO, los conectores y secretos, la licencia y las actualizaciones, la dirección y el certificado del servidor, y la descarga, restauración y eliminación de copias de seguridad.
- **Las rutas que también puede llamar la automatización** aceptan un token de API dentro del rol con el que se emitió y solo piden el step-up a las personas: por ejemplo, cambiar un rol, quitar a un miembro o cancelar una invitación y, en Olivares AI Business, dar a un grupo un rol o un miembro.

Por eso, en el segundo caso el step-up se pide al obtener el token. Una persona con sesión iniciada que emite o rota un token con el rol `admin` u `owner` o un token de superadmin, o que intercambia su sesión por uno, debe completar antes el step-up administrativo. Los tokens con un rol inferior no lo piden, salvo los de una persona que administra mediante una concesión (Olivares AI Business): un token conserva las concesiones hechas a su titular. Los tokens ya emitidos siguen funcionando. Consúltalos con `olivares tokens ls` y revoca los que ya no necesites con `olivares tokens revoke <token-id>`.
:::

## Resolución de problemas en operación

| Síntoma | Causa | Acción |
|---|---|---|
| Toda ceremonia WebAuthn falla con HTTP `403` detrás de un proxy inverso | El proxy no reenvía `X-Forwarded-Proto: https` o su CIDR falta en `--login-trusted-proxies` / `OLIVARES_LOGIN_TRUSTED_PROXIES` | Revisa `api: webauthn ceremony refused` (`rp_id`, `origins`) en el log del servidor, añade el CIDR del proxy, fija `OLIVARES_PUBLIC_URL` y reinicia `olivares`. |
| WebAuthn devuelve HTTP `503` al registrar o iniciar sesión | La dirección de la consola es una IP o un host de etiqueta única que no puede actuar como relying party | Accede mediante un nombre de dominio DNS y define `OLIVARES_PUBLIC_URL=https://<domain>`. |
| `PUT /v1/auth/step-up-policy` devuelve `409 passkey_not_enrolled` o `403 step_up_required` | La protección antibloqueo exige un passkey registrado y una ceremonia `AAL3` reciente en la dirección actual | Registra un passkey de hardware, completa `POST /v1/auth/webauthn/authenticate` y repite la actualización en menos de 15 minutos. |
| Una escritura privilegiada devuelve `403 step_up_required` tras haber funcionado antes | Expiró la ventana de 15 minutos (`StepUpTTL`) y la sesión bajó a `AAL1`, o se usó un token portador de API | Repite la ceremonia de step-up en el sitio desde una sesión interactiva del navegador (no hace falta iniciar sesión de nuevo). |
| Emitir, rotar o intercambiar un token devuelve `403 step_up_required` | El token podría administrar (`admin`, `owner` o superadmin, o cualquier rol si administras mediante una concesión) y tu sesión no ha completado el step-up administrativo | Completa el step-up y repite la petición, o pide un rol inferior (`scope=write` o `scope=read` en un intercambio). |
| `PUT /v1/server/address` devuelve `409 address_strands_passkeys` | Cambiar el nombre de host invalidaría los passkeys actuales con la política `passkey` activa | Fija `OLIVARES_WEBAUTHN_RPID` a un dominio padre registrable compartido o registra passkeys válidos para el dominio destino antes del cambio. |
| Una ruta de step-up devuelve `503 policy_unavailable` | El motor no pudo leer el almacén de políticas dentro del tiempo límite de 2 segundos y falló en cerrado | Comprueba la salud y latencia del almacenamiento y reintenta al recuperarse; no se modificó ninguna configuración. |

## Páginas relacionadas

- [Endurecimiento de seguridad](/es/how-to/security-hardening/)
- [Acceso remoto a la consola](/es/how-to/remote-console/)
- [Cambiar puerto y certificado TLS](/es/how-to/change-port-and-certificate/)
- [Modelo de seguridad](/es/explanation/security/security-model/)
- [Referencia CLI](/es/reference/cli/)
- [Referencia de configuración](/es/reference/configuration/)
- [Errores de API](/es/reference/api-errors/)
