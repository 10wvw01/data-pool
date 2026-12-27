# data-pool V2.0 设计

[V2.0 文档目录](docs/v2.0/README.md) · [详细设计](docs/v2.0/design.md) · [接口契约](docs/v2.0/interfaces.md) · [数据结构定义](docs/v2.0/models.md)

[node-scheduler V2.0](https://github.com/10wvw01/node-scheduler/tree/feature/v2.0/docs/v2.0) · [business V2.0](https://github.com/10wvw01/business/tree/feature/v2.0/docs/v2.0)

本分支当前仅提交设计文档。以下构建和运行说明对应 V1.0。

---

# data-pool V1.0

[概要设计](docs/overview.md) · [详细设计](docs/design.md) · [使用说明](docs/usage.md)

基于 Pheromone-mini e5f662eb99742148158d8026b299b164f43853a9。Linux amd64，Go 1.24.13，CGO，gcc。使用 make build、make vet、make test。测试需要允许本地 Unix Socket 和 memfd。

## 数据面

- cmd/data-pool 独占 memfd 共享内存和 First Fit 分配器。数据不落盘，重启后引用失效。
- pkg/datasdk 对外提供 Put(obj) 和 Get(ref, &dst)。对象通过 UDS 传输，只有数据池进程映射 Arena。收到 NotifyError 时对象已经提交，事件确认失败，不能直接重复 Put。
- pkg/datapool 管理引用、Owner、TTL 和单槽事件订阅。Node 使用控制协议保留和释放对象，不读取对象内容。

## 配置与联调

APP_CONFIG_PATH 指向 node-scheduler/config/app.json 的只读部署副本。IPC_DIR 指向三进程共享的 UDS 目录。Node 和 Pool 校验同一配置摘要。依赖的 common 模块由 node-scheduler 仓库独立发布。完整构建和 K3s 测试见 [business](https://github.com/10wvw01/business)。
