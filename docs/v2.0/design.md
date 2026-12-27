# data-pool V2.0 · 统一数据池详细设计

[本仓目录](README.md) · [接口契约](interfaces.md) · [数据结构](models.md)

Data Pool 是每个节点独立运行的数据池服务。业务进程通过 DataSDK 写入或读取对象。数据池把内容存到共享 MinIO，写成功后只通知本机的调度器。由哪个函数处理、在哪台节点执行，都由调度器决定。

## 1. 业务用例与边界

```mermaid
flowchart TD
R[业务 Runtime] --> W([写入已登记对象])
R --> G([按引用读取对象])
N[本地调度器] --> S([订阅对象就绪事件])
W --> S
O[运维] --> D([配置回收与核查失败])
G --> M[(统一对象存储)]
W --> M
```

*业务进程读写对象，本地调度器订阅就绪事件，运维人员负责回收和故障核查。*

`cmd/data-pool` 在独立 Pod 中运行。`pkg/datasdk` 在业务进程中通过本机 Unix 域套接字（UDS）访问它。所有节点使用同一个 MinIO 服务、应用桶及前缀。只有 Pool 持有存储凭据。移除 pkg/datapool 的 memfd、Arena、First Fit、本机引用索引、Pool Epoch 寻址及 Owner 续租协议。对象存活由固定 TTL 控制。业务 SO 留在 Runtime。

## 2. 内部软件架构

```mermaid
flowchart TD
SDK[DataSDK] <-->|本机 UDS| IPC[Pool Server]
IPC --> P[写入与映射]
IPC --> G[读取与校验]
P --> E[本机事件订阅]
P --> I[Store]
G --> I
R[回收扫描器] --> I
I --> M[(MinIO)]
```

*读写请求通过本机 UDS 进入 Pool。只有写入路径会触发事件。*

## 3–5. 写入一个 Go 对象后，其他节点怎样找到它

SDK 把 Go 对象转成 JSON。数据池为它分配唯一的桶内路径，把桶名、路径和对象类型作为 `ObjRef` 返回。其他节点的业务进程把这个引用交给自己的数据池，就能访问同一份内容。

```mermaid
classDiagram
DataSDK --> Server
Server --> Store
Store <|.. MinIOStore
class Store {
<<interface>>
Put()
Get()
List()
Delete()
}
MinIOStore --> MinIOClient
```

*读写和回收共用 Store 接口，MinIO 客户端由存储适配器封装。*

```mermaid
flowchart TD
A[具名 Go 结构体] --> B[编码为 JSON 字节]
B --> C[UDS 帧的 data 字段]
C --> D[还原原始字节]
D --> E[应用前缀 类型 UUID]
E --> F[桶内不可变键]
F --> G[返回 ObjRef]
G --> H[其他节点按相同桶和键读取]
```

*对象序列化后写入唯一键，任意节点都能凭同一份 ObjRef 读取它。*

应用名与桶由配置关联。ObjRef.type 校验业务类型，不能代替 EventDTO.type。元数据和业务 JSON 属于同一个对象。节点本地只缓存连接和订阅状态。

## 6. Put 写入

同一条订阅连接每次只能等待一条事件的确认。开始写对象前，数据池先检查能否发送新通知。若还在等上一条回复，本次请求直接返回 `EVENT_BACKPRESSURE`，不会写入 MinIO。

```mermaid
flowchart TD
W[校验输入和订阅连接] --> P{能发送下一条通知吗}
P -->|否| B[拒绝本次写入]
P -->|是| M[上传对象]
M --> O{写入确认}
O -->|成功| E[构建并发送一次 EVENT]
O -->|明确失败| R[返回存储错误]
O -->|未知| U[COMMIT_UNKNOWN]
E --> A{ACK 有效}
A -->|是| K[返回引用]
A -->|否| N[返回引用与 NotifyError]
```

