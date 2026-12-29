---
title: "Proteger repositorios Git y reglas de ramas frente a agentes de IA"
description: >-
  Impide que agentes de código autónomos hagan force-push, eludan la protección
  de ramas, manipulen workflows de CI o envenenen .git/config y hooks mediante
  git guards, worktrees aislados y publicación Git gobernada de Olivares AI.
---

Para proteger repositorios Git y reglas de ramas frente a agentes de código autónomos, combina cuatro controles aplicados por el motor de Olivares AI: aísla los cambios del agente en worktrees de Git dedicados (`olivares session start --worktree`) con modos de montaje restringidos en el workspace, mantén activo el `gitguard` integrado para impedir el envenenamiento de `.git/config` o hooks de Git, revisa las configuraciones de agentes no confiables del repositorio (`olivares agent workspace project-config`) y enruta todos los pushes remotos, pull requests y merges mediante el módulo `gitpublish`, manteniendo sellados en el servidor los tokens de la forja y rechazando antes del envío force-pushes, escrituras en ramas protegidas, cambios en workflows de CI y fugas de secretos.

## Capacidades por edición para protección de repositorios y ramas

| Capacidad | Community / Server | Engineer | Business |
| --- | --- | --- | --- |
| Modos de montaje de workspace (`rw`, `ro`, `write_no_delete`) y `--subpath` | Incluido | Incluido | Incluido |
| Clasificación de contenido de workspace (`--dlp label`, `--dlp deny`) | No incluido | Incluido | Incluido |
| Worktrees de Git aislados (`--worktree`, `--worktree-from`) y revisión de diff confirmado (`olivares session diff`) | Incluido | Incluido | Incluido |
| Interceptación `gitguard` (lista permitida de `.git/config`, aislamiento de hooks, `olivares git trust`) | Incluido | Incluido | Incluido |
| Revisión de configuración de agentes no confiable del repositorio (`project-config`, `approve-project-config`) | Incluido | Incluido | Incluido |
| Publicación Git gobernada (módulo `gitpublish`: push bajo prefijo, lease compare-and-swap, guardia de rutas CI, escaneo de secretos, PR, merge) | Incluido | Incluido | Incluido |
| Deriva en el mapa de acceso y hallazgos de seguridad en conectores Git | No incluido | Incluido | Incluido |
| Políticas externas Cedar/OPA solo restrictivas sobre acciones de `gitpublish`, niveles personalizados de aprobación y exportación de auditoría a SIEM | No incluido | No incluido | Incluido |

## 1. Aislar cambios de agentes en worktrees y restringir rutas sensibles

Empieza acotando qué puede tocar un agente en disco antes de ejecutar un solo comando.

### Registrar workspaces con modos de montaje de mínimo privilegio

Al registrar la carpeta de un repositorio, restringe el borrado y limita la API de archivos a subrutas no sensibles:

```bash
olivares agent workspace add /srv/projects/app \
  --name app-repo \
  --mode write_no_delete \
  --subpath src \
  --subpath tests \
  --dlp off
```

Los valores `label` y `deny` de `--dlp` activan la clasificación de contenido, que forma parte de Olivares AI Engineer y Olivares AI Business. En Olivares AI Community las carpetas se registran sin ella, con `--dlp off`.

- `--mode write_no_delete` permite a las sesiones crear y modificar archivos, pero rechaza borrados, renombrados y traslados. Usa `--mode ro` para workspaces de solo lectura.
- `--subpath` limita la API de archivos del workspace a las subrutas relativas indicadas (repetible), dejando directorios sensibles fuera de esa superficie.
- `--dlp deny` bloquea lecturas que coincidan con reglas DLP del workspace y audita cada intento.

### Ejecutar sesiones con escritura en worktrees de Git aislados

Lanza siempre las sesiones que modifican archivos con `--worktree` (y opcionalmente `--worktree-from <commit-or-branch>`):

```bash
olivares session start /srv/projects/app "Refactor pagination in src/api" \
  --worktree \
  --worktree-from main \
  --permission edits-and-commands
```

El motor crea un worktree dedicado en una rama nueva sin mover el checkout registrado del workspace ni la rama objetivo. Inspecciona el diff confirmado del worktree desde la CLI o la API antes de publicar:

```bash
olivares session diff <session-ref>
```

## 2. Bloquear `.git/config`, hooks y configuraciones de agentes envenenadas

Como varias sesiones y personas pueden compartir una cuenta de usuario del servidor, la comprobación nativa `safe.directory` de Git no impide que un agente escriba un filtro malicioso en `.git/config`, un alias, un credential helper o un hook que se ejecute la próxima vez que una persona lance `git`.

### Cómo `gitguard` protege cada invocación de Git

En Olivares AI Community y ediciones superiores, todo comando `git` en el terminal de una persona y en las operaciones Git propias del motor pasa por el binario `gitguard` (colocado primero en `PATH` y montado sobre el `git` real y el exec path de Git dentro del mount namespace).

