# data-pool V2.0 · MinIO 与数据池配置

[本仓目录](README.md) · [接口契约](interfaces.md) · [数据结构](models.md)

所有节点指向同一套 MinIO，使用相同的桶和应用前缀。只有一个节点负责删除过期对象。配置中的事件确认超时只决定等待调度器多久。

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

## 分发与校验

```mermaid
flowchart TD
D[部署清单] --> A[全节点一致的桶与应用前缀]
D --> B[单节点清理开关]
D --> C[每节点本机 IPC_DIR]
K[Secret] --> P[Pool 进程]
A --> P
B --> P
C --> P
```

*所有节点共享桶和应用前缀，只有指定的 Pool 执行清理。存储凭据仅交给 Pool。*

| 参数 | 单位与约束 | 修改影响 |
|---|---|---|
| endpoint / use_tls | 主机与端口、布尔值 | 必须匹配同一服务和信任配置 |
| bucket / prefix | 预建桶和应用独占前缀 | 改动会使旧引用不再通过范围校验 |
| ttl_seconds | 秒，写入元数据 | 只影响新写对象 |
| cleanup_enabled | 布尔 | 一个应用前缀只指定一个扫描者 |
| scan_interval_seconds | 正整数秒 | 删除可能晚于逻辑过期 |
| delete_grace_seconds | 秒 | 至少覆盖一次读取的最长时间和时钟偏差 |
| event_ack_timeout_ms | 毫秒 | 只约束通知，不约束任务执行 |

建议使用 DATA_POOL_CONFIG_PATH 指向本配置。凭据以部署 Secret 文件挂载，不进入 app.json。启动时拒绝 TTL 小于等于从首次写入到最后一次回调读取的最长时间加时钟偏差的配置。跨节点需同步时钟。
