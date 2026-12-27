# data-pool V2.0 · 存储数据结构

[本仓目录](README.md) · [接口契约](interfaces.md) · [数据结构](models.md)

共享类型 [ObjRef、SourceContext、EventDTO](https://github.com/10wvw01/node-scheduler/blob/feature/v2.0/docs/v2.0/models.md) 由 node-scheduler/common 发布。以下只列本仓拥有的类型和使用约束。

写入、读取和事件确认用同一份对象引用关联。数据池还保存对象大小、写入时间和有效期，用来检查读取是否完整、对象是否已经过期。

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

```mermaid
classDiagram
PutObjectRequest --> SourceContext
PutObjectResponse --> ObjRef
GetObjectRequest --> ObjRef
EventDTO --> ObjRef
EventAck --> ObjRef
Page --> ObjRef
Metadata --> ObjRef : 对应同一存储键
```

*写入响应、读取请求和事件确认通过同一份 ObjRef 关联到存储对象。*

## 字段约束与生命周期

| 数据 | 生成方 → 消费方 | 必填与时效 |
|---|---|---|
| Request 的 object_type、source、data | SDK → Pool | 类型已登记，source 保留来源身份，data 是 JSON 字节 |
| Response 的 obj_ref | Pool → SDK | 确认存储时必填，失败无引用，未知使用错误帧 |
| Metadata | 写入 Pool → 任意读取节点与扫描器 | SizeBytes 非负，TTLSeconds 正整数，LastModified 来自存储端 |
| EventAck | 调度器 → 数据池订阅连接 | 同一连接和 request_id，仅匹配当前事件，拒绝时 code 必填 |
| Page | 存储适配器 → 清理线程 | Items 可空，Next 只用于当前遍历 |

## GET_OBJECT 示例

```json
{
  "version": "2.0",
  "type": "GET_OBJECT",
  "request_id": "812fcb6c-fdd3-448c-93d1-35036cc88614",
  "app_name": "smf-demo",
  "payload": {
    "obj_ref": {
      "bucket": "smf-demo",
      "object_key": "smf-demo/SessionDataA/550e8400-e29b-41d4-a716-446655440000",
      "type": "SessionDataA"
    }
  }
}
```

对象键不包含节点地址。扫描算法与可调整参数见 [配置](configuration.md)。
