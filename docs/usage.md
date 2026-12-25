# data-pool V1.0 · 使用说明

[仓库首页](../README.md) · [概要设计](overview.md) · [详细设计](design.md) · [使用说明](usage.md)

## 1. 构建与测试

在 data-pool 仓库根目录执行。使用 Linux amd64、Go 1.24.13、gcc 和 make，系统需支持 memfd、mmap 与 UDS。

```bash
export GOWORK=off CGO_ENABLED=1
go mod verify
make build
make vet
make test
```

构建输出为 `build/data-pool`。快速检查分配及回收可执行下列测试。完整测试另含真实 Socket 和竞态检测。

```bash
go test -count=1 ./tests/datapool -run 'Test(AllocatorOwners|ConcurrentLifecycle|SlidingRetentionAndLease)$'
```

## 2. 启动数据池

假设 node-scheduler 与本仓同级。单独启动仅适合调试 Pool。验证事件通知还要启动 Node，完整业务流程使用 [business 联调入口](https://github.com/10wvw01/business/blob/main/docs/usage.md)。

```bash
export IPC_DIR="${XDG_RUNTIME_DIR:-/tmp}/pheromone-$UID"
export APP_CONFIG_PATH="$PWD/../node-scheduler/config/app.json"
test -r "$APP_CONFIG_PATH" || exit 1
install -d -m 0700 "$IPC_DIR" "$IPC_DIR/runtime"
./build/data-pool
```

看到 pool_epoch、config_sha256 和 listen 后，按 [Node 使用说明](https://github.com/10wvw01/node-scheduler/blob/main/docs/usage.md) 在另一终端启动调度器。确认 Node 输出 subscribed 后再提交业务。Ctrl+C 停止 Pool 会丢失内存对象。

## 3. 在业务代码中读写

以下函数可以放在 business 包中，复用其 SessionDataA 定义。sdk 由 Runtime 提供。示例会触发真实下游任务，勿将它当成无副作用的探活请求。

```go
import "github.com/10wvw01/data-pool/pkg/datasdk"

func ReadBack(sdk *datasdk.DataSDK, in SessionDataA) (SessionDataA, error) {
    ref, err := sdk.Put(in)
    if err != nil {
        return SessionDataA{}, err
    }
    var out SessionDataA
    err = sdk.Get(&ref, &out)
    return out, err
}
```

调用方可用 `errors.As` 提取 `*datasdk.NotifyError`，从其 ObjRef 字段找回已提交的引用。完整示例见 [业务 TaskA](https://github.com/10wvw01/business/blob/main/plugin/main.go)。

## 4. 常用配置和诊断

| 环境变量 | 服务默认值 | 设置位置 |
|---|---|---|
| DATA_POOL_CAPACITY | 536870912 字节 | Pool，包含映射头部 |
| MAX_OBJECT_SIZE | 16777216 字节 | 客户端和 Pool 保持一致 |
| MAX_CONTROL_FRAME / MAX_FRAME_SIZE | 1 MiB / 24 MiB | 通信各端 |
| OBJECT_RETENTION_TTL | 5m | Pool，K3s 样例覆盖为 30s |
| OBJECT_REAPER_INTERVAL | 1s | Pool |
| EVENT_ACK_TIMEOUT / SDK_OPERATION_TIMEOUT | 500ms / 3s | 事件超时必须小于 SDK 超时 |
| DATAPOOL_SOCKET | IPC_DIR 下的 datapool.sock | 所有连接方 |

在 K3s 主机查看统计。

```bash
sudo k3s kubectl -n pheromone-v100 logs deploy/pool --tail=20
```

- pressure 增长时检查 pending、Node 订阅及响应时延。notify_errors 增长时检查事件确认和配置摘要。
- full 增长时比较 largest 与对齐后申请长度。free 是总空闲量，可能由多个不相邻的块构成。
- 停止写入后，先观察 owners，再等待 TTL 和扫描周期。若 owners 已归零而 used 仍大于零，检查最近一次 Get 是否续期。回收后确认 objects 和 used 归零、reclaimed 增长。
