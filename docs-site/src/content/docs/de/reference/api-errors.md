---
title: "API-Fehler: die Fehlerhülle und jeder Fehlercode"
description: >-
  Die REST-Fehlerhülle, ihre optionale Abhilfe und jeder Fehlercode, den die Engine von
  Olivares AI zurückgibt, erzeugt aus der eigenen Fehlercode-Tabelle der Engine.
---

Ein REST-Fehler antwortet mit dem Schema `Error` aus `/openapi.json`:

```json
{"error":{"code":"business_required","message":"Session recording requires Olivares AI Business.","remedy":"Available in Olivares AI Business: https://olivares.ai/pricing"}}
```

- `code` ist stabil: Klassifizieren Sie einen Fehler anhand von HTTP-Status und `code`.
- `message` ist für Menschen geschrieben.
- `remedy` ist optional. Wenn ein Mensch auf den Fehler reagieren kann, nennt es den einen
  nächsten Schritt. Es ist ein fester Text, der allein durch den Code bestimmt wird, und
  wiederholt daher nie, was der Fehler mitgebracht hat. Ein Code, dem nichts hinzuzufügen ist,
  lässt es weg. Zwei Codes unterscheiden Fälle an ihrem Hinweis. `role_ceiling` beantwortet
  eine Rolle über der eigenen mit dem Hinweis aus der Tabelle, und eine Handlung an einer Person,
  deren Rolle über der eigenen liegt (eine niedrigere Rolle, ihre Entfernung, ihr Passwort, ihre
  Anmeldungen, ein neuer Link ihrer Einladung), mit `remedy_key` `role_ceiling_person_above`.
  Eine Handlung an einer Gruppe, die eine Rolle über der eigenen vergibt (eine Person
  herausnehmen, ihre Rolle ändern oder entfernen, sie löschen), trägt `remedy_key`
  `role_ceiling_group_above`. Gibt die Verzeichnissynchronisierung von Olivares AI Business
  einer Person ihre Rolle, braucht ein neues Passwort oder ein Link zu ihrem Konto einen
  Eigentümer der Organisation: Alle anderen Administratoren erhalten `remedy_key`
  `role_ceiling_directory`. `forbidden`, in der Tabelle ohne
  Hinweis, trägt einen, wenn der Reverse-Proxy vor dem Server eine Anfrage der Konsole aufgehalten
  hat: `remedy_key` `proxy_not_trusted`, wenn der Server diesem Proxy nicht vertraut, und
  `proxy_address_missing`, wenn der Proxy die im Browser geöffnete Adresse nicht weitergibt. Das
  Protokoll des Servers nennt die Adresse des Proxys, die Antwort nicht.
- `edition` steht in einer Editionsverweigerung (`edition_required`, `business_required` und die
  anderen Codes, die einen Menschen zu einer Edition schicken): die Edition, die das Verweigerte
  enthält, `engineer`, `business` oder `enterprise`. Bei `edition_required` ist `capability` der
  stabile Schlüssel der verweigerten Fähigkeit.
- `addon_requires_license` enthält ebenfalls `edition`, die Edition, die das Add-on enthält, und
  `capability`, das Add-on (weggelassen, wenn die Verweigerung keines nennt).

Die `olivares`-CLI gibt die Abhilfe als zweite Zeile eines Fehlers aus. SCIM und OAuth behalten
ihre eigenen Fehlerformate des Protokolls.

## Fehlercodes

Jeder Code, den die Handler der Engine zurückgeben, mit seiner Abhilfe. Die Tabelle wird aus der
Fehlercode-Tabelle der Engine erzeugt, und ein Test schlägt fehl, wenn ein Handler einen Code
zurückgibt, der nicht darin steht. Die Abhilfetexte sind die festen englischen Texte der Engine und
werden hier nicht übersetzt.

<!-- BEGIN GENERATED olivares-api-error-codes: regenerate with `OLIVARES_UPDATE_GOLDEN=1 go test ./core/api -run '^TestErrorCodeDocsMatchTheTable$'`; do not edit by hand -->

