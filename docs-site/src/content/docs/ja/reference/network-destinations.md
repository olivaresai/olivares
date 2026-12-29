---
title: ツール別のネットワーク宛先
description: セッションツールのサーバー側およびブラウザー側の宛先、その情報源、ならびに未計測の項目。
---

このサーバーとそのセッションがどのアドレスに到達できるかは、組織のルーター、ファイアウォール、DNS、および Linux が決定します。Olivares AI がセッションを遠ざけるのは 1 か所、すなわちサーバー自身だけです。セッションのツールとそのターミナルは組織のネットワークとインターネットには到達できますが、サーバー自身のループバックや自身のアドレス、サーバーが動作するコンテナーのネットワーク（Compose やブリッジネットワーク）、クラウドメタデータサービス、その他のリンクローカルアドレスには決して到達できません。拒否された場合はそのうちのどれに該当したかを示します。エンジンが `/dev/net/tun` と `pasta` または `slirp4netns`（パッケージの systemd ユニット、フォアグラウンドバイナリ、Alpine OpenRC、または `--device /dev/net/tun` 付き Docker）を持つ場合は TCP と UDP で通信し、`/dev/net/tun` がない場合、ネイティブセッションとフォルダーターミナルはセッションプロキシ経由でのみ HTTP と HTTPS に到達します。組織のプロバイダーキーがセッション内に入ることは決してありません。セッションは独自のトークンを保持し、サーバーのセッションプロキシだけがプロバイダー自身のアドレス上でそれをキーに変換します。このページはファイアウォール設定のために各ツールが呼び出す宛先とその情報源を一覧化したものであり、エンジンの動作を変更するものではありません。

セッションから開かれたターミナルはそのセッションのネットワークを持ちます。フォルダー内で開かれたターミナルは、ホストに制限されないセッションと同様に、セッションプロキシ背後の独自のネットワーク名前空間で実行されます。組織のネットワークには到達しますが、サーバー自身のループバック、自身のアドレス、およびクラウドメタデータサービス（`169.254.169.254`）には決して到達せず、Unix ソケットも開きません。

## 行の読み方

`claude` は Claude Code、`codex` は Codex、`grok` は Grok Build、`opencode` は OpenCode、`gemini-cli` は Gemini CLI、`cursor` は Cursor CLI、`antigravity` は Antigravity、`muse-code` は Muse Code、`qwen-code` は Qwen Code、`mistral-vibe` は Mistral Vibe、`kimi-code` は Kimi Code、`glm-agent` は GLM Agent、`github-copilot` は GitHub Copilot を意味します。

組織キーとはプロバイダーレコード内のキーのことです。ベンダーログインとはツール自身のアカウントログインのことです。複数のログイン方式を持つツールは、各方式も個別に列挙します。生成されたブラウザー行はエンジンが認識するリンクホストの集合であり、ブラウザーのリダイレクト先の完全な一覧ではありません。バージョンが「不明」と記載されている項目は、情報源にその宛先の計測バージョンが記録されていません。

プロバイダーのエンドポイントとプロファイルレジストリは環境によって異なります。`base_url` がないプロバイダーレコードでは表中のベンダー既定値を使用してください。カスタムまたはローカルのレコードではその `base_url` を参照してください（`recordEndpoint` は Ollama に対して `/v1` を付与します）。レジストリ URL についてはプロファイルの `session_registries` を確認してください。コードは既定のプロファイルレジストリ一覧を提供しません。ツールやパッケージが追加の宛先を必要とする場合があります。「不明」は、このページにその用途に対する情報源付きの一覧がないことを意味し、宛先が不要であることを意味するものではありません。

## 宛先一覧

