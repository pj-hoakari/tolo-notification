# tolo-notification

閉じているスタッフアプリへ、FCM のプッシュ通知を送るサービス（`tolo.notification.v1`）  
スタッフアプリの FCM トークンを保存し、Operation の依頼を受けて、宛先のスタッフが登録したすべてのデバイスへ通知を送る  
通知は到着を伝えるだけで、内容はアプリを開いたときに Realtime や参照系の API から取得する。送信に失敗しても、本サービスは後から送り直さない

## RPC

| RPC | 呼び出し元 | 認可 | 内容 |
| --- | --- | --- | --- |
| `NotificationService/SendPush` | Operation | `service` | 宛先のスタッフのデバイスへ通知を送り、デバイスごとの結果を返す |
| `DeviceTokenService/RegisterDeviceToken` | スタッフアプリ | `tenant_access` と `tenant.read` | 呼び出したスタッフのデバイスの FCM トークンを登録、更新する |
| `DeviceTokenService/UnregisterDeviceToken` | スタッフアプリ | `tenant_access` と `tenant.read` | 呼び出したスタッフのデバイスの FCM トークンを削除する。登録がなくても成功する |

### デバイストークンの登録

テナントは内部 JWT の `tenant_id`、スタッフは `sub` から決まる。リクエストでは指定できない  
同じ FCM トークンを別のスタッフ、テナント、`device_id` が登録していた場合は、以前の登録を消してから登録する。端末の利用者が登録を解除せずに替わっても、以前の利用者宛ての通知は届かない  
`device_id` は 255 バイト、`fcm_token` は 2048 バイトまで受け付ける  
2 台の端末が互いのトークンを同時に登録し合うなど、DB のトランザクションが競合で中断された場合は `aborted` を返す。呼び出し元は再試行できる

### プッシュの送信

テナントとイベントはリクエストの `tenant_id` と `event_id` で受け取る。内部 JWT がこれらのクレームを持つ場合は一致を確かめ、異なれば `permission_denied` を返す  
トークンの取得と送信は合わせて 4 秒で打ち切る。Operation が応答を待つのは 5 秒までである  
通信エラーや FCM の 503 に対しては、Firebase Admin SDK がこの時間の中で最大 4 回まで再試行する  
FCM への送信に失敗しても RPC は成功し、失敗はデバイスごとの `failure_reason` で返す。FCM が返した元のエラーは、サーバーのログにだけトークンを伏せて記録する

| `failure_reason` | 内容 |
| --- | --- |
| `no_device_token` | 宛先のスタッフに登録済みのデバイスがない。`device_id` は空になる |
| `unregistered` | FCM がトークンを無効と判定した。このトークンの登録は削除する |
| `timeout` | 時間内に送信が終わらなかった。通知が届いている可能性もある |
| `send_failed` | そのほかの理由で送信に失敗した |

Android 向けの優先度は `high`、通知チャンネルは `proposals` である。通知チャンネルはスタッフアプリが作成する

## 開発

### セットアップ

mise を使用して開発環境をセットアップする  
`mise install` の後処理で lefthook の pre-commit フック（シークレット検出と golangci-lint）が導入される

```bash
mise trust
mise install
cp .env.example .env
task proto
```

`.env` は Compose と `task migrate:*` が開発用 PostgreSQL の接続情報（`POSTGRES_USER` / `POSTGRES_PASSWORD` / `POSTGRES_DB`）を読む先で、git 管理外

### テストと lint

```bash
go build ./...
go test ./...
golangci-lint run
```

`go test ./...` は統合テストで PostgreSQL コンテナを起動するため、Docker が必要

### Docker Compose での起動

Docker Compose で PostgreSQL、golang-migrate によるマイグレーション、および開発サーバーを起動できる

```bash
docker compose up --build
```

もしくは
```bash
task up:build
```

サーバーは `http://localhost:8080`、PostgreSQL は `localhost:5432` で待ち受ける（停止は `task down`）  
Compose の `migrate` サービスは `Dockerfile` の `migrate` ターゲットをビルドして起動するため、`migrations/` を追加・変更したあとは `--build` 付き（`docker compose up --build` または `task up:build`）で起動し直す  
`task up` はイメージを再ビルドしないので、古いマイグレーションのままになる  
Compose では `PUSH_LOG_ONLY=true` を設定しているので、通知は FCM へ送らず、ログに出力する  
RPC を呼び出すには Service Gateway 発行の内部 JWT が必要である。`go tool jwtgen` で生成した JWKS を配信し、その URL を `.env` か環境変数の `INTERNAL_JWKS_URL` に設定する（「内部 JWT」を参照）