*数据池先确认可以发送通知，再上传对象。对象已写入但通知失败时，调用方仍能拿到引用。*

```mermaid
sequenceDiagram
participant S as SDK
participant P as Pool
participant M as MinIO
participant N as Scheduler
S->>P: PUT_OBJECT
P->>M: PutObject
M-->>P: 确认存储
P->>N: EVENT
N-->>P: EVENT_ACK
P-->>S: Committed 与 Notified
```

*Put 分两次确认，先由 MinIO 确认存储，再由调度器确认已接收事件。*

1. SDK 从当前执行上下文取得 Source，序列化已登记具名 Go 结构体。Pool 校验来源、应用、类型、大小及订阅状态。为本次写入保留发送通知的位置。
2. 按应用前缀、对象类型和新 UUID 生成不可变键。通过 Store.Put 写入 JSON 字节和对象元数据。失败或状态不明不得生成成功事件。状态不明可用已知键和 request_id 核查，禁止盲目再次 Put。
3. 存储确认后，只由写入节点按 objects 规则生成 EventDTO，通过 UDS 向本机调度器发送一次，由 Event Actor 接收。核对订阅连接、request_id、应用、类别、事件类型和完整引用。默认等 500 ms。允许下一次写入发送通知，返回提交及通知状态。
4. 收到拒绝、超时或断连，保留对象并返回 NotifyError。事件 ACK 可能丢失，禁止自动重投。存储成功与通知之间进程崩溃会留下无事件对象，依靠清理任务回收。样机不承诺事务性事件投递。

## 7. Get 读取

调用方提供对象引用和接收结果的变量 `dst`。读失败时，SDK 保留变量原来的值，避免业务误用未读完的数据。

```mermaid
flowchart TD
A[校验 dst 类型和引用] --> B{应用范围合法}
B -->|否| F[拒绝访问]
B -->|是| C[读元数据和对象]
C --> D{类型 长度 TTL 有效}
D -->|否| E[返回错误且不写 dst]
D -->|是| G[临时解码后赋值]
```

*类型、长度和有效期都通过校验后，SDK 才把解码结果写入调用方变量。*

任一节点的 SDK 交给本地 Pool。先校验桶、前缀、类型及键格式，再从 MinIO 读取元数据和完整内容，限定读取长度，检查读取及关闭异常。校验实际长度、对象类型和到期时间。SDK 将完整 JSON 解码到临时同类型变量，成功再赋给调用方。Get 不触发事件，不刷新 TTL。

## 8. 跨节点读写

```mermaid
sequenceDiagram
participant P as A 的数据池
participant M as 共享 MinIO
participant S as 两端调度器
participant R as B 的业务进程
participant Q as B 的数据池
P->>M: 写入输入对象
M-->>P: 确认存储
P->>S: 通知 A 的调度器
S->>R: A 转给 B，由 B 下发任务和引用
R->>Q: Get 输入引用
Q->>M: 按同一个桶和键读取
M-->>Q: 返回对象内容
Q-->>R: 返回输入
R->>Q: Put 结果对象
Q->>M: 写入新的结果对象
M-->>Q: 确认存储
Q->>S: 只通知 B 的调度器
```

*A、B 的数据池不互相传输对象。两个节点的调度器传递任务和引用，业务进程通过各自的本地数据池读写共享存储。*

## 9–10. 数据池怎样决定发哪条事件

数据池在自己的 Pod 中读取 `app.json` 的 `objects`。例如写入 `SessionDataA` 就生成 `task / data-a-ready`。调度器 Pod 收到后，才用 `functions` 查找 `TaskA`。

```mermaid
flowchart TD
I[SessionDataA] --> A[task / data-a-ready]
O[ResultDataB] --> B[actor / data-b-ready]
A --> P[本地唯一订阅]
B --> P
P --> N[Event Actor]
```

*输入和结果映射到不同事件，共用写入节点的同一条订阅连接。*

