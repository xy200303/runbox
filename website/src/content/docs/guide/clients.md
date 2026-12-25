---
title: Client 与 AdminClient
icon: Blocks
description: 对照 Python、Node.js 和 Go 的客户端初始化示例，分清业务端口、Admin 端口、Token 和身份。
---

## 跑代码用哪个客户端

**只跑代码或处理文件时，创建一个 `Client` 就够了。** 下文把这个实例叫 `sandbox`。只有平台管理模块需要 `AdminClient`，实例名用 `admin`。

| 你要做什么 | 使用哪个对象 | 默认端口 | 必填信息 |
| --- | --- | --- | --- |
| 执行、上传、编辑、打开终端 | `sandbox` | 8099 | 业务 Token、身份，按需加命名空间 |
| 查看网关、设置策略、管理节点 | `admin` | 8100 | 有相应权限的 Admin Token |

按[快速开始](/guide/quickstart)安装对应 SDK。地址只填服务根地址，SDK 自行拼接 `/v1` 或 `/admin/v1`。下例的前半段会输出 `ok`。后半段读取等待队列上限，默认输出 `0`。运行后半段前先[启用 Admin](/guide/operations)，并在平台后端配置环境变量 `RUNBOX_ADMIN_TOKEN`。普通 Agent 服务可以省去这段和管理凭证。

## Python

```python
import os
from runbox import Client, AdminClient

sandbox = Client(
    base_url="http://127.0.0.1:8099",
    token=os.environ["RUNBOX_TOKEN"],
    identity="alice",
    namespace="acme",
)
print(sandbox.exec("printf ok")["stdout"])

admin = AdminClient(
    base_url="http://127.0.0.1:8100",
    token=os.environ["RUNBOX_ADMIN_TOKEN"],
)
print(admin.get_settings()["effective"]["max_queue"])
```

## Node.js

```js
import { Client, AdminClient } from 'runbox-sdk'

const sandbox = new Client({
  baseUrl: 'http://127.0.0.1:8099',
  token: process.env.RUNBOX_TOKEN,
  identity: 'alice',
  namespace: 'acme',
})
console.log((await sandbox.exec('printf ok')).stdout)

const admin = new AdminClient({
  baseUrl: 'http://127.0.0.1:8100',
  token: process.env.RUNBOX_ADMIN_TOKEN,
})
console.log((await admin.getSettings()).effective.max_queue)
```

## Go

```go
package main

import (
    "context"
    "fmt"
    "os"

    runbox "github.com/xy200303/runbox/sdk/go"
)

func main() {
    ctx := context.Background()
    sandbox, err := runbox.NewClient(runbox.ClientOptions{
        BaseURL:  "http://127.0.0.1:8099",
        Token:    os.Getenv("RUNBOX_TOKEN"),
        Identity: runbox.ScopedIdentity("acme", "alice"),
    })
    if err != nil { panic(err) }
    result, err := sandbox.Run(ctx, runbox.ExecRequest{Command: "printf ok"})
    if err != nil { panic(err) }
    fmt.Println(result.Stdout)

    admin, err := runbox.NewAdminClient(runbox.AdminClientOptions{
        BaseURL: "http://127.0.0.1:8100",
        Token:   os.Getenv("RUNBOX_ADMIN_TOKEN"),
    })
    if err != nil { panic(err) }
    settings, err := admin.GetSettings(ctx)
    if err != nil { panic(err) }
    fmt.Println(settings.Effective.MaxQueue)
}
```

## 换成自己的用户、容器形态和集群

- 单标识模式下，Python 和 Node.js 省略 `namespace`，Go 用 `runbox.NewIdentity("alice")`。上面的 `acme/alice` 和单独的 `alice` 对应两个目录。[身份如何定位工作区](/guide/identity)
- Python 构造参数 `identity` 直接传字符串。Go 传 `Identity` 对象。长时间运行的后端可按身份复用客户端，复用连接时保持身份不变。
- 需要切换宿主机容器隔离形态时，无需重建底层连接池：Python 调用 `sandbox.with_isolation("dedicated")` 或 `sandbox.with_stateless_ephemeral()`，Node.js 调用 `sandbox.withIsolation('dedicated')` 或 `sandbox.withStatelessEphemeral()`，Go 调用 `sandbox.WithIsolation(runbox.IsolationDedicated)` 或 `sandbox.WithStatelessEphemeral()`。
- 多节点时把业务地址改成 Primary（或 Controller）的地址并开启集群模式（`cluster=True` / `cluster: true` / `Cluster: true`）。Admin 仍连接独立的管理入口。[查看选路时序图](/guide/cluster)
