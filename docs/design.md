# data-pool V1.0 · 详细设计

[仓库首页](../README.md) · [概要设计](overview.md) · [详细设计](design.md) · [使用说明](usage.md)

## 1. 接口与传输

[DataSDK](../pkg/datasdk/datasdk.go) 提供 `Put(obj any) (ObjRef, error)`、`Get(ref *ObjRef, dst any) error`。Runtime 通过 [New](../pkg/datasdk/client.go) 注入上下文、配置、应用名和来源 ProcessID。Put 接收具名结构体或其非空指针。Get 需要指向同名具名结构体的非空指针。名称来自 Go 反射的类型名，不含包路径。

[公共 IPC](https://github.com/10wvw01/node-scheduler/blob/main/common/ipc/ipc.go) 用四字节大端长度加 JSON 帧。普通帧受控制帧限制，PUT_OBJECT 和 GET_OBJECT_RESP 可使用较大帧。对象先编码为 JSON，再作为字节字段放入协议，容量规划要计入外层编码开销。

| 请求 | 校验或返回值 |
|---|---|
| DP_HELLO / DP_HEARTBEAT | 应用名、池 Epoch、摘要及就绪状态，首次 HELLO 可不带应用名 |
| SUBSCRIBE_EVENTS | 配置摘要一致后建立事件订阅 |
| PUT_OBJECT | 校验请求 ID、应用、来源和数据长度，返回 ObjRef、Committed、Notified |
| GET_OBJECT | 校验请求 ID、应用和 ObjRef，返回类型与有效负载 |
| OBJECT_RETAIN / OBJECT_RELEASE | 仅接受具有非空 ID 的 TASK 或 MESSAGE 持有者 |

## 2. 写入与通知不是同一个完成点

[Server.put](../pkg/datapool/server.go) 先查 objects，再调用 reserve，随后 Store、构造 EventDTO、等待 ACK，最后释放 EVENT 持有和通知槽。

| 结果 | 本次写入状态 | 应用动作 |
|---|---|---|
| OBJECT_TYPE_NOT_REGISTERED | 未存储 | 检查类型名与 app.json |
| EVENT_BACKPRESSURE | 未存储 | 检查订阅和并发，降低写入速率 |
| POOL_FULL | 未存储 | 检查最大空闲块及持有者 |
| 返回非空引用和 NotifyError | 已存储，通知未确认 | 记录引用与会话，核对下游，禁止盲目重复 Put |
| 返回引用且无错误 | 存储和事件确认完成 | 另行检查任务或消息结果 |
| RPC 超时或断连且未收到完整响应 | 提交状态可能未知 | 结合请求日志核查，不能推定未提交 |

[ackReadable](../pkg/datapool/ack_linux.go) 用 MSG_PEEK 查看帧头，用 TIOCINQ 判断字节是否齐全。上一条 ACK 已完整抵达或正在校验时，后继 Put 可等该槽释放后再次竞争。仅收到半帧时不排队等待。校验 ACK 时必须匹配事件类型、应用和 ObjRef。默认等待 500 ms，缺失或错误不会自动重投。

## 3. Arena 布局与寻址

[Open](../pkg/datapool/arena.go) 调用 memfd_create、ftruncate、mmap(MAP_SHARED)，映射成功后关闭原 fd，Close 时 munmap。映射头部为小端序。

| 偏移（字节） | 内容 |
|---|---|
| 0–7 | 兼容标识 PM150SHM，沿用拆分前格式 |
| 8–15 | 布局版本、头长度，各 4 字节 |
| 16–31 | 容量、已用字节数，各 8 字节 |
| 32–47 | 16 字节池 Epoch |
| 48–63 | 创建时间戳和保留空间 |
| 64 起 | 对象数据，按 8 字节对齐 |

Store 在锁内按 First Fit 选择第一个足够大的空闲块。假设首个对象编码后 13 字节，占用 16 字节，下一块从偏移 80 开始。索引保存在进程内，记录偏移、分配长度、实际长度、到期时间及持有者。

ObjRef.ID 为 64 个十六进制字符，前 32 个为池 Epoch，后 32 个为随机 ID。Read 先做格式检查，再校验 Epoch、索引、类型、边界，刷新 TTL 并复制实际长度的数据。旧池引用返回 OBJECT_EXPIRED，同一池已回收的引用返回 OBJECT_NOT_FOUND。

## 4. 持有和回收

每次存储创建 EVENT 持有，通知结束显式释放。Node 在暂存时以 TASK 或 MESSAGE 加 ID 申请租期，续租保留较晚截止时间。Reap 先删除已过期的有限租约，再清理持有者为空且 TTL 已到的对象，清零数据、删除索引、排序并合并相邻空闲块。TTL 到期至回收扫描之间存在时间差。

验证入口见 [arena_test.go](../tests/datapool/arena_test.go)，覆盖分配与持有、并发生命周期、订阅与 SDK、并发读写、滑动保留期和租约。