```mermaid
sequenceDiagram
participant N as 调度器
participant P as Pool
participant S as SDK
N->>P: SUBSCRIBE_EVENTS 校验应用摘要
P-->>N: 建立订阅
S->>P: Put 提交对象
P->>P: 确认 MinIO 已写入
P->>N: EventDTO
alt 调度器确认接收事件
N-->>P: EVENT_ACK accepted
P-->>S: 引用与成功
else ACK 超时或拒绝
P-->>S: 引用与 NotifyError
end
```

*调度器拒绝事件或 ACK 超时时，Pool 返回已写入的引用和 NotifyError。*

不广播存储事件。Pool 不解析函数调用顺序，触发规则见 [触发管理](https://github.com/10wvw01/node-scheduler/blob/feature/v2.0/docs/v2.0/03-trigger.md)。

## 11. 对象多久以后不能读取，什么时候删除

TTL 是对象从写入起允许读取的时长。假设 TTL 为一小时，10 点写入的对象从 11 点开始拒绝新读取。清理程序再等待一段时间，给正在进行的读取留出时间。

```mermaid
stateDiagram-v2
[*] --> Uploading
Uploading --> Stored: 存储确认
Stored --> Notified: 收到 ACK
Stored --> Unconfirmed: 通知失败
Stored --> Expired: 进程中断后到期
Notified --> Expired: TTL 到期
Unconfirmed --> Expired: TTL 到期
Expired --> Deleted: 超过保护窗口且删除成功
Deleted --> [*]
```

*对象是否收到通知确认都不影响到期时间。过期后先停止读取，再延迟删除。*

样机指定一个节点启用清理扫描。按应用前缀分页列举，仅处理带本协议元数据的对象。以存储端最后修改时间加写入时记录的 TTL 确定到期。到期后拒绝新读，扫描器延迟一个保护窗口再删除，重复删除按幂等处理。失败下轮重试。清理节点不可用时可迁移清理角色，存储占用会暂时增加。

部署时校验 TTL 大于从首次 Put 到最后回调读取的最大预算加时钟偏差余量，保护窗口覆盖最长读取。超预算任务可能读到 OBJECT_EXPIRED。固定 TTL 不跟踪跨节点持有关系。指标至少包括提交数、通知失败数、读取错误、删除数、积压量及各阶段时延。

## 12. 写入报错后能否重新提交

```mermaid
flowchart TD
E[请求异常] --> Q{存储状态}
Q -->|尚未提交| R[等待上条通知结束或修正输入]
Q -->|不明| U[按 request_id 核查]
Q -->|确认存储| S[等待回调并检查事件记录]
U --> L[避免重复提交]
S --> L
```

*写入状态不明时按请求 ID 核查，已确认写入时优先检查事件和回调。*

每次操作结束都要允许后续请求继续发送通知，包括异常退出和主动取消。部分 ACK 不当作完整 ACK，重连后拒绝前一订阅连接的旧响应。对象已提交时保留引用。

## 13. 启动和退出

加载 app.json，校验对象类型映射，按原始字节计算 SHA-256。检查 endpoint、桶、前缀、凭据和时限。桶由部署脚本初始化。MinIO 可读且订阅握手成功后开放写入。每节点仅一个本地 Scheduler 订阅，不启用 MinIO Bucket Notification。读已有对象无需依赖订阅在线。Pool 重启后从引用直接定位对象，原订阅必须重建。

```mermaid
flowchart TD
A[加载配置并探测 MinIO] --> B[启动 UDS 与订阅]
B --> C[允许 Put 并启动指定扫描器]
C --> D[退出时停止新写入]
D --> E[限时等待在途通知]
E --> F[取消扫描并关闭连接]
```

*Pool 退出时先停止新写入，等待在途通知，再关闭连接。*

退出不清空桶。扫描任务停止后下一轮从前缀重新开始，不能只依赖进程内游标。
