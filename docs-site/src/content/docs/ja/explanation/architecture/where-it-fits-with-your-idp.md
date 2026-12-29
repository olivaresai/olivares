---
title: Olivares AI が IdP とどう組み合わさるか
description: >-
  Olivares AI は ID プロバイダーではありません。どのエディションにも独自のアカウントがあります。
  Olivares AI Business では、お使いの ID プロバイダーでのサインインもでき、ユーザーと
  エージェントのアイデンティティを読み取ります。
sidebar:
  order: 3
---

Olivares AI は ID プロバイダー（IdP）ではなく、お使いの IdP を置き換えるものでもありません。この
ページでは、エディションごとのサインイン方法と、サーバーがディレクトリから何を読み取るかを説明します。

## ユーザー

- **どのエディションにも独自のアカウントがあります。** ユーザーはパスワードまたはパスキーでサイン
  インし、アカウントはサーバーが保持します。アカウント数に上限はありません。
- **Olivares AI Business は、お使いの ID プロバイダーに接続します。** ユーザーは Keycloak、Okta、
  Microsoft Entra ID など、1 つの OIDC または SAML プロバイダーでサインインします。
- **Olivares AI Business のファミリーの 1 つ Identity & Scale は、お使いのディレクトリに接続します。**
  LDAP と Active Directory、複数プロバイダーの同時利用、ロールを付与するグループ、SCIM が加わります。
  ディレクトリから外れた人は、Olivares AI へのアクセスも失います。

Olivares AI Community と Olivares AI Engineer では、ユーザーはサーバーのアカウントでサインインします。
ID プロバイダーを追加しようとすると、サーバーは拒否し、その機能を含むエディションの名前を示します。

<img class="light:sl-hidden" src="/overview/06-identity-dark.webp" alt="Olivares AI Business の「ユーザー」：各ユーザーのロール、アカウント、最終アクティビティと、各ロールでできること。">
<img class="dark:sl-hidden" src="/overview/06-identity-light.webp" alt="Olivares AI Business の「ユーザー」：各ユーザーのロール、アカウント、最終アクティビティと、各ロールでできること。">

## エージェント

クラウドプラットフォームは、エージェントごとに独自のアイデンティティを付与するようになりました。
Identity & Scale があれば、Olivares AI Business はそれらのアイデンティティを読み取ります。

| レジストリ | サーバーが読み取るもの |
|---|---|
| Microsoft Entra Agent ID | エージェントと、そのブループリント、所有者、スポンサー。シークレットでサインインするブループリントは検出結果として報告されます |
| AWS AgentCore Identity | エージェントと、そのワークロードアイデンティティ |
| Google Agent Identity | エージェントと、その SPIFFE ID |
| SPIRE | あなたが用意したエクスポートに含まれる、SPIRE サーバーに登録済みのワークロード |

これによってレジストリが変わることはありません。認証情報がなければ、サーバーは何も読み取りません。

[アクセスマップ](/ja/reference/glossary/#アクセスマップ)（Olivares AI Engineer 以上）は、それぞれのアクセスの背後にあるアイデンティティと、
サーバーが[それをどの程度確実に把握しているか](/ja/reference/glossary/#帰属)を示します。

## 変わらないこと

ID プロバイダー、ディレクトリ、エージェントのレジストリは、そのまま使い続けられます。何も移す必要は
ありません。サーバーはあなた自身のインフラ上で動作し、それらを直接読み取ります。

必須のテレメトリはありません。Olivares AI Community が Olivares AI に接続することはありません。オンラインで購入した Olivares AI Engineer と Olivares AI Business は `licenses.olivares.ai` でライセンスを更新します。Olivares AI Enterprise の契約には、接続を必要としないライセンスを含めることができます。すべてのケースは[ネットワークの外へ出るもの](/ja/explanation/security/security-model/#セルフホスト境界を越えるものは顧客が決める)に記載しています。
