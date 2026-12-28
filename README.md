# Data Pool V2.1

使用 Go 1.24.13 运行 make build、make test 和 make vet。设置 APP_CONFIG_PATH、DATA_POOL_CONFIG_PATH、IPC_DIR 与 MinIO 凭据 MINIO_ACCESS_KEY、MINIO_SECRET_KEY。全节点共享预建桶和独占应用前缀，仅一个实例启用清理。应用级 CALLBACK_BUDGET 默认 5s，CLOCK_SKEW 默认 1s。详见 [存储配置](docs/v2.0/configuration.md) 和 [K3s 部署](https://github.com/10wvw01/business/tree/feature/v2.1-implementation/scripts/v21)。

Put 返回引用和 NotifyError 时保留引用，等待业务结果并核对 request_id。COMMIT_UNKNOWN 需要核查存储记录。两种情况都禁止盲目重复 Put。Get 按固定 TTL 读取并在完整解码后更新目标变量。

真实 MinIO 测试使用 TEST_MINIO 指定的本地 HTTP 测试端点和上述凭据，执行 `go test -count=1 -v ./pkg/datapool`。使用隔离测试服务，测试会在 yunhe-test 桶内创建独立 UUID 前缀并验证回收。未配置 TEST_MINIO 时跳过该项。

# data-pool V2.0 设计

[V2.0 文档目录](docs/v2.0/README.md) · [详细设计](docs/v2.0/design.md) · [接口契约](docs/v2.0/interfaces.md) · [数据结构定义](docs/v2.0/models.md)

[node-scheduler V2.0](https://github.com/10wvw01/node-scheduler/tree/feature/v2.0/docs/v2.0) · [business V2.0](https://github.com/10wvw01/business/tree/feature/v2.0/docs/v2.0)
