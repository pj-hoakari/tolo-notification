# Notification 入出力仕様

package: `tolo.notification.v1`
実現するコンテキスト: operation_context.md（支援機構。独立コンテキストにしない）
役割: 閉じているデバイスへの FCM プッシュ通知（メッセージ・提案の到着を伝える）

## RPC 一覧

| RPC | 説明（ユビキタス言語） | 呼び出し元 | 認可 | 関連ドメインイベント |
|---|---|---|---|---|
| SendPush | 閉デバイスへのプッシュ依頼を受け、FCM でプッシュ通知を送る | Operation | サービス間（token_use=service） | PushNotificationSent／PushNotificationFailed |
| RegisterDeviceToken | デバイスの FCM トークンを登録・更新する（アプリ起動時等） | スタッフアプリ | `tenant_access` + tenant.read（デバイスはイベント横断のため tenant 文脈。操作対象は JWT の sub と一致する自デバイスのみであり、スタッフ role でも行える必要があるため read で許容） | （管理のみ） |
| UnregisterDeviceToken | デバイスの FCM トークンを失効させる（ログアウト等） | スタッフアプリ | 同上 | （管理のみ） |

## 参考 proto 定義

```proto
syntax = "proto3";
package tolo.notification.v1;

service NotificationService {
  rpc SendPush(SendPushRequest) returns (SendPushResponse);
}

service DeviceTokenService {
  rpc RegisterDeviceToken(RegisterDeviceTokenRequest) returns (RegisterDeviceTokenResponse);
  rpc UnregisterDeviceToken(UnregisterDeviceTokenRequest) returns (UnregisterDeviceTokenResponse);
}

message RegisterDeviceTokenRequest {
  string device_id = 1;
  string fcm_token = 2;  // user_id は JWT の sub から取得
}
message RegisterDeviceTokenResponse {}
message UnregisterDeviceTokenRequest {
  string device_id = 1;
}
message UnregisterDeviceTokenResponse {}

message SendPushRequest {
  string event_id = 1;
  repeated string recipient_user_ids = 2;  // 接続状態が閉のスタッフ
  PushMessage message = 3;
  string tenant_id = 4;  // 必須。event_id の属するテナント
}

// 通知はメッセージ・提案の「到着」を伝える（本文の詳細はアプリを開いて Realtime／参照系で取得）
message PushMessage {
  string title = 1;
  string body = 2;
  map<string, string> data = 3;  // アプリ内遷移用（kind、event_id 等）
}

message SendPushResponse {
  repeated PushResult results = 1;
}
message PushResult {
  string user_id = 1;
  string device_id = 2;
  PushStatus status = 3;
  string failure_reason = 4;
}
enum PushStatus {
  PUSH_STATUS_UNSPECIFIED = 0;
  PUSH_STATUS_SENT = 1;
  PUSH_STATUS_FAILED = 2;
}
```

## 補足

- デバイストークンの管理 RPC は本サービスが持つ（FCM の詳細を本サービスに隠蔽する）
- SendPush は対象のテナントとイベントをリクエストの `tenant_id` と `event_id` で受け取る（ADR-0040）
  `tenant_id` か `event_id` が空の要求は `invalid_argument` を返す。クレームに `tenant_id`／`event_id` があればリクエストと突合し、不一致は `permission_denied` を返す
  Operation がマシン起点の `token_use=service` で呼ぶときはクレームを持たず、突合できない。この場合は境界の強制を要さないメソッドとし（service_gateway.md の「サービス側の検証規約」、ADR-0102）、`event_id` が `tenant_id` に属するかを確かめずに、`tenant_id` のテナントで登録されたデバイスだけへ送る
- 再送はしない。通知は到着を伝えるベストエフォートの補助機構であり、
  本文は Realtime の FetchDeliveries・参照系 API で必ず取得できる。失敗は応答の `results` で Operation へ返すだけである
