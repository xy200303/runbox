---
icon: Network
title: 集群与 Worker 直连
description: 部署 Controller 和多个 Worker，使用固定 Join Token 注册。SDK 缓存路由并直接上传、下载和执行命令。
---

## 数据如何流动

每个身份归属一个 Worker。SDK 第一次请求时携带业务 Token、身份和可选命名空间调用 Controller 的 `POST /v1/routes/resolve`。随后文件、命令、后台任务、会话、终端和 MCP 直接访问该 Worker。路由 Token 最长有效 15 分钟。

```python
import os
from runbox import Client

with Client("https://control.example.com", os.environ["RUNBOX_TOKEN"],
            "alice", namespace="acme", cluster=True) as client:
    with open("report.tex", "rb") as source:
        client.upload_stream("project/report.tex", source)
    print(client.exec("wc -c project/report.tex")["stdout"])
```

Go 配置 `Cluster: true`，Node.js 配置 `cluster: true`。写入或命令丢失响应时，先查询执行结果再决定是否重试。

## 加入节点

1. Controller 独占 PostgreSQL、Redis 和持久状态卷。配置 HTTPS 地址、业务和管理 Token，以及首次启动所需的 `RUNBOX_JOIN_KEY`。可选择固定 `RUNBOX_JOIN_TOKEN`。
2. 打开[控制台](/guide/operations)的集群节点页，生成加入命令。`RUNBOX_CONTROLLER_URL` 指向控制面，`RUNBOX_ADVERTISE_URL` 填写 SDK 可以访问的 Worker HTTPS 源地址。
3. 每个 Worker 使用独立的持久卷。首次加入通过环境变量传 Join Token。轮换只影响后续注册。人工批准后，健康节点开始接收身份。

## 迁移与恢复

先排空，暂停原有请求，停止源节点，并确认它已失去写权限。离线迁移或恢复整卷，保留标记、SQLite 和 UID。等待租约到期至少 5 秒，在节点页核对原卷标识和目标地址，签发一次性恢复凭据。目标 Worker 用 `RUNBOX_RESTORE_TOKEN` 替换 Join Token 启动，恢复后移除该变量。核对数据和策略回执后再恢复调度。

[完整部署和恢复步骤](https://github.com/xy200303/runbox/blob/main/docs/cluster-v0.4.0.zh-CN.md)