### 環境変数

| 環境変数 | デフォルト | 内容 |
| --- | --- | --- |
| `SERVER_ADDR` | `:8080` | 待ち受けるアドレス |
| `DATABASE_URL` | なし（必須） | PostgreSQL の接続先 |
| `FCM_PROJECT_ID` | なし | 通知を送る Firebase プロジェクトの ID。設定すると FCM へ送信する |
| `GOOGLE_APPLICATION_CREDENTIALS` | なし | FCM の認証に使う資格情報ファイルのパス（「FCM の資格情報」を参照） |
| `PUSH_LOG_ONLY` | `false` | `true` にすると FCM へ送らず、宛先とタイトルをログに出力して送信済みとして返す |
| `INTERNAL_JWKS_URL` | `http://gateway:8080/.well-known/jwks.json` | 内部 JWT の検証に使う JWKS の取得先 |
| `INTERNAL_JWT_ISSUER` | `service-gateway` | 内部 JWT に期待する `iss` |
| `INTERNAL_JWT_AUDIENCE` | `tolo-notification` | 内部 JWT に期待する `aud` |
| `LOG_LEVEL` | `info` | ログに出力する最小レベル。`debug`／`info`／`warn`（`warning` も同義）／`error`／`critical` を取り、未知の値ならサーバーは起動しない |
| `GOOGLE_CLOUD_PROJECT` | なし | 設定するとログの `logging.googleapis.com/trace` を `projects/<project>/traces/<trace_id>` 形式にし、Cloud Logging でトレースと相関させる。未設定なら素のトレース ID を出力する |
| `OTEL_EXPORTER_OTLP_ENDPOINT` / `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` | なし | どちらかを設定したときだけ OTLP/HTTP で span を export する。未設定ならトレーシングは無効 |
| `OTEL_SERVICE_NAME` | `tolo-notification` | トレースの `service.name` |

`FCM_PROJECT_ID` と `PUSH_LOG_ONLY=true` は、どちらか一方だけを設定する。両方を設定した場合と、どちらも設定していない場合、サーバーは起動しない  
ヘッダ・TLS・タイムアウトなどその他の `OTEL_EXPORTER_OTLP_*` は exporter がそのまま解釈する  
ログは標準出力へ 1 行 1 件の JSON で書き出す

### FCM の資格情報

FCM には公式のエミュレータがないので、実際に通知を送って確かめるには Firebase プロジェクトが必要である

1. Firebase プロジェクトの Google Cloud 側で Firebase Cloud Messaging API（`fcm.googleapis.com`）を有効にする
2. 通知を送る権限（`cloudmessaging.messages.create`）を持つサービスアカウントを用意する
3. `FCM_PROJECT_ID` にプロジェクトの ID を設定し、`PUSH_LOG_ONLY` を外す
4. Application Default Credentials を使えるようにする。Google Cloud 上ではワークロードにサービスアカウントを割り当てる。それ以外の環境では、サービスアカウントの鍵ファイルのパスを `GOOGLE_APPLICATION_CREDENTIALS` に設定する

鍵ファイルはリポジトリに含めない  
スタッフアプリは同じ Firebase プロジェクトに登録しておく

### マイグレーション

ローカルでマイグレーションを実行する場合は、Compose で PostgreSQL を起動してから次を実行する（接続先は `DATABASE_URL` で上書きできる）  
`task migrate:*` が使う golang-migrate CLI は `.config/mise/conf.d/db.toml` で管理しており、`mise install` で `mise.toml` のツールと一緒に導入される

```bash
# マイグレーションを適用
task migrate:up
# 新しいマイグレーションを作成（up/down のペアを生成）
task migrate:create -- <migration_name>
# 1 つ前にロールバック
task migrate:down
# 現在のバージョンと dirty 状態を表示
task migrate:version
```

### トレースの確認（Jaeger）

監視スタックはオーバーライドファイル `compose.o11y.yml` を重ねたときだけ有効になる  
Jaeger が起動し、`server` に OTLP エクスポート用の環境変数（`OTEL_EXPORTER_OTLP_ENDPOINT` など）がセットされる