| Code | Remedy |
| --- | --- |
| `account_has_own_credentials` | This organization does not hold this person's account: they keep their own sign-in and change its password themselves. To add them, invite them instead. |
| `account_login_refused` |  |
| `accounts_at_limit` |  |
| `acme_legacy_token_absent` |  |
| `activation_invalid_request` | Correct what the message names, then send the request again. |
| `activation_not_recorded` |  |
| `activation_restart_unavailable` |  |
| `activation_unavailable` |  |
| `active_content_unapproved` |  |
| `addon_requires_license` | Available in Olivares AI Business: https://olivares.ai/pricing |
| `address_set_by_deployment` |  |
| `address_strands_passkeys` |  |
| `already_member` | To give the member a new password, reset it: People › the member › Reset password, or olivares users reset-password. |
| `already_running` |  |
| `approval_denied` |  |
| `approval_required` |  |
| `approval_unavailable` |  |
| `approvers_unavailable` |  |
| `ask_dlp_denied` |  |
| `ask_model_changed` |  |
| `ask_off` |  |
| `audit_export_unavailable` | Available in Olivares AI Business: https://olivares.ai/pricing |
| `audit_failed` |  |
| `audit_filter_unavailable` |  |
| `audit_spool_full` |  |
| `auth_busy` | Wait a moment, then try again. |
| `authority_expired` |  |
| `authority_unavailable` |  |
| `bad_request` | Correct what the message names, then send the request again. |
| `base_not_allowed` |  |
| `binding_not_approved` |  |
| `bom_validation_failed` |  |
| `business_required` | Available in Olivares AI Business: https://olivares.ai/pricing |
| `ca_already_limited` |  |
| `ca_replace_unavailable` |  |
| `caep_requires_business` | Available in Olivares AI Business: https://olivares.ai/pricing |
| `callback_failed` |  |
| `callback_not_ready` |  |
| `cannot_change_own_role` | Ask another administrator to change it. |
| `cannot_remove_self` | Ask another administrator to remove your account. |
| `cannot_reset_own_password` | Change your own password from the Account menu (Change password), with the one you have now. |
| `certificate_address_required` | Save the server address in Settings › Server address first. |
| `certificate_chain_incomplete` |  |
| `certificate_expired` |  |
| `certificate_invalid` |  |
| `certificate_key_mismatch` |  |
| `certificate_key_too_weak` |  |
| `certificate_name_mismatch` |  |
| `certificate_set_by_deployment` |  |
| `certificate_unreadable` |  |
| `checkpoint_delayed` |  |
| `checkpoint_failed` |  |
| `checkpoint_files_gone` |  |
| `checkpoint_key_unavailable` |  |
| `checkpoint_not_found` |  |
| `commit_outcome_unknown` |  |
| `commit_refused` |  |
| `compliance_views_unavailable` |  |
| `confirmation_required` |  |
| `conflict` |  |
| `connector_onboarding_unavailable` |  |
| `connector_test_failed` |  |
| `connector_unavailable` | Available in Olivares AI Business: https://olivares.ai/pricing |
| `container_image_missing` |  |
| `content_mismatch` | Correct what the message names, then publish again. When it is a branch on the Git host, fetch and merge that branch in the session's folder, or choose another branch or publication target. |
| `conversation_not_found` |  |
| `conversation_owner_unknown` | Ask an administrator of the server to copy the conversation's transcript file from the shared account's home into the home of your own account of the tool, then import it from your own account. |
| `coordination_unavailable` |  |
| `cross_tenant_admin_pool_not_configured` |  |
| `custom_endpoint_forbidden` |  |
| `departments_unavailable` | Available in Olivares AI Business: https://olivares.ai/pricing |
| `diff_too_large` |  |
| `diff_unreadable` |  |
| `dispatch_deadline_passed` |  |
| `domain_claimed` | Choose the one identity provider or directory that signs people in with this domain; the message names the one that holds it now. |
| `domain_claimed_elsewhere` |  |
| `dr_unavailable` |  |
| `edition_in_force` |  |
| `edition_required` | Add a license in Settings > Edition, or see https://olivares.ai/pricing |
| `entity_authorization_unavailable` |  |
| `exposure_requires_step_up` | Confirm with a passkey or security key, or with your authenticator code when the message asks for it. Enroll either under Settings › Sign-in. |
| `exposure_unavailable` |  |
| `field_not_accepted` |  |
| `folder_mismatch` |  |
| `folder_not_writable` |  |
| `folder_read_only` |  |
| `folder_selinux_denied` |  |
| `folder_target` | Change the folder's remote instead: its publication target follows it. |
| `forbidden` |  |
| `frames_released` |  |
| `git_file_hard_linked` | On the server, outside Olivares AI, give each file the message names a copy of its own (cp -p FILE FILE.copy && mv FILE.copy FILE), then start the session again. |
| `git_host_diff_unavailable` |  |
| `git_host_forbidden` |  |
| `git_repository_cannot_be_accepted` | Copy what the included file holds into the repository's own configuration, remove the include, and read the repository again. |
| `git_repository_changed` | Read the repository again, check what it now holds, and accept that. |
| `git_repository_not_found` |  |
| `git_trust_person_only` | Sign in to the console or the CLI as yourself and accept the repository there. |
| `global_idp_must_be_default` | Use the alias "default" for the deployment-wide identity provider. |
| `group_cycle` | Choose a parent group that is not inside this group. |
| `group_origin_adopted` |  |
| `group_origin_read_only` |  |
| `head_mismatch` |  |
| `head_unreadable` |  |
| `host_account_name_invalid` | Choose another account name: lowercase letters, digits, _ and -, not a system account. |
| `host_admin_busy` | Wait for the request in progress to finish, then reload the page. |
| `host_admin_closed` | Sign in to Cockpit or SSH with the host account already created. |
| `host_admin_exists` | Sign in to Cockpit or SSH with the host's existing administrator account. |
| `host_admin_failed` | Read `journalctl -u olivares-host-admin` on the machine's console. |
| `host_admin_unavailable` |  |
| `host_credential_refused` |  |
| `host_metrics_unavailable` |  |
| `host_password_weak` | Choose a password of at least 12 characters that is not the account name. |
| `host_rate_limited` | Wait for the Git host's rate limit to reset, then try again. |
| `host_unavailable` |  |
| `hunk_changed` |  |
| `idempotency_key_reused` |  |
| `identity_mismatch` |  |
| `import_limit` |  |
| `install_busy` |  |
| `integrity_violation` |  |
| `intent_settled` |  |
| `internal` |  |
| `interrupt_failed` | Press Stop again. If the turn is still running, wait a moment, reload the session and stop it there. |
| `interrupt_incomplete` | Wait a moment and reload the session: the Stop may still finish. If the turn is still running, press Stop again. |
| `invalid_email` | Use a full email address, such as name@example.com. |
| `invalid_pull_request_url` |  |
| `invalid_request` | Correct what the message names, then send the request again. |
| `invalid_skill` |  |
| `invite_delivery_unavailable` |  |
| `invite_invalid` | Ask for a new invitation. |
| `isolation_unsupported` |  |
| `journal_full` |  |
| `last_owner` | Make another member an owner first. |
| `last_superadmin` | Enable another superadmin account first. |
| `last_webauthn_credential` |  |
| `launcher_mismatch` |  |
| `legal_hold` |  |
| `legal_hold_unavailable` |  |
| `license_downgrade_requires_acknowledge` |  |
| `license_invalid` | Check the file with `olivares license verify --file <file>`, then send the whole file again. |
| `license_managed_externally` | Change the license where the engine starts (--license, OLIVARES_LICENSE_PATH or OLIVARES_LICENSE), or remove that setting. |
| `license_not_activated` | Activate the license on this server with olivares license connect start. |
| `license_not_renewed` | Connect this server to the license service; it renews the license at once. |
| `license_renewal_refused` | Run olivares license status for the reason the license service gave, then fix it in your customer portal. |
| `license_unavailable` |  |
| `link_not_allowed` |  |
| `locked_out` | Wait 15 minutes, then try again. |
| `log_broker_unavailable` |  |
| `login_enforcement_unavailable` |  |
| `mcp_gateway_file_owned` |  |
| `mcp_gateway_invalid` | Correct what the message names, then send the request again. |
| `mcp_gateway_name_taken` |  |
| `mcp_gateway_unavailable` |  |
| `method_not_allowed` |  |
| `module_error` |  |
| `module_not_enabled` |  |
| `modules_not_recorded` |  |
| `modules_restart_unavailable` |  |
| `modules_unavailable` |  |
| `multi_idp_requires_enterprise` | Available in Olivares AI Business: https://olivares.ai/pricing |
| `network_allowlist_excludes_caller` |  |
| `network_not_allowed` |  |
| `no_branch` |  |
| `no_commit` |  |
| `no_conflict` | Read the folder's Git status again, then continue or abort the paused merge, rebase or cherry-pick. |
| `no_local_ca` |  |
| `no_uploaded_certificate` |  |
| `no_webauthn_credential` | Register a passkey under Settings › Sign-in. |
| `node_unavailable` |  |
| `not_a_git_repository` |  |
| `not_configured` |  |
| `not_forgotten` |  |
| `not_found` |  |
| `not_implemented` |  |
| `not_leader` |  |
| `not_mergeable` |  |
| `not_running` |  |
| `not_started` |  |
| `not_stopped` |  |
| `not_superadmin` |  |
| `not_tenant_governed` |  |
| `not_waiting` |  |
| `nothing_paused` |  |
| `nothing_to_lift` |  |
| `nothing_to_run_on` |  |
| `nothing_to_ship` |  |
| `notify_destination_test_failed` |  |
| `notify_destinations_unavailable` |  |
| `observability_export_unavailable` | Available in Olivares AI Business: https://olivares.ai/pricing |
| `ollama_error` |  |
| `operation_conflict` |  |
| `organizations_unavailable` | Available in Olivares AI Enterprise: https://olivares.ai/pricing |
| `os_account_conflict` |  |
| `os_account_refused` |  |
| `os_account_unavailable` |  |
| `output_not_found` |  |
| `passkey_not_enrolled` |  |
| `password_change_required` | Choose your own password, then try again. |
| `password_confirmation_required` | Confirm your password where you are asked, then try again: a factor set up after this sign-in counts only with it. |
| `personal_vendor_keys_forbidden` |  |
| `pin_drift_changed` |  |
| `pin_version_conflict` |  |
| `piv_not_configured` |  |
| `piv_verification_failed` |  |
| `plan_changed` |  |
| `plan_expired` |  |
| `policy_unavailable` |  |
| `port_out_of_range` |  |
| `port_set_by_deployment` | Change --listen where this server is started, or remove it to choose the port in Settings › Server address. |
| `port_unavailable` |  |
| `posture_export_unavailable` | Available in Olivares AI Business: https://olivares.ai/pricing |
| `private_key_unreadable` |  |
| `proposal_session_approval_denied` |  |
| `provider_default_model_unavailable` |  |
| `provider_sync_failed` |  |
| `publisher_not_running` |  |
| `pull_request_not_found` |  |
| `push_prefix_overlaps_base` |  |
| `rate_limited` | Wait a moment, then try again. |
| `reach_unavailable` |  |
| `read_only` |  |
| `recording_consent_required` | Acknowledge the recording notice, then try again. |
| `recording_unavailable` |  |
| `recovery_required` |  |
| `ref_not_allowed` |  |
| `repository_config_refused` |  |
| `repository_outside_binding` |  |
| `request_abandoned` |  |
| `request_body_too_large` | Send a smaller request body. |
| `residency_violation` |  |
| `restore_restart_required` |  |
| `retention_period` |  |
| `retirement_pending` |  |
| `rights_data_stale` |  |
| `rights_data_unavailable` |  |
| `role_ceiling` | Ask someone whose role is at least the one you are granting to make this change. |
| `role_unavailable` | Available in Olivares AI Business: https://olivares.ai/pricing |
| `route_decision_unavailable` |  |
| `routing_policy_off` |  |
| `rtbf_coordinator` |  |
| `runs_programs` |  |
| `runtime_credential_refused` |  |
| `scope_active_idp_exists` | Deactivate the current identity provider first. |
| `scoped_grant_required` |  |
| `secret_scan_unavailable` |  |
| `secret_store_key_mismatch` | Start this server with the store key the store's other servers use (OLIVARES_SECRET_STORE_KEY or the data directory's secret-store.key); `olivares doctor` says which key this server reads. |
| `secret_store_unavailable` |  |
| `separation_of_duty` |  |
| `session_idle_settings_unavailable` |  |
| `session_required` |  |
| `session_scope_mismatch` |  |
| `session_source_refused` |  |
| `session_source_unavailable` |  |
| `setup_complete` | This engine is already set up: sign in with one of its accounts. |
| `setup_required` | Finish setup first: open the console and enter the one-time setup token the engine printed at its first start. |
| `setup_token_unreadable` |  |
| `sign_in_required` |  |
| `skill_name_conflict` |  |
| `source_binding_refused` |  |
| `source_changed` |  |
| `source_roster_unavailable` |  |
| `source_unavailable` |  |
| `sso_account` | This person signs in with the organization's single sign-on, which keeps their password: add them without one, and reset it there. |
| `sso_builder_unavailable` |  |
| `sso_group_reconcile_failed` |  |
| `sso_groups_indeterminate` |  |
| `sso_not_configured` |  |
| `sso_provider_unavailable` |  |
| `sso_required` | Use the “Sign in with” button of your identity provider on the console's sign-in page. |
| `sso_unavailable` |  |
| `step_up_required` | Confirm with a passkey or security key, or with your authenticator code when the message asks for it. Enroll either under Settings › Sign-in. |
| `store_unavailable` |  |
| `stored_restriction` | An administrator reads what is stored with olivares governance restrictions show, then lifts it or installs the edition that enforces it. |
| `subject_erased` |  |
| `subject_erasing` |  |
| `subject_mismatch` |  |
| `subject_retired` |  |
| `subject_retirement_active` |  |
| `target_authority_unavailable` |  |
| `target_changed` |  |
| `target_in_use` |  |
| `tenant_not_in_service` |  |
| `tenant_suspended` |  |
| `tool_in_use` |  |
| `tool_not_installed` |  |
| `tool_pin_diff_unavailable` |  |
| `tool_pin_failed` |  |
| `tool_signin_unreadable` |  |
| `totp_code_refused` | Enter the code your authenticator app shows now, or an unused recovery code. |
| `totp_not_enrolled` | Set up an authenticator app under Settings › Sign-in. |
| `totp_required` | Sign in again and finish the authenticator step: enter its code, or set it up when asked. |
| `totp_sign_in_required` |  |
| `totp_unavailable` |  |
| `tracing_unavailable` |  |
| `unauthenticated` | Sign in again, or send a valid API token. |
| `unavailable` |  |
| `unclassified_route` | Tell your administrator: this build does not place this operation in an edition, so it refuses it. |
| `unknown_effect` |  |
| `unknown_module` | List the module names with `olivares modules ls`. |
| `unknown_ref` |  |
| `unresolved_intent` |  |
| `unsafe_pack` |  |
| `unsupported_requirement` |  |
| `unsupported_source` |  |
| `up_to_date` |  |
| `update_refused` |  |
| `update_restart_unavailable` |  |
| `update_unsupported` |  |
| `updates_unavailable` |  |
| `upstream` |  |
| `user_cap_requires_enterprise` |  |
| `vault_no_totp` |  |
| `version_conflict` |  |
| `voice_provider_not_supported` |  |
| `voice_provider_unavailable` |  |
| `weak_password` | Choose a longer password. |
| `webauthn_relying_party_unusable` |  |
| `webauthn_verification_failed` |  |
| `workflow_change_refused` |  |
| `workspace_confined` | Ask an administrator for access to that workspace. |
| `workspace_confined_account_writer` | Ask an administrator to create the account. |
| `workspace_contents_unavailable` |  |
| `workspace_cycle` | Choose a parent that is not inside this department. |

<!-- END GENERATED olivares-api-error-codes -->
