# data-pool V1.0 · 概要设计

[仓库首页](../README.md) · [概要设计](overview.md) · [详细设计](design.md) · [使用说明](usage.md)

## 1. 数据存在哪里

V1.0 的数据池在单台 Linux 服务器上运行。Pool 进程创建并独占一块 memfd 映射，业务进程通过 DataSDK 和 Unix 域套接字（UDS）读写。跨进程传输包含序列化和复制。ObjRef 仅标识对象，不包含可解引用的指针。

| 组件 | 部署位置 | 负责内容 |
|---|---|---|
| [DataSDK](../pkg/datasdk/datasdk.go) | Business Runtime 与插件 | 校验 Go 对象、JSON 编解码、返回引用和错误 |
| [UDS 客户端](../pkg/datasdk/client.go) | 业务进程 | 绑定应用和来源身份、管理超时与响应校验 |
| [Server](../pkg/datapool/server.go) | Pool Pod | 协议处理、类型映射、订阅、通知、持有和定时回收 |
| [Arena](../pkg/datapool/arena.go) | Pool Pod | 分配连续空间、建立索引、读取副本、合并空闲块 |

## 2. 一次写入如何触发任务

```mermaid
sequenceDiagram
  participant B as Actor 或 Task
  participant S as DataSDK
  participant P as Pool
  participant N as Node
  B->>S: Put 具名结构体
  S->>P: PUT_OBJECT 携带 JSON 数据和来源
  P->>P: 匹配对象类型、预留通知槽、存储对象
  P->>N: EVENT_NOTIFY 携带事件和引用
  N->>P: OBJECT_RETAIN 持有下游输入
  P-->>N: 确认持有
  N-->>P: EVENT_ACK
  P-->>S: 返回提交和通知状态
  S-->>B: ObjRef 和错误
```

图中为命中规则的正常路径。[唯一配置](https://github.com/10wvw01/node-scheduler/blob/main/config/app.json) 由 Node 仓库维护。Pool 使用 objects 将 SessionDataA 映射为 task/data-a-ready，将 ResultDataB 映射为 actor/data-b-ready。具体目标函数、进程选择和执行由调度系统负责。

## 3. 生命周期和容量边界

- 每次成功存储生成新引用。引用可交给多个消费者，Owner 保护处理中对象，TTL 控制空闲保留时间。
- 通知槽一次只允许一项在途操作。压力大时调用方可能在存储前收到拒绝。对象已提交而事件未确认时，SDK 返回带引用的通知错误。
- Get 需要正确的对象类型和当前池有效引用。重启后映射和索引丢失，无法恢复旧对象。应用应保留独立的业务输入来源。
- 只在同一台服务器的可信进程之间共享 IPC 目录。V1.0 没有跨节点复制、持久化或自动事件重投。

要判断写入是否发生，参见 [详细设计](design.md) 第 2 节。启动和故障定位见 [使用说明](usage.md)。