| ツール | サインイン方式 | 場所 | 用途 | 宛先 | 情報源 |
| --- | --- | --- | --- | --- | --- |
| `claude` | `organization-key` | サーバー | プロバイダー API | 選択したプロバイダーレコードの `bound.Endpoint`; 環境固有 | 生成: `core/driverfacts.rows.Bindings; modules/sessions/child_launch.go: sessionNetworkPolicy`; ツールバージョン: 不明 |
| `claude` | `organization-key` | サーバー | base_url が空の場合の `anthropic` の既定 API | `https://api.anthropic.com` | 生成: `modules/sessions/provider_record.go: providerVendorEndpoints and recordEndpoint`; ツールバージョン: 不明 |
| `claude` | `organization-key` | サーバー | その他のサインイン、更新、およびカタログの宛先 | 不明 | 不明 |
| `claude` | `vendor-login` | ブラウザー | 認識されるサインインリンクホスト（ツール全体）; リダイレクトと ID プロバイダーホストは不明 | `claude.com`, `claude.ai`, `platform.claude.com` | 生成: `core/driverfacts.rows.LoginHosts and LoginMethods`; ツールバージョン: `claude` 2.1.316 (claude.com), 2.1.353 (claude.ai, platform.claude.com) |
| `claude` | `vendor-login` | サーバー | API、アカウントサインイン、およびトークン更新: このログインを使うセッションが呼び出すホスト | `https://api.anthropic.com`, `https://claude.ai`, `https://platform.claude.com` | 生成: `core/driverfacts.rows.SessionHosts`; ツールバージョン: 不明; ベンダー文書記載の宛先、サインイン済みプロキシ計測なし |
| `claude` | `claudeai` | ブラウザー | 認識されるサインインリンクホスト（ツール全体）; リダイレクトと ID プロバイダーホストは不明 | `claude.com`, `claude.ai`, `platform.claude.com` | 生成: `core/driverfacts.rows.LoginHosts and LoginMethods`; ツールバージョン: `claude` 2.1.316 (claude.com), 2.1.353 (claude.ai, platform.claude.com) |
| `claude` | `claudeai` | サーバー | API、アカウントサインイン、およびトークン更新: このログインを使うセッションが呼び出すホスト | `https://api.anthropic.com`, `https://claude.ai`, `https://platform.claude.com` | 生成: `core/driverfacts.rows.SessionHosts`; ツールバージョン: 不明; ベンダー文書記載の宛先、サインイン済みプロキシ計測なし |
| `claude` | `console` | ブラウザー | 認識されるサインインリンクホスト（ツール全体）; リダイレクトと ID プロバイダーホストは不明 | `claude.com`, `claude.ai`, `platform.claude.com` | 生成: `core/driverfacts.rows.LoginHosts and LoginMethods`; ツールバージョン: `claude` 2.1.316 (claude.com), 2.1.353 (claude.ai, platform.claude.com) |
| `claude` | `console` | サーバー | API、アカウントサインイン、およびトークン更新: このログインを使うセッションが呼び出すホスト | `https://api.anthropic.com`, `https://claude.ai`, `https://platform.claude.com` | 生成: `core/driverfacts.rows.SessionHosts`; ツールバージョン: 不明; ベンダー文書記載の宛先、サインイン済みプロキシ計測なし |
| `claude` | `all methods` | サーバー | パッケージレジストリ | このプロファイルの `session_registries` 内の URL（`r.URL`）; 既定リストなし。パッケージのリダイレクトと推移的ダウンロードホスト: 不明 | 生成: `modules/sessions/provider_profile_packages.go: decodeProfilePackages and applyProfileRegistries`; ツールバージョン: 不明 |
| `codex` | `organization-key` | サーバー | プロバイダー API | 選択したプロバイダーレコードの `bound.Endpoint`; 環境固有 | 生成: `core/driverfacts.rows.Bindings; modules/sessions/child_launch.go: sessionNetworkPolicy`; ツールバージョン: 不明 |
| `codex` | `organization-key` | サーバー | base_url が空の場合の `openai` の既定 API | `https://api.openai.com/v1` | 生成: `modules/sessions/provider_record.go: providerVendorEndpoints and recordEndpoint`; ツールバージョン: 不明 |
| `codex` | `organization-key` | サーバー | その他のサインイン、更新、およびカタログの宛先 | 不明 | 不明 |
| `codex` | `vendor-login` | ブラウザー | 認識されるサインインリンクホスト（ツール全体）; リダイレクトと ID プロバイダーホストは不明 | `auth.openai.com` | 生成: `core/driverfacts.rows.LoginHosts and LoginMethods`; ツールバージョン: Codex 0.166.0 |
| `codex` | `vendor-login` | サーバー | API、アカウントサインイン、およびトークン更新: このログインを使うセッションが呼び出すホスト | `https://chatgpt.com`, `https://auth.openai.com`, `https://api.openai.com` | 生成: `core/driverfacts.rows.SessionHosts`; ツールバージョン: 不明; ベンダー文書記載の宛先、サインイン済みプロキシ計測なし |
| `codex` | `all methods` | サーバー | パッケージレジストリ | このプロファイルの `session_registries` 内の URL（`r.URL`）; 既定リストなし。パッケージのリダイレクトと推移的ダウンロードホスト: 不明 | 生成: `modules/sessions/provider_profile_packages.go: decodeProfilePackages and applyProfileRegistries`; ツールバージョン: 不明 |
| `grok` | `organization-key` | サーバー | プロバイダー API | このツールにはプロバイダーの紐づけが宣言されていません | 生成: `core/driverfacts.rows.Bindings; modules/sessions/child_launch.go: sessionNetworkPolicy`; ツールバージョン: 不明 |
| `grok` | `vendor-login` | ブラウザー | 認識されるサインインリンクホスト（ツール全体）; リダイレクトと ID プロバイダーホストは不明 | `accounts.x.ai` | 生成: `core/driverfacts.rows.LoginHosts and LoginMethods`; ツールバージョン: Grok Build 1.0.46 |
| `grok` | `vendor-login` | サーバー | API、トークン更新、およびモデルカタログ | 不明 | 不明 |
| `grok` | `all methods` | サーバー | パッケージレジストリ | このプロファイルの `session_registries` 内の URL（`r.URL`）; 既定リストなし。パッケージのリダイレクトと推移的ダウンロードホスト: 不明 | 生成: `modules/sessions/provider_profile_packages.go: decodeProfilePackages and applyProfileRegistries`; ツールバージョン: 不明 |
| `opencode` | `organization-key` | サーバー | プロバイダー API | 選択したプロバイダーレコードの `bound.Endpoint`; 環境固有 | 生成: `core/driverfacts.rows.Bindings; modules/sessions/child_launch.go: sessionNetworkPolicy`; ツールバージョン: 不明 |
| `opencode` | `organization-key` | サーバー | base_url が空の場合の `anthropic` の既定 API | `https://api.anthropic.com` | 生成: `modules/sessions/provider_record.go: providerVendorEndpoints and recordEndpoint`; ツールバージョン: 不明 |
| `opencode` | `organization-key` | サーバー | base_url が空の場合の `openai` の既定 API | `https://api.openai.com/v1` | 生成: `modules/sessions/provider_record.go: providerVendorEndpoints and recordEndpoint`; ツールバージョン: 不明 |
| `opencode` | `organization-key` | サーバー | base_url が空の場合の `xai` の既定 API | `https://api.x.ai/v1` | 生成: `modules/sessions/provider_record.go: providerVendorEndpoints and recordEndpoint`; ツールバージョン: 不明 |
| `opencode` | `organization-key` | サーバー | その他のサインイン、更新、およびカタログの宛先 | 不明 | 不明 |
| `opencode` | `vendor-login` | ブラウザー | 認識されるサインインリンクホスト（ツール全体）; リダイレクトと ID プロバイダーホストは不明 | `opencode.ai`, `auth.openai.com` | 生成: `core/driverfacts.rows.LoginHosts and LoginMethods`; ツールバージョン: OpenCode 1.18.34 （キー方式）; ヘッドレスホストのバージョンは不明 |
| `opencode` | `vendor-login` | サーバー | モデルプロバイダー別のセッション API およびモデルカタログ; ChatGPT はトークン更新も使用 | `https://opencode.ai`, `https://models.opencode.ai`, `https://chatgpt.com`, `https://auth.openai.com` | 生成: `modules/sessions/own_login_hosts.go: openCodeOwnLoginHosts`; ツールバージョン: OpenCode 1.19.4 |
| `opencode` | `opencode` | ブラウザー | 認識されるサインインリンクホスト（ツール全体）; リダイレクトと ID プロバイダーホストは不明 | `opencode.ai`, `auth.openai.com` | 生成: `core/driverfacts.rows.LoginHosts and LoginMethods`; ツールバージョン: OpenCode 1.18.34 （キー方式）; ヘッドレスホストのバージョンは不明 |
| `opencode` | `opencode` | サーバー | モデルプロバイダー別のセッション API およびモデルカタログ; ChatGPT はトークン更新も使用 | `https://opencode.ai`, `https://models.opencode.ai` | 生成: `modules/sessions/own_login_hosts.go: openCodeOwnLoginHosts`; ツールバージョン: OpenCode 1.19.4 |
| `opencode` | `opencode-go` | ブラウザー | 認識されるサインインリンクホスト（ツール全体）; リダイレクトと ID プロバイダーホストは不明 | `opencode.ai`, `auth.openai.com` | 生成: `core/driverfacts.rows.LoginHosts and LoginMethods`; ツールバージョン: OpenCode 1.18.34 （キー方式）; ヘッドレスホストのバージョンは不明 |
| `opencode` | `opencode-go` | サーバー | モデルプロバイダー別のセッション API およびモデルカタログ; ChatGPT はトークン更新も使用 | `https://opencode.ai`, `https://models.opencode.ai` | 生成: `modules/sessions/own_login_hosts.go: openCodeOwnLoginHosts`; ツールバージョン: OpenCode 1.19.4 |
| `opencode` | `chatgpt-headless` | ブラウザー | 認識されるサインインリンクホスト（ツール全体）; リダイレクトと ID プロバイダーホストは不明 | `opencode.ai`, `auth.openai.com` | 生成: `core/driverfacts.rows.LoginHosts and LoginMethods`; ツールバージョン: OpenCode 1.18.34 （キー方式）; ヘッドレスホストのバージョンは不明 |
| `opencode` | `chatgpt-headless` | サーバー | モデルプロバイダー別のセッション API およびモデルカタログ; ChatGPT はトークン更新も使用 | `https://chatgpt.com`, `https://auth.openai.com`, `https://models.opencode.ai` | 生成: `modules/sessions/own_login_hosts.go: openCodeOwnLoginHosts`; ツールバージョン: OpenCode 1.19.4 |
| `opencode` | `all methods` | サーバー | パッケージレジストリ | このプロファイルの `session_registries` 内の URL（`r.URL`）; 既定リストなし。パッケージのリダイレクトと推移的ダウンロードホスト: 不明 | 生成: `modules/sessions/provider_profile_packages.go: decodeProfilePackages and applyProfileRegistries`; ツールバージョン: 不明 |
| `gemini-cli` | `organization-key` | サーバー | プロバイダー API | 選択したプロバイダーレコードの `bound.Endpoint`; 環境固有 | 生成: `core/driverfacts.rows.Bindings; modules/sessions/child_launch.go: sessionNetworkPolicy`; ツールバージョン: 不明 |
| `gemini-cli` | `organization-key` | サーバー | base_url が空の場合の `gemini` の既定 API | `https://generativelanguage.googleapis.com` | 生成: `modules/sessions/provider_record.go: providerVendorEndpoints and recordEndpoint`; ツールバージョン: 不明 |
| `gemini-cli` | `organization-key` | サーバー | その他のサインイン、更新、およびカタログの宛先 | 不明 | 不明 |
| `gemini-cli` | `vendor-login` | ブラウザー | 認識されるサインインリンクホスト（ツール全体）; リダイレクトと ID プロバイダーホストは不明 | `accounts.google.com` | 生成: `core/driverfacts.rows.LoginHosts and LoginMethods`; ツールバージョン: 不明 |
| `gemini-cli` | `vendor-login` | サーバー | API、アカウントサインイン、およびトークン更新: このログインを使うセッションが呼び出すホスト | `https://cloudcode-pa.googleapis.com`, `https://oauth2.googleapis.com`, `https://generativelanguage.googleapis.com` | 生成: `core/driverfacts.rows.SessionHosts`; ツールバージョン: 不明; ベンダー文書記載の宛先、サインイン済みプロキシ計測なし |
| `gemini-cli` | `all methods` | サーバー | パッケージレジストリ | このプロファイルの `session_registries` 内の URL（`r.URL`）; 既定リストなし。パッケージのリダイレクトと推移的ダウンロードホスト: 不明 | 生成: `modules/sessions/provider_profile_packages.go: decodeProfilePackages and applyProfileRegistries`; ツールバージョン: 不明 |
| `cursor` | `organization-key` | サーバー | プロバイダー API | このツールにはプロバイダーの紐づけが宣言されていません | 生成: `core/driverfacts.rows.Bindings; modules/sessions/child_launch.go: sessionNetworkPolicy`; ツールバージョン: 不明 |
| `cursor` | `vendor-login` | ブラウザー | 認識されるサインインリンクホスト（ツール全体）; リダイレクトと ID プロバイダーホストは不明 | `cursor.com` | 生成: `core/driverfacts.rows.LoginHosts and LoginMethods`; ツールバージョン: Cursor CLI 2026.10.22 |
| `cursor` | `vendor-login` | サーバー | 本番 API、メトリクス、およびウェブサイト; トークン更新とモデルカタログは不明 | `https://api2.cursor.sh`, `https://api3.cursor.sh`, `https://cursor.com` | 生成: `modules/sessions/own_login_hosts.go: cursorOwnLoginHosts`; ツールバージョン: Cursor CLI 2026.10.22-27dcf5f; ベンダーパッケージ、サインイン済みプロキシ計測なし |
| `cursor` | `all methods` | サーバー | パッケージレジストリ | このプロファイルの `session_registries` 内の URL（`r.URL`）; 既定リストなし。パッケージのリダイレクトと推移的ダウンロードホスト: 不明 | 生成: `modules/sessions/provider_profile_packages.go: decodeProfilePackages and applyProfileRegistries`; ツールバージョン: 不明 |
| `antigravity` | `organization-key` | サーバー | プロバイダー API | 選択したプロバイダーレコードの `bound.Endpoint`; 環境固有 | 生成: `core/driverfacts.rows.Bindings; modules/sessions/child_launch.go: sessionNetworkPolicy`; ツールバージョン: 不明 |
| `antigravity` | `organization-key` | サーバー | base_url が空の場合の `gemini` の既定 API | `https://generativelanguage.googleapis.com` | 生成: `modules/sessions/provider_record.go: providerVendorEndpoints and recordEndpoint`; ツールバージョン: 不明 |
| `antigravity` | `organization-key` | サーバー | その他のサインイン、更新、およびカタログの宛先 | 不明 | 不明 |
| `antigravity` | `vendor-login` | ブラウザー | 認識されるサインインリンクホスト（ツール全体）; リダイレクトと ID プロバイダーホストは不明 | `accounts.google.com`, `aistudio.google.com` | 生成: `core/driverfacts.rows.LoginHosts and LoginMethods`; ツールバージョン: Antigravity 1.5.0 |
| `antigravity` | `vendor-login` | サーバー | API、トークン更新、およびモデルカタログ | 不明 | 不明 |
| `antigravity` | `oauth-personal` | ブラウザー | 認識されるサインインリンクホスト（ツール全体）; リダイレクトと ID プロバイダーホストは不明 | `accounts.google.com`, `aistudio.google.com` | 生成: `core/driverfacts.rows.LoginHosts and LoginMethods`; ツールバージョン: Antigravity 1.5.0 |
| `antigravity` | `oauth-personal` | サーバー | API、トークン更新、およびモデルカタログ | 不明 | 不明 |
| `antigravity` | `oauth-business` | ブラウザー | 認識されるサインインリンクホスト（ツール全体）; リダイレクトと ID プロバイダーホストは不明 | `accounts.google.com`, `aistudio.google.com` | 生成: `core/driverfacts.rows.LoginHosts and LoginMethods`; ツールバージョン: Antigravity 1.5.0 |
| `antigravity` | `oauth-business` | サーバー | API、トークン更新、およびモデルカタログ | 不明 | 不明 |
| `antigravity` | `agent-platform` | ブラウザー | 認識されるサインインリンクホスト（ツール全体）; リダイレクトと ID プロバイダーホストは不明 | `accounts.google.com`, `aistudio.google.com` | 生成: `core/driverfacts.rows.LoginHosts and LoginMethods`; ツールバージョン: Antigravity 1.5.0 |
| `antigravity` | `agent-platform` | サーバー | API、トークン更新、およびモデルカタログ | 不明 | 不明 |
| `antigravity` | `all methods` | サーバー | パッケージレジストリ | このプロファイルの `session_registries` 内の URL（`r.URL`）; 既定リストなし。パッケージのリダイレクトと推移的ダウンロードホスト: 不明 | 生成: `modules/sessions/provider_profile_packages.go: decodeProfilePackages and applyProfileRegistries`; ツールバージョン: 不明 |
| `muse-code` | `organization-key` | サーバー | プロバイダー API | このツールにはプロバイダーの紐づけが宣言されていません | 生成: `core/driverfacts.rows.Bindings; modules/sessions/child_launch.go: sessionNetworkPolicy`; ツールバージョン: 不明 |
| `muse-code` | `vendor-login` | ブラウザー | 認識されるサインインリンクホスト（ツール全体）; リダイレクトと ID プロバイダーホストは不明 | `auth.meta.com` | 生成: `core/driverfacts.rows.LoginHosts and LoginMethods`; ツールバージョン: Muse Code 1.4.24 |
| `muse-code` | `vendor-login` | サーバー | API、トークン更新、およびモデルカタログ | 不明 | 不明 |
| `muse-code` | `all methods` | サーバー | パッケージレジストリ | このプロファイルの `session_registries` 内の URL（`r.URL`）; 既定リストなし。パッケージのリダイレクトと推移的ダウンロードホスト: 不明 | 生成: `modules/sessions/provider_profile_packages.go: decodeProfilePackages and applyProfileRegistries`; ツールバージョン: 不明 |
| `qwen-code` | `organization-key` | サーバー | プロバイダー API | 選択したプロバイダーレコードの `bound.Endpoint`; 環境固有 | 生成: `core/driverfacts.rows.Bindings; modules/sessions/child_launch.go: sessionNetworkPolicy`; ツールバージョン: 不明 |
| `qwen-code` | `all methods` | サーバー | ツール独自ログイン時のセッションの宛先。ホストに制限されず、独自の名前空間から組織のネットワークに到達します | 不明 | 不明 |
| `mistral-vibe` | `organization-key` | サーバー | プロバイダー API | 選択したプロバイダーレコードの `bound.Endpoint`; 環境固有 | 生成: `core/driverfacts.rows.Bindings; modules/sessions/child_launch.go: sessionNetworkPolicy`; ツールバージョン: 不明 |
| `mistral-vibe` | `all methods` | サーバー | ツール独自ログイン時のセッションの宛先。ホストに制限されず、独自の名前空間から組織のネットワークに到達します | 不明 | 不明 |
| `kimi-code` | `organization-key` | サーバー | プロバイダー API | 選択したプロバイダーレコードの `bound.Endpoint`; 環境固有 | 生成: `core/driverfacts.rows.Bindings; modules/sessions/child_launch.go: sessionNetworkPolicy`; ツールバージョン: 不明 |
| `kimi-code` | `organization-key` | サーバー | base_url が空の場合の `anthropic` の既定 API | `https://api.anthropic.com` | 生成: `modules/sessions/provider_record.go: providerVendorEndpoints and recordEndpoint`; ツールバージョン: 不明 |
| `kimi-code` | `organization-key` | サーバー | その他のサインイン、更新、およびカタログの宛先 | 不明 | 不明 |
| `kimi-code` | `vendor-login` | ブラウザー | 認識されるサインインリンクホスト（ツール全体）; リダイレクトと ID プロバイダーホストは不明 | `www.kimi.com` | 生成: `core/driverfacts.rows.LoginHosts and LoginMethods`; ツールバージョン: Kimi Code 2.7.3 |
| `kimi-code` | `vendor-login` | サーバー | API、トークン更新、およびモデルカタログ | 不明 | 不明 |
| `kimi-code` | `all methods` | サーバー | パッケージレジストリ | このプロファイルの `session_registries` 内の URL（`r.URL`）; 既定リストなし。パッケージのリダイレクトと推移的ダウンロードホスト: 不明 | 生成: `modules/sessions/provider_profile_packages.go: decodeProfilePackages and applyProfileRegistries`; ツールバージョン: 不明 |
| `glm-agent` | `organization-key` | サーバー | プロバイダー API | 選択したプロバイダーレコードの `bound.Endpoint`; 環境固有 | 生成: `core/driverfacts.rows.Bindings; modules/sessions/child_launch.go: sessionNetworkPolicy`; ツールバージョン: 不明 |
| `glm-agent` | `all methods` | サーバー | ツール独自ログイン時のセッションの宛先。ホストに制限されず、独自の名前空間から組織のネットワークに到達します | 不明 | 不明 |
| `github-copilot` | `organization-key` | サーバー | プロバイダー API | このツールにはプロバイダーの紐づけが宣言されていません | 生成: `core/driverfacts.rows.Bindings; modules/sessions/child_launch.go: sessionNetworkPolicy`; ツールバージョン: 不明 |
| `github-copilot` | `vendor-login` | ブラウザー | 認識されるサインインリンクホスト（ツール全体）; リダイレクトと ID プロバイダーホストは不明 | `github.com` | 生成: `core/driverfacts.rows.LoginHosts and LoginMethods`; ツールバージョン: GitHub Copilot 1.0.115 |
| `github-copilot` | `vendor-login` | サーバー | API、トークン更新、およびモデルカタログ | 不明 | 不明 |
| `github-copilot` | `all methods` | サーバー | パッケージレジストリ | このプロファイルの `session_registries` 内の URL（`r.URL`）; 既定リストなし。パッケージのリダイレクトと推移的ダウンロードホスト: 不明 | 生成: `modules/sessions/provider_profile_packages.go: decodeProfilePackages and applyProfileRegistries`; ツールバージョン: 不明 |
| `claude` | `vendor-login` | サーバー | API およびアカウント認証 | `api.anthropic.com`, `claude.ai`, `platform.claude.com`; platform.claude.com は OAuth 交換・更新・失効も処理 | ベンダー文書より; Olivares AI による未計測; [Claude Code network requirements](https://code.claude.com/docs/en/network-config)、2026-11-13 参照 |
| `claude` | `all methods` | サーバー | オプションのプラグインパッケージおよび依存関係 | `registry.npmjs.org`, `github.com`, `downloads.claude.ai`; それぞれ npm パッケージ、GitHub ホストのプラグイン、プラグイン実行ファイル; 該当可否はプラグインに依存 | ベンダー文書より; Olivares AI による未計測; [Claude Code network requirements](https://code.claude.com/docs/en/network-config)、2026-11-13 参照 |
| `claude` | `vendor-login` | ブラウザー | 追加の SSO サインインホスト | 組織が SSO を使用している場合は `sso.claude.com` | ベンダー文書より; Olivares AI による未計測; [Claude Code network requirements](https://code.claude.com/docs/en/network-config)、2026-11-13 参照 |
| `codex` | `vendor-login` | サーバー | モデルサンプリングおよびストリーミング | `wss://chatgpt.com/`; TCP 443 上の WebSocket アップグレード | ベンダー文書より; Olivares AI による未計測; [OpenAI network recommendations](https://help.openai.com/en/articles/9247338-network-recommendations-for-chatgpt-errors-on-web-and-apps)、2026-11-13 参照 |

引用されたベンダー行は生成行を補完するものです。Claude Code のベンダーページにはオプション機能やインストール方法向けの宛先も記載されているため、それらの機能については同ページを参照してください。独自ログイン時の Claude Code、Codex、Gemini CLI の実測済みサーバー宛先リスト（記載されているホストはベンダーが文書化したものです）、独自ログイン時の Grok Build、Antigravity、Mistral Vibe のあらゆるリスト、および全ツールのブラウザーリダイレクトチェーンについては、ここでは引き続き不明です。

## 既存のセッションプロキシ経路

すべてのネイティブセッションはソケットフィルターを備えたセッションプロキシ背後の独自のネットワーク名前空間で実行されます。サーバー自身のループバック、自身のアドレス、サーバーが動作するコンテナーのネットワーク、クラウドメタデータサービス（`169.254.169.254`）およびその他のリンクローカルアドレスには決して到達せず、Unix ソケットも開きません。セッションにこの境界を与えられないサーバーはセッションを開始しません。ポリシーはプロキシ自身が扱う宛先を指定します。Claude Code、Codex、OpenCode、Gemini CLI、Antigravity、Qwen Code、Mistral Vibe、Kimi Code、および GLM Agent で紐づけられたプロバイダーはレコードのエンドポイントです。OpenCode の独自ログインはモデルプロバイダーのホストテーブルを使用します。プロバイダーが欠落または不明な場合は起動が拒否されます。Cursor の独自ログインは固定のホストテーブルを使用します。独自ログイン時の Claude Code、Codex、および Gemini CLI は、フォルダーの承認済みリモートに加えて、ベンダーログイン用に記載されたホスト（`core/driverfacts/facts.go` の `SessionHosts`）を使用します。それ以外の起動はホストに制限されません。Claude Code Remote Control の子プロセス、このサーバーのゲートウェイ経由で推論を行う Claude Code セッション、ならびにホストが計測されていない Grok Build、Antigravity、Mistral Vibe その他のツールはサーバーと同様に組織のネットワークへ到達し、呼び出すエンジン自身のエンドポイント（このサーバーの推論ゲートウェイ：プロキシが復号しないトンネルとしての `https` 経路、プロキシ背後で未計測ツールのレコードエンドポイント、およびフックとセッション MCP のエンドポイント）のみを宣言します。フォルダー内で開かれたターミナルも同様にホストに制限されません。

コンテナー起動も同じプロバイダーポリシーを使用します。ホストに制限されないコンテナー起動はコンテナーランタイム自身のネットワークを保持し（サーバーのループバックをマッピングすることはありません）、リレー経由でエンジンのループバックエンドポイントに到達します。SELinux ホストでも同じで、ホストのネットワークは決して使いません。これは `modules/sessions/container_runner.go` の関数 `Launch`、`engineLoopbackPolicy`、および `runArgs` にある既存の経路です。

情報源は `modules/sessions/child_launch.go` の関数 `sessionNetworkPolicy`、`launchNetworkPolicy`、`openNetworkPolicy`、`childNetworkPolicy`、`openCodeUnknownHosts`、および `launchChild`、ならびにターミナル用の `modules/sessions/terminal_network.go` の `terminalNetwork` です。宣言されたプロファイルレジストリは `modules/sessions/provider_profile_packages.go` の `applyProfileRegistries` によって追加されます。この表は一覧であり、記載されたすべての宛先がそのプロキシを通過することを表明するものではありません。

## このページを更新する

ソーステーブルを変更した後は、リポジトリのルートから `npm --prefix docs-site run generate:network-destinations` を実行してください。生成されたページに差異がある場合、`npm --prefix docs-site run check-network-destinations` は失敗します。ベンダーからの引用や不足している事実はジェネレーターに記録してください。初めて実際のサインインを行った後は、不足していた宛先をその情報源と計測バージョンとともに当日中に追加してください。このページの作成時点ではベンダーアカウントでのサインイン計測は行われていません。
