# data-pool V2.0 数据结构定义

[详细设计](design.md) · [接口契约](interfaces.md) · [数据结构定义](models.md)

设计基线为 main 的 f7e8ca9d。本文描述 V2.0 目标行为，现有 V1.0 程序尚未实现。

## 三仓共享定义

以 node-scheduler/common/model 和 common/ipc 为共享类型发布位置。下列为 V2.0 目标类型。字段按表中顺序对应 snake_case 线名，标识符为非空字符串。

```go
type ObjRef struct {
    Bucket string    // bucket
    ObjectKey string // object_key
    Type string      // type，登记的 Go 类型名
}
type NodeRef struct {
    NodeID string // node_id
    Epoch string  // epoch，Scheduler 启动 UUID
}
type SourceContext struct {
    Node NodeRef     // node
    RuntimeID string // runtime_id
    ProcessID string // process_id，注册身份，非 Linux PID
}
type EventDTO struct {
    AppName string       // app_name
    Category string      // category
    Type string          // type，语义事件名
    Objs []ObjRef        // objs
    Source SourceContext // source
}
```

- Source 始终指向最初发起业务请求的 Runtime。每次 Put 生成一个对象，对应事件的 objs 长度为 1。由同一事件派生的任务共享引用，各自有唯一 TaskID。
- ObjRef 的三元组在各节点含义相同。移除旧 ID 寻址和 EventDTO.pool_epoch 校验。禁止把节点 Epoch 拼进对象键。Source 替代旧线协议的单独来源 PID，业务 API 兼容字段由 Runtime 映射。
- 示例引用为 `{"bucket":"smf-demo","object_key":"smf-demo/SessionDataA/550e8400-e29b-41d4-a716-446655440000","type":"SessionDataA"}`。

## 本地协议载荷

```go
type PutObjectRequest struct {
    ObjectType string       // object_type
    Source SourceContext    // source
    Data []byte             // data
}
type PutObjectResponse struct {
    ObjRef *ObjRef // obj_ref
    Committed bool // committed
    Notified bool  // notified
}
type GetObjectRequest struct { ObjRef ObjRef }
type GetObjectResponse struct {
    ObjectType string
    Data []byte
}
type EventAck struct {
    Category, Type string
    ObjRef ObjRef
    Accepted bool
    Code string
}
type Metadata struct {
    AppName, ObjectType, RequestID string
    SizeBytes, TTLSeconds int64
    LastModified time.Time
}
type Page struct { Items []ObjRef; Next string }
```

app_name 和 request_id 统一在 IPCEnvelope，去掉旧载荷中的重复字段。data 在 UDS JSON 中为 Base64，在 MinIO 中为原始 JSON 字节。存储自定义元数据 app_name、object_type、request_id、ttl_seconds，SizeBytes 和 LastModified 从存储响应读取。每次新写入使用唯一键，不覆盖。

## 配置示例

```json
{
  "endpoint": "minio.internal:9000",
  "use_tls": true,
  "bucket": "smf-demo",
  "prefix": "smf-demo/",
  "ttl_seconds": 3600,
  "cleanup_enabled": true,
  "scan_interval_seconds": 60,
  "delete_grace_seconds": 30,
  "event_ack_timeout_ms": 500
}
```

样例数值可调。仅清理节点启用 cleanup_enabled。凭据通过部署 Secret 注入。对象键必须精确符合 prefix + 已登记类型 + "/" + UUID，拒绝其它前缀、路径穿越与类型不一致。TTL、扫描周期和超时必须为正。所有节点使用一致的应用存储配置，禁止向日志打印对象正文或凭据。