```bash
docker compose -f compose.yml -f compose.o11y.yml up --build
```

もしくは
```bash
task up:build:o11y
```

Jaeger UI は `http://localhost:16686`（停止は `task down:o11y`）

### 内部 JWT

ローカルでの動作確認には `internal-jwt-handling` 同梱の jwtgen CLI でトークンと JWKS を生成する  
`go.mod` の `tool` に登録してあるので `go tool jwtgen` で実行できる

```bash
# RegisterDeviceToken / UnregisterDeviceToken 用
go tool jwtgen -audience tolo-notification -tenant-public-id 0123456789abcdef -subject staff-user-1 -scope tenant.read -ttl 10m
# SendPush 用
go tool jwtgen -audience tolo-notification -token-use service -subject tolo-operation -ttl 10m
```

- 鍵は実行のたびに作り直される。複数のトークンを同時に使うときは、`-kid` を変えて生成し、それぞれの `jwks` の鍵を 1 つの JWKS にまとめる
- `-token-use` は `tenant_access`（既定）、`event_access`、`registration`、`service` を取る
- `tenant_access` では `-tenant-public-id`（ランダムな 16 文字 hex）と `-scope` が必須である。必要な scope は proto の `required_scopes` で宣言されている
- `-issuer` の既定は `service-gateway`、`-audience` に既定はないので `tolo-notification` を明示する
- そのほかのフラグは `-event-public-id`、`-origin-sub`、`-subject`、`-txn`、`-kid`（既定 `test-key`）、`-ttl`（既定 2 分）である

出力は `token` / `claims` / `jwks` を持つ JSON である  
`jwks` を任意の HTTP エンドポイント（例: ローカルのファイルサーバ）で配信し、`INTERNAL_JWKS_URL` にその URL を設定すると、`Authorization: Bearer <token>` で呼び出せる

### connect-es の生成

connect-es の生成（`task proto:gen:es`）はリリース時に CI で行う  
ローカルで実行する場合は `clients/connect-es` の依存（`npm i`）を導入する必要がある

## イメージからマイグレーションを実行する

`Dockerfile` の `migrate` ターゲットは golang-migrate CLI のイメージに `migrations/` を `/migrations` として同梱したものである  
リポジトリを clone しなくても、このイメージだけで DB マイグレーションを実行できる  
`ENTRYPOINT` は `migrate -path /migrations` なので、利用者は接続先とコマンドだけを引数として渡す

ローカルでビルドする場合は次のとおりである

```bash
docker build --target migrate -t tolo-notification-migrate .
```

適用は `-database` に接続先を、続けてコマンドを渡す

```bash
docker run --rm --network host tolo-notification-migrate -database "$DATABASE_URL" up
```

公開イメージは `ghcr.io/pj-hoakari/tolo-notification-migrate` で、サーバーのイメージと同じバージョンタグを付ける

```bash
docker run --rm --network host ghcr.io/pj-hoakari/tolo-notification-migrate:<version> -database "$DATABASE_URL" up
```

そのほかのコマンドも同じ形で渡す

```bash
# 現在のバージョンを確認
docker run --rm --network host ghcr.io/pj-hoakari/tolo-notification-migrate:<version> -database "$DATABASE_URL" version
# 1 つ前にロールバック
docker run --rm --network host ghcr.io/pj-hoakari/tolo-notification-migrate:<version> -database "$DATABASE_URL" down 1
```

golang-migrate CLI は接続先を環境変数からは読まないため、`-database` は必ず引数で渡す  
`--network host` はコンテナからホスト上の PostgreSQL に接続するための指定であり、接続先がホスト外にあるなら不要である

## proto アーティファクトの利用

`.proto` は [ORAS](https://oras.land) で OCI アーティファクト化され、GitHub Container Registry に公開される  
アーティファクト名: `ghcr.io/pj-hoakari/tolo-notification-proto`

### 取得（pull）

[ORAS CLI](https://oras.land/docs/installation) が必要（mise でも導入される）

```bash
# 出力先ディレクトリに proto を展開（ディレクトリ構造が復元される）
oras pull ghcr.io/pj-hoakari/tolo-notification-proto:latest -o proto
```

`notification.proto` は `authz/v1/options.proto` を import するので、`buf` や `protoc` の入力にするには `ghcr.io/pj-hoakari/protoc-gen-authz-go-proto` も同じディレクトリに展開する
