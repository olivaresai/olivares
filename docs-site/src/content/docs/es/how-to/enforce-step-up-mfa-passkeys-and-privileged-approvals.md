---
title: "Aplicar MFA step-up, passkeys y aprobaciones privilegiadas"
description: "Configura passkeys WebAuthn y TOTP, exige autenticación step-up AAL2/AAL3 para acciones privilegiadas de consola y verifica los registros de aseguramiento en el ledger de auditoría firmado."
---

:::note[Alcance por edición: Community, Engineer, Business y Enterprise]
**Olivares AI Community** incluye cuentas locales con contraseña, passkeys WebAuthn (`AAL3`), aplicaciones autenticadoras TOTP con 10 códigos de recuperación de un solo uso, la política administrativa de step-up (`none`, `totp`, `passkey`), umbrales fijos de aprobación entre dos personas para acciones críticas y reactivación de la parada de emergencia, y el ledger de auditoría firmado con `olivares audit verify` (`GET /v1/audit/verify`). **Olivares AI Engineer** añade archivos de política de herramientas gestionados, guardrails en línea y secretos y límites por persona para agentes. **Olivares AI Business** añade SSO de organización (OIDC y SAML, con tope en `AAL2`), LDAP/AD, tarjetas inteligentes (PIV/CAC), receptor/transmisor CAEP para degradación de aseguramiento, políticas de aprobación personalizadas, break-glass y exportación de auditoría o reenvío SIEM. **Olivares AI Enterprise** (contrato) añade la gestión de múltiples organizaciones y credenciales con alcance mediante intercambio de tokens.
:::

Esta guía muestra cómo registrar passkeys WebAuthn y autenticadores TOTP, configurar el step-up administrativo para acciones privilegiadas de consola y verificar los eventos y denegaciones de aseguramiento en el ledger de auditoría firmado.

## 1. Comprende los niveles de aseguramiento (`AAL1`, `AAL2`, `AAL3`)

Olivares AI rastrea el aseguramiento de la sesión por separado de los permisos RBAC:

| Nivel | Cómo se alcanza | Notas |
|---|---|---|
| `AAL1` | Inicio de sesión con contraseña (y login TOTP) | TOTP añade un segundo factor al `amr` de la sesión mientras permanece en `AAL1` dentro del álgebra AAL; nunca sustituye a `AAL3`. |
| `AAL2` | Aserción SSO federada verificada (OIDC/SAML, Business) | Limitado a `AAL2` según la aserción verificada del proveedor seleccionado y el mapeo del operador. |
| `AAL3` | Autenticación o inicio de sesión con passkey WebAuthn | `POST /v1/auth/webauthn/authenticate` eleva la sesión actual a `AAL3`; `POST /v1/auth/webauthn/sign-in` emite una sesión que conserva el step-up de passkey durante 15 minutos. |

Consulta en cualquier momento la política de step-up y el estado de cumplimiento de tu sesión mediante `GET /v1/auth/whoami` (`admin_step_up` y `step_up_satisfied`).

## 2. Habilita passkeys WebAuthn y TOTP

### Registrar passkeys WebAuthn

Los navegadores solo ejecutan passkeys WebAuthn en un **nombre de host** (nunca en una dirección IP sin formato). Coloca tu servidor detrás de un nombre de host TLS de confianza antes de exigir passkeys; consulta [self-hosting](/es/how-to/self-hosting/).

1. Abre **Settings → Sign-in and security** (o llama a `POST /v1/auth/webauthn/register/options` seguido de `POST /v1/auth/webauthn/register`).
2. Registrar un **primer** passkey requiere una sesión que haya usado un segundo factor o confirmado la contraseña (`POST /v1/auth/confirm-password`); de lo contrario la API responde `403 password_confirmation_required`. Registrar passkeys **adicionales** requiere step-up.
3. Lista o elimina passkeys registrados mediante `GET /v1/auth/webauthn/credentials` y `DELETE /v1/auth/webauthn/credentials/{id}` (requiere step-up).

Si un administrador pierde todos sus passkeys registrados, usa el comando de recuperación local en el servidor:

```bash
olivares admin recover --email admin@example.com --actor "secops@example.com" --reason "recover locked administrator"
```

Esto elimina los passkeys de la persona y cierra sus sesiones para que pueda iniciar sesión y registrar un nuevo passkey.

### Registrar TOTP y exigir política TOTP a administradores

1. Inicia el registro desde **Settings → Sign-in and security** o `POST /v1/auth/totp/enrol` (devuelve el secreto y el código QR una sola vez).
2. Activa el factor con `POST /v1/auth/totp/activate`, que verifica el primer código y muestra **10 códigos de recuperación de un solo uso** una sola vez.
3. Exige a todos los administradores registrar un factor TOTP antes de completar el inicio de sesión con contraseña mediante `PUT /v1/auth/totp/policy` (requiere autoridad de administración del sistema y una sesión `AAL3`). Lee la política actual con `GET /v1/auth/totp/policy`.
4. Eliminar un factor TOTP (`DELETE /v1/auth/totp`) también requiere una sesión `AAL3`.

Para recuperación local de contraseña en el host, usa `olivares admin password` (y `olivares admin passwordless` para listar cuentas activas sin contraseña).