| Categoría | Comportamiento de `gitguard` |
| --- | --- |
| **Permitido sin aceptación** | Claves estándar de formato de repositorio, identidad de commit (`user.name`, `user.email`), seguimiento de ramas, `core.worktree` dentro de la carpeta registrada, entradas exactas de filtro de `git lfs install --local` y remotos con `http`, `https`, `ssh`, `git` o rutas locales simples. |
| **Rechazado hasta aceptación humana** | Filtros personalizados, alias, hooks, helpers de transporte `file://` o `ext::`, URLs/hosts/rutas remotas que empiecen por `-`, reescrituras de URL o archivos de configuración ilegibles. |
| **Bloqueado permanentemente** | Cualquier `.git/config` que incluya otro archivo (`include.path` / `includeIf.*`). Ninguna aceptación puede habilitarlo (`409 git_repository_cannot_be_accepted`). |
| **Fijado a nivel de comando (`GIT_CONFIG_COUNT`)** | `core.pager`, `core.editor`, `core.sshCommand`, `core.fsmonitor`, `credential.helper`, `http.proxy`, `http.extraHeader` y `protocol.ext.allow=never` se fijan a los valores propios de la persona. En carpetas compartidas con escritura, `core.hooksPath` se fija en `/dev/null`. |

Cuando `gitguard` rechaza un repositorio, revisa las claves o hooks señalados y acepta el digest SHA-256 exacto únicamente desde una cuenta humana autenticada:

```bash
olivares git trust /srv/projects/app/.git
# Revocar la aceptación más adelante si es necesario:
olivares git trust /srv/projects/app/.git --undo
```

Los tokens de API, credenciales de sesión, credenciales delegadas e identidades de agente son rechazados con `403 git_trust_person_only`. Cualquier cambio posterior en `.git/config` o los hooks modifica el digest y revoca la confianza de inmediato (`409 git_repository_changed`), registrando `sessions.git_trust.accept` y `sessions.git_trust.undo` en el audit ledger.

### Revisar configuraciones de agentes no confiables del repositorio

Antes de iniciar una sesión, el motor inspecciona configuraciones de agentes incluidas en el repositorio (`settings.json` en la carpeta `.claude`, `.mcp.json`, `.codex/config.toml`, `.gemini/settings.json`, `.cursor/`, `opencode.json`, `.opencode/`) en busca de claves capaces de ejecutar programas o redirigir tráfico. Si se marca alguna clave, el inicio devuelve `409` hasta que una persona revise y apruebe el hash exacto:

```bash
olivares agent workspace project-config <workspace-ref>
olivares agent workspace approve-project-config <workspace-ref> --sha256 <reviewed-hash>
```

La aprobación rechaza identidades de agente y registra `sessions.workspace.approve-project-config` en el audit ledger.

## 3. Evitar force-pushes y saltos de protección de ramas con `gitpublish`

No coloques tokens de push de la forja dentro de sesiones de agentes ni en entornos de runners. Usa el módulo `gitpublish` (incluido en Olivares AI Community y activo por defecto en instalaciones nuevas; actívalo con `olivares modules on gitpublish` si estaba desactivado).

### Sellar la credencial de la forja en el servidor

Vincula un remoto al workspace para que el token quede sellado en el motor y nunca entre en ninguna sesión:

```bash
printf '%s' "$FORGE_PUSH_TOKEN" | olivares agent workspace remote set <workspace-ref> \
  --kind github \
  --remote https://github.com/example-org/app.git \
  --base main \
  --credential-file -
```

Los valores soportados para `--kind` son `github`, `gitlab`, `gitea`, `forgejo` y `git` (solo push).

### Protecciones de ramas e historial aplicadas por `gitpublish` en el servidor

Antes de despachar cualquier escritura remota, `gitpublish` evalúa la autoridad del invocador, las reglas del objetivo y el preflight del host en modo fail-closed:

| Protección | Comportamiento de cumplimiento | Código de rechazo |
| --- | --- | --- |
| **Protección de rama por defecto** | Rechaza pushes dirigidos a la rama por defecto de la forja. | `422 default_branch_refused` |
| **Comprobación de rama protegida** | Consulta a la forja si la rama está protegida; rechaza ramas protegidas y falla cerrado si la consulta falla. | `422 protected_branch_refused` |
| **Confinamiento por prefijo de rama** | Los pushes solo pueden aterrizar bajo el `push_prefix` del objetivo (por ejemplo `olivares/`) y nunca sobre `merge_bases` configuradas. | `422 ref_not_allowed` |
| **Lease anti-force-push** | Exige `--expected-old` coincidente con el SHA actual de la rama (vacío solo reserva una rama ausente), bloqueando reescrituras ciegas del historial. | `409 stale_lease` |
| **Guardia de rutas de workflows CI** | Rechaza pushes o pull requests que modifiquen rutas de CI protegidas (como `.github/workflows/` o `.gitlab-ci.yml`). | `422 workflow_change_refused` |
| **Escaneo de secretos en commits** | Escanea todos los commits que el push enviaría, no solo el último, en busca de credenciales (`secret.credential`), antes de pedir la aprobación de nadie. El rechazo nombra cada archivo y cada commit. Corrige o reescribe ese commit: si quitas la credencial en uno posterior, se queda en el historial. Un commit que el remoto ya tiene, déjalo como está y pon la rama al día con el remoto. | `403 secret_detected` |
| **Fijación de SHA en merge y SoD** | `olivares gitpublish merge` exige `--expected-head` igual al SHA revisado, `gitpublish:merge:admin` con AAL3 y rechaza fusionar un PR que la propia sesión del invocador publicó tras una aprobación. | `409 head_mismatch`, `403 separation_of_duty` |

