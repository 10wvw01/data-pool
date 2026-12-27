# data-pool V2.0 接口契约

[详细设计](design.md) · [接口契约](interfaces.md) · [数据结构定义](models.md)

设计基线为 main 的 f7e8ca9d。本文描述 V2.0 目标行为，现有 V1.0 程序尚未实现。

## 业务与存储接口

```go
func (s *DataSDK) Put(obj any) (ObjRef, error)
func (s *DataSDK) Get(ref *ObjRef, dst any) error
type Store interface {
    Put(context.Context, ObjRef, []byte, Metadata) error
    Get(context.Context, ObjRef) ([]byte, Metadata, error)
    List(context.Context, string, string) (Page, error)
    Delete(context.Context, ObjRef) error
}
```

Put 接受具名结构体或非空指针，Get 的 dst 必须是同名结构体的可写非空指针。List 接受前缀和分页游标，空 Next 表示结束。MinIO 适配器封装 PutObject、GetObject、对象元数据查询、列举和 RemoveObject，SDK 不暴露 MinIO 类型。

## UDS 契约

复用 common/ipc 的四字节大端长度加 JSON 帧。version 为字符串 2.0。请求、响应、事件及 ACK 要求 request_id 对应，错误通过 error.code、error.message 返回。类型见 [数据结构](models.md)。

| 请求方向 | 输入 | 输出及成功条件 |
|---|---|---|
| Scheduler / Runtime → Pool，DP_HELLO | version，首次可省 app_name | app_name、config_digest、storage_ready、subscribed |
| Scheduler → Pool，SUBSCRIBE_EVENTS | app_name、config_digest | 匹配后独占订阅，冲突 ALREADY_SUBSCRIBED，摘要不同 CONFIG_MISMATCH |
| Scheduler → Pool，DP_HEARTBEAT | app_name | 同 HELLO，断开后重建订阅 |
| SDK → Pool，PUT_OBJECT | PutObjectRequest | PutObjectResponse，提交成功时必须返回 obj_ref |
| SDK → Pool，GET_OBJECT | GetObjectRequest | GetObjectResponse，返回类型和完整字节 |
| Pool → Scheduler，EVENT | EventDTO | EVENT_ACK 携带 EventAck，accepted 表示整批暂存完成 |

## 写入结果与调用方动作

| committed | notified | SDK 结果 | 调用方 |
|---|---|---|---|
| false | false | 无引用，INVALID_OBJECT、EVENT_BACKPRESSURE 或明确存储拒绝 | 修正输入或解除背压 |
| true | false | 有引用，NotifyError | 保留会话并核查下游，不重写对象 |
| true | true | 有引用，nil | 等待独立业务回调 |
| 未知 | 未知 | COMMIT_UNKNOWN 或传输断开 | 以 request_id 查询日志和存储记录，不推断未执行 |

COMMIT_UNKNOWN 使用错误帧，省略布尔结果。false/true 为协议错误。旧 OBJECT_RETAIN、OBJECT_RELEASE 退出 V2.0 调用链，旧协议连接返回 VERSION_MISMATCH。读取失败区分 INVALID_REF、TYPE_MISMATCH、OBJECT_NOT_FOUND、OBJECT_EXPIRED 和 STORAGE_UNAVAILABLE。更新 NotifyError.Error() 和日志，禁止引用已删除的 ObjRef.ID。
