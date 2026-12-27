# data-pool V2.0 · 统一数据池详细设计

[本仓目录](README.md) · [接口契约](interfaces.md) · [数据结构](models.md)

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

每节点保留 cmd/data-pool、pkg/datasdk 和 UDS。所有节点使用同一个 MinIO 服务、应用桶及前缀。只有 Pool 持有存储凭据。移除 pkg/datapool 的 memfd、Arena、First Fit、本机引用索引、Pool Epoch 寻址及 Owner 续租协议。对象存活由固定 TTL 控制。业务 SO 留在 Runtime。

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

## 3–5. 序列化、存储适配和寻址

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

```mermaid
flowchart TD
W[校验并申请通知槽] --> P{槽位可用}
P -->|否| B[未写入 返回背压]
P -->|是| M[上传对象]
M --> O{写入确认}
O -->|成功| E[构建并发送一次 EVENT]
O -->|明确失败| R[返回存储错误]
O -->|未知| U[COMMIT_UNKNOWN]
E --> A{ACK 有效}
A -->|是| K[返回引用]
A -->|否| N[返回引用与 NotifyError]
```

*Pool 先申请通知槽再上传。对象已写入但通知失败时，调用方仍能拿到引用。*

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

*Put 分两次确认，先由 MinIO 确认存储，再由调度器确认事件暂存。*

1. SDK 从当前执行上下文取得 Source，序列化已登记具名 Go 结构体。Pool 校验来源、应用、类型、大小及订阅状态。先占用本地通知槽，满则写入前拒绝。
2. 按应用前缀、对象类型和新 UUID 生成不可变键。通过 Store.Put 写入 JSON 字节和对象元数据。失败或状态不明不得生成成功事件。状态不明可用已知键和 request_id 核查，禁止盲目再次 Put。
3. 存储确认后，只由写入节点按 objects 规则生成 EventDTO，向本地 Event Actor 发送一次。核对订阅连接、request_id、应用、类别、事件类型和完整引用。默认等 500 ms。释放通知槽，返回提交及通知状态。
4. 收到拒绝、超时或断连，保留对象并返回 NotifyError。事件 ACK 可能丢失，禁止自动重投。存储成功与通知之间进程崩溃会留下无事件对象，依靠清理任务回收。样机不承诺事务性事件投递。

## 7. Get 读取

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
participant A as PoolA
participant M as MinIO
participant B as PoolB
participant R as RuntimeB
A->>M: 写入输入
M-->>A: 确认存储
A->>A: 事件触发后调度器转发引用
R->>B: GET_OBJECT 输入引用
B->>M: GetObject
M-->>B: 元数据与原始字节
B-->>R: 完整数据
R->>B: PUT_OBJECT 结果
B->>M: 新结果键
B->>B: 仅向 B 调度器发事件
```

*B 从共享存储读取 A 的输入，为结果生成新键，并只通知 B 的调度器。*

## 9–10. 类型映射和事件订阅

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
S->>P: Put 已存储
P->>N: EventDTO
alt 整批获准
N-->>P: EVENT_ACK accepted
P-->>S: 引用与成功
else ACK 超时或拒绝
P-->>S: 引用与 NotifyError
end
```

*调度器拒绝事件或 ACK 超时时，Pool 返回已写入的引用和 NotifyError。*

不广播存储事件。Pool 不解析函数调用顺序，触发规则见 [触发管理](https://github.com/10wvw01/node-scheduler/blob/feature/v2.0/docs/v2.0/03-trigger.md)。

## 11. TTL 与对象生命周期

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
## 12. 异常与背压

```mermaid
flowchart TD
E[请求异常] --> Q{存储状态}
Q -->|尚未提交| R[解除背压或修正输入]
Q -->|不明| U[按 request_id 核查]
Q -->|确认存储| S[等待回调并检查事件记录]
U --> L[避免重复提交]
S --> L
```

*写入状态不明时按请求 ID 核查，已确认写入时优先检查事件和回调。*

所有已经取得槽位的路径都要释放槽，包含异常和取消。部分 ACK 不当作完整 ACK，重连后拒绝前一订阅连接的旧响应。对象已提交时保留引用。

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