### Publicar, abrir un pull request y fusionar mediante intents gobernados

```bash
# 1. Publicar un commit y árbol exactos en una rama con prefijo mediante lease compare-and-swap
olivares gitpublish push <target-id> \
  --ref refs/heads/olivares/refactor-pagination \
  --commit <commit-sha> \
  --tree <tree-sha> \
  --expected-old "" \
  --operation-id pub-2026-12-15-01

# 2. Abrir un pull request hacia una base de fusión aprobada
olivares gitpublish pull-request <target-id> \
  --head-ref olivares/refactor-pagination \
  --base main \
  --commit <commit-sha> \
  --title "Refactor pagination in src/api" \
  --draft \
  --operation-id pr-2026-12-15-01

# 3. Tras revisión humana por una segunda persona, fusionar el SHA exacto revisado
olivares gitpublish merge <target-id> \
  --number 42 \
  --expected-head <commit-sha> \
  --method squash \
  --operation-id merge-2026-12-15-01
```

En Olivares AI Business puedes añadir reglas Cedar `forbid` o políticas OPA sobre `publication:push`, `publication:open_pull_request` y `publication:merge`.

## 4. Verificar las protecciones del repositorio y las ramas

1. **Probar el rechazo de `gitguard`:** Añade un `core.fsmonitor` no aceptado o un hook de prueba en un repositorio de prueba dentro de una carpeta registrada y ejecuta `git status` en el terminal. Confirma que `gitguard` rechaza la ejecución y muestra el aviso de `olivares git trust`. Confirma que un token de API no puede llamar a `POST /workspaces/{ref}/git-trust` (`403 git_trust_person_only`).
2. **Probar los controles de rama y lease de `gitpublish`:** Intenta un push a `refs/heads/main` y confirma el rechazo (`422 ref_not_allowed` / `default_branch_refused`). Intenta un push con un `--expected-old` distinto y confirma `409 stale_lease`.
3. **Auditar intents de publicación e integridad del ledger:**

   ```bash
   olivares gitpublish intents ls --target <target-id>
   sudo -u olivares olivares audit verify --data-dir /var/lib/olivares --tenant "$OLIVARES_TENANT"
   ```

## Preguntas frecuentes

### ¿Puede un agente ejecutar `olivares git trust` para aprobar un hook que acaba de escribir?

No. `POST /workspaces/{ref}/git-trust` y `olivares git trust` requieren un usuario humano autenticado. Las identidades de agente, tokens de API, credenciales de sesión y credenciales delegadas se rechazan con `403 git_trust_person_only`.

### ¿Sustituye `gitpublish` a las reglas de protección de ramas en GitHub, GitLab, Gitea o Forgejo?

No. Mantén activas la protección de ramas y las revisiones humanas obligatorias en la forja. `gitpublish` aporta defensa en profundidad desde Olivares AI al confinar los pushes a un prefijo que no es base (`olivares/`), mantener las credenciales fuera del agente, bloquear cambios en workflows de CI y secretos filtrados, y exigir separación de funciones al fusionar.

### ¿Qué sucede si un push remoto agota el tiempo de espera y el resultado es incierto?

`gitpublish` registra por separado las solicitudes, observaciones y acuses de recibo, y nunca reintenta a ciegas un intent incierto. Usa `olivares gitpublish intents get <intent-id>` y `olivares gitpublish intents reconcile <intent-id>` para volver a consultar el host remoto antes de actuar.

### ¿Protege `gitguard` los comandos `git` manuales ejecutados fuera de Olivares AI?

No. `gitguard` protege los comandos `git` ejecutados dentro de terminales, sesiones y operaciones de worktree del motor de Olivares AI. Los comandos `git` ejecutados manualmente en el host fuera de Olivares AI no pasan por `gitguard`.

## Próximos pasos

- [Referencia de publicación Git gobernada](/es/reference/modules/gitpublish/)
- [API de tiempo de ejecución de sesiones (worktrees, configuración de proyecto y git guard)](/es/reference/session-runtime-api/)
- [Receta: aprobaciones human-in-the-loop](/es/how-to/cookbook/hitl-approvals/)
- [Receta: políticas deny-closed (Cedar / OPA)](/es/how-to/cookbook/deny-closed-policies/)