## 3. Exige step-up para acciones privilegiadas de consola

El step-up administrativo se configura en **Settings → Sign-in and security** o mediante `GET /v1/auth/step-up-policy` y `PUT /v1/auth/step-up-policy`:

| Valor de política | Significado |
|---|---|
| `none` | Sin requisito guardado. Mientras no se haya guardado (`default: true`), los cambios de rol, bajas de miembros, invitaciones, cambios de passkey y cambios de esta configuración siguen pidiéndolo a un administrador que tenga un passkey válido para el nombre de host actual (`default_asks: passkey`). |
| `totp` | Las acciones administrativas privilegiadas requieren step-up con TOTP o código de recuperación (`POST /v1/auth/totp/step-up`). |
| `passkey` | Las acciones administrativas privilegiadas requieren step-up con passkey WebAuthn (`AAL3`, `POST /v1/auth/webauthn/authenticate`). |

Dos reglas de seguridad rigen `PUT /v1/auth/step-up-policy`:

- **Bajar o desactivar** la política requiere que la sesión del llamante satisfaga el nivel **actual** (`403 step_up_required` en caso contrario).
- **Subir** la política requiere que la sesión del llamante satisfaga el **nuevo** nivel.
- **Exposición pública y cambios de dirección**: habilitar la exposición pública gestionada requiere que `admin_step_up` sea `totp` o `passkey`, y cambiar la dirección de la consola se rechaza si el step-up por `passkey` está activo y ningún administrador del sistema activo tiene un passkey para el nuevo relying party (`rpId`).

### Acciones privilegiadas protegidas por step-up y `AAL3`

Cuando falta el step-up o ha caducado, el motor rechaza antes de ejecutar el manejador con `403 step_up_required` (repite la ceremonia y reintenta):

- **Licencia y configuración del servidor**: activación de licencia (`POST /v1/console/license/activate`), configuración de SSO (Olivares AI Business), certificados del servidor, selección de módulos y vinculaciones de cuentas del sistema operativo.
- **Secretos y conectores**: operaciones de secretos en bóveda y pruebas de conectividad de conectores con secretos (que requieren step-up `AAL3`).
- **Personas y organización**: invitar personas (`POST /v1/onboard`, `DELETE /v1/invites/{id}`), cambios de rol, restablecer contraseñas (`POST /v1/members/{id}/password`), suspender o reactivar miembros (`POST /v1/members/{id}/suspend`, `reactivate`), eliminar miembros (`DELETE /v1/members/{id}`), y crear o reubicar workspaces/departamentos (departamentos: Olivares AI Business) (`POST /v1/workspaces`, `PUT /v1/workspaces/{id}/parent`).
- **Tokens de API, grupos y concesiones**: emitir o rotar un token de API que puede administrar (`POST /v1/tokens`, `POST /v1/tokens/{id}/rotate`) o intercambiar tu sesión por uno (`POST /v1/auth/token-exchange`); en Olivares AI Business, también dar a un grupo un rol o un miembro (`PUT /v1/groups/{id}/role`, `PUT /v1/groups/{id}/members/{user_id}`), crear una concesión que permite administrar, editar un rol personalizado o un grupo de permisos, compartir una bóveda, crear, modificar o eliminar a una persona por SCIM y publicar, revertir o desactivar una política Cedar. Un token de API ya emitido actúa dentro de su rol.
- **Aprobaciones human-in-the-loop**: las acciones críticas y reactivar la parada de emergencia requieren aprobación de dos personas con separación de funciones aplicada en el servidor (quien abre una solicitud no puede decidirla) y expiración acotada en el tiempo; consulta [gobernar y aprobar](/es/how-to/govern-and-approve/).

### Elevar una sesión para step-up

- **Passkey (`AAL3`)**: solicita opciones a `POST /v1/auth/webauthn/authenticate/options`, completa la aserción WebAuthn y envíala a `POST /v1/auth/webauthn/authenticate`.
- **TOTP**: envía un código actual del autenticador o un código de recuperación sin usar a `POST /v1/auth/totp/step-up`.

## 4. Verifica los registros de aseguramiento en el ledger de auditoría

Cada registro de passkey, eliminación, recuperación, activación de TOTP, cambio de política y rechazo de step-up queda registrado en el ledger de auditoría append-only firmado con Ed25519:

```bash
# Listar eventos recientes de auditoría
olivares audit ls

# Verificar la cadena criptográfica y los checkpoints firmados
olivares audit verify
```

También puedes consultar eventos de auditoría del sistema mediante la API (`GET /v1/audit/system?action=<action>`) para acciones de aseguramiento concretas:

- `auth.webauthn.register`, `auth.webauthn.unregister`, `auth.webauthn.recover`, `auth.webauthn.rename`
- `auth.totp.activate`, `auth.totp.recovery_used`, `auth.totp.reset`, `auth.totp.policy`
- Rechazos de step-up (`403 step_up_required`), registrados como evidencia de denegación con `precondition: step_up_required`.

## Guías relacionadas

- [Endurecer un despliegue](/es/how-to/security-hardening/)
- [Gobernar y aprobar (human-in-the-loop)](/es/how-to/govern-and-approve/)
