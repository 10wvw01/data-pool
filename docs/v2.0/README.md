# V2.0 · 统一数据池设计目录

本目录为目标设计。当前程序基线为 V1.0，示例参数与验收条件供实现和测试使用。

先看[写入和读取](design.md)，了解数据池在什么时候通知调度器。若写入返回错误，用[接口契约](interfaces.md)判断对象是否已经存入 MinIO，再检查[对象有效期和清理配置](configuration.md)。

## 本仓文档

- [统一数据池详细设计](design.md)
- [接口契约](interfaces.md)
- [存储数据结构](models.md)
- [MinIO 与数据池配置](configuration.md)

## 三仓联读

[系统总体设计](https://github.com/10wvw01/node-scheduler/blob/feature/v2.0/docs/v2.0/architecture.md) · [统一数据池](https://github.com/10wvw01/data-pool/blob/feature/v2.0/docs/v2.0/README.md) · [业务与联合验收](https://github.com/10wvw01/business/blob/feature/v2.0/docs/v2.0/README.md)
