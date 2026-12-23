# Runbox v0.4.0 集群联调

下文给出 v0.4 系列的集群接口和本地验证方法，预签名 URL 从 v0.4.1 开始支持，发布验收项目见[设计第 8 节](design-v0.4.0.zh-CN.md#8-发布与验收)。

## 请求路径

1. 业务后端给 SDK 配置 Controller 的 HTTPS 地址、业务 Token 和 `cluster` 选项。未开启集群模式时直接请求单机服务，不做额外探测。
2. 第一次访问某个身份时，SDK 请求 `POST /v1/routes/resolve`。请求使用业务 Token、`X-Runbox-Identity` 和可选的 `X-Runbox-Namespace`。没有命名空间时省略对应请求头。Controller 也支持通过 JSON 的 `required_features` 指定选节点时需要的能力。
3. Controller 查询持久化归属，首次分配等待 Worker 回执。响应包含 `node_id`、`endpoint`、`access_token` 和以秒计的 `expires_in`。服务端签发的访问 Token 最长有效 15 分钟，业务 Token 更早到期时会缩短有效期。
4. SDK 直接向 Worker 发送数据请求，只携带短期访问 Token。命令、上传下载、任务、日志、WebSocket 和 MCP 使用这条路径。检查服务状态、能力和指标时请求配置的入口。管理 SDK 使用独立的管理地址和管理 Token。

同一个客户端按完整身份合并并发路由解析。已缓存的路由在到期前刷新，缓存上限为 4096 项。不同业务 Token 使用独立的客户端。同一个命名空间和身份在授权范围内始终指向同一目录。相同身份的多个请求可以并发执行，调用方安排依赖顺序和同一路径的写入顺序。默认不限制并行度，不等待执行槽位。管理员可通过资源网关显式设置预算。

[分级资源策略](resource-policies-v0.4.0.zh-CN.md)通过 Worker 心跳按已有归属下发。管理端可以查看各节点的待确认和失败数量。策略变更期间，已有任务继续执行，新请求以所属 Worker 已接收的策略准入。

普通 HTTP 请求收到 401、503 或连接失败时，SDK 使对应缓存失效。只有尚未向调用方交付响应的无请求体 GET 可重新解析后再发一次。命令、任务创建、文件写入、删除和已经建立的流连接不会自动重放。终端、MCP 断开后由调用方重新建立会话。

## SDK 接入

以下示例中的地址应使用 SDK 所在网络可以访问并信任其证书的 HTTPS 地址。管理端地址和业务地址分别配置。

### Go

```go
client, err := sandbox.NewClient(sandbox.ClientOptions{
    BaseURL: os.Getenv("RUNBOX_URL"),
    Token: os.Getenv("RUNBOX_TOKEN"),
    Cluster: true,
})
if err != nil { return err }
alice := client.WithIdentity(sandbox.ScopedIdentity("acme", "alice"))
_, err = alice.Run(ctx, sandbox.ExecRequest{Command: "pwd", SkipOutputs: true})
return err
```

### Python

```python
import os
from runbox import Client

with Client(os.environ["RUNBOX_URL"], os.environ["RUNBOX_TOKEN"],
            "alice", namespace="acme", cluster=True) as client:
    result = client.exec("pwd", skip_outputs=True)
```

### Node.js

```ts
import { Client } from 'runbox-sdk'

const client = new Client({
  baseUrl: process.env.RUNBOX_URL!,
  token: process.env.RUNBOX_TOKEN!,
  cluster: true,
  namespace: 'acme',
  identity: 'alice',
})
const result = await client.exec('pwd', { skipOutputs: true })
```

后端 SDK 复用 Worker JWT 执行、上传和下载。需要网页直传时，调用 `sandbox.Presign`（Go）或 `sandbox.presign`（Python、Node.js）取得单次有效的 HTTPS URL。只向网页返回这个链接。Worker 使用 `RUNBOX_ADVERTISE_URL` 构造链接，浏览器必须能访问该来源。完整路由、业务 Token 和 Worker JWT 留在后端。参阅[网页直传时序图](https://runbox.xyun.dev/guide/transfers)。

## 启动与加入

Controller 和每个 Worker 各用独立持久卷。各服务使用 `RUNBOX_ROOT` 指向自己的卷。`RUNBOX_CONTROLLER_URL` 填写 Worker 可访问的 Controller HTTPS 源地址，`RUNBOX_ADVERTISE_URL` 是 SDK 能够直接访问的 Worker HTTPS 源地址。两者均只包含协议、主机和可选端口。使用服务内 TLS 时设置 `RUNBOX_TLS_CERT`、`RUNBOX_TLS_KEY`。测试脚本使用临时 CA，生产部署请配置受信证书。

| 角色 | 运行配置 |
| --- | --- |
| Controller | `RUNBOX_ROLE=controller`、`RUNBOX_DB_DRIVER=postgres`、`RUNBOX_DB_DSN`、`RUNBOX_CACHE_DRIVER=redis`、`RUNBOX_REDIS_URL`、`RUNBOX_CONTROLLER_URL`、`RUNBOX_TOKEN` |
| 管理监听 | 在 Controller 上设置 `RUNBOX_ADMIN_ENABLED=true`、`RUNBOX_ADMIN_ADDR`、`RUNBOX_ADMIN_TOKEN`。限制管理端口的网络访问 |
| 初始化 | Controller 首次启动需要 `RUNBOX_JOIN_KEY`，取 32 个随机字节的十六进制编码。可指定固定 `RUNBOX_JOIN_TOKEN`，留空时服务生成。持久化 Controller 状态卷中的签名密钥并分开保管加密密钥 |
| Worker | `RUNBOX_ROLE=worker`、`RUNBOX_CONTROLLER_URL`、`RUNBOX_ADVERTISE_URL`。首次注册提供 `RUNBOX_JOIN_TOKEN` 环境变量。节点使用本地 SQLite 和内存缓存，不需要管理 Token、业务 Token 或控制面数据库连接信息 |

容器健康检查始终连接本容器的回环端口，根据服务内 TLS 配置选择 HTTP 或 HTTPS。HTTPS 默认使用当前角色的公告地址校验证书，单机模式默认使用 127.0.0.1。证书使用其他域名时可设置 `RUNBOX_HEALTH_ORIGIN`。使用私有 CA 时挂载 CA 证书并设置 `SSL_CERT_FILE`。外部反向代理终止 TLS 时容器内仍然使用 HTTP。

可在[Admin](admin-v0.4.0.zh-CN.md#添加-worker)生成加入命令。默认需要人工批准。不同 Worker 可以使用同一个 Join Token，获批后各自通过独立的节点凭据续约。挂载原卷并保持原地址不变，重启时可以移除 Join Token。暂停加入、轮换 Join Token 均不撤销已注册的节点。控制面重启后从数据库读取当前加入策略与凭据。缺少原加密密钥时，读取原文和轮换会被拒绝。

管理 API 均使用 `/admin/v1` 前缀。

| 操作 | HTTP | Go / Python / Node |
| --- | --- | --- |
| 查看加入设置 | `GET /cluster/join` | `GetJoin` / `get_join` / `getJoin` |
| 设置 `enabled` 或 `approval`（`manual`、`auto`） | `PATCH /cluster/join` | `UpdateJoin` / `update_join` / `updateJoin` |
| 显示加入凭据 | `POST /cluster/join/reveal` | `RevealJoin` / `reveal_join` / `revealJoin` |
| 轮换加入凭据 | `POST /cluster/join/rotate` | `RotateJoin` / `rotate_join` / `rotateJoin` |
| 查看节点与生效策略 | `GET /nodes` | `ListNodes` / `list_nodes` / `listNodes` |
| 批准节点 | `POST /nodes/{id}/approve` | `ApproveNode` / `approve_node` / `approveNode` |
| 停止接收新身份 | `POST /nodes/{id}/drain` | `DrainNode` / `drain_node` / `drainNode` |
| 移除待批准或已无归属和有效租约的排空节点 | `DELETE /nodes/{id}` | `RemoveNode` / `remove_node` / `removeNode` |

## 跨节点监控与停止任务

Admin 和管理 SDK 使用同一组管理接口。`monitor.read` 允许查看授权范围内的工作负载。可选查询参数 `namespace=acme` 缩小范围，`namespace=` 选择无命名空间的身份，省略时覆盖全部已授权范围。按租户授权的 Token 访问范围外的筛选条件会返回 403。

| 操作 | 管理路径 | Go / Python / Node |
| --- | --- | --- |
| 汇总实时用量 | `GET /overview` | `Overview` / `overview` / `overview` |
| 按租户统计身份和并发 | `GET /namespaces` | `ListNamespaces` / `list_namespaces` / `listNamespaces` |
| 分页查询身份、归属和活跃情况 | `GET /identities?limit=30` | `ListIdentities` / `list_identities` / `listIdentities` |
| 列出后台任务状态 | `GET /tasks` | `ListTasks` / `list_tasks` / `listTasks` |
| 停止指定任务 | `POST /tasks/{id}/stop` | `StopTask` / `stop_task` / `stopTask` |

- 集群中的 `job_id` 是业务 API 的本地任务编号。停止时原样传入管理任务列表返回的 `id`，其中包含 `node_id`、`identity_hash` 和本地编号。单机的管理编号与本地编号一致。停止需要 `tasks.stop` 权限。Controller 先核对身份归属和调用者授权，Worker 再核对本地任务的所有者，两侧均记录操作请求。授权范围外或不存在的任务统一返回 404。
- 身份列表按 `identity_hash` 排序。将返回的 `next` 传给 `after` 获取下一页。集群的 `created_at` 表示首次分配时间，尚未使用的身份可能没有 `last_seen_at`。节点离线时保留已分配身份，使用 `unavailable` 标明动态数据缺失。
- Worker 通过已有的出站心跳接收查询和停止请求，再独立回传状态。观察窗口最长 6 秒。控制面只接收计数、身份哈希、任务元数据等管理信息。文件、命令正文、用户日志和终端流量继续由客户端直连 Worker。
- 部分节点失联时，HTTP 列表和概览的 `partial` 为 `true`。三个 SDK 的概览与身份分页会保留该字段。只返回数组的任务和租户列表方法会报告 `partial_result`，避免调用方把缺失数据当作完整结果。停止请求超时或回执丢失时，查询任务状态确认结果，控制面不会自动重发停止指令。
- `GET /events` 为有 `nodes.read` 的集群管理员推送 `cluster` 事件。只有 `monitor.read` 的账号接收按授权范围计算的 `overview` 事件。

## 复现测试

在仓库根目录准备包含当前版本 `runboxd` 和 `openssl` 的 Linux 镜像、本地 PostgreSQL 17 和 Redis 7 Alpine 镜像，以及 Go、Node、Python 和各 SDK 测试依赖。为 Python 安装 MCP 可选依赖。测试程序使用 Docker 临时网络、仅回环地址开放的端口和独立卷。它会清空自己创建的临时 Redis 数据库，并在退出时移除测试容器和卷。

```sh
npm --prefix sdk/node run build
PYTHONPATH=sdk/python/src RUNBOX_TEST_SDKS=1 TEST_IMAGE=runbox:dev-040 \
  python tests/integration/test_cluster.py
```

[本轮联调记录](benchmarks/data/v0.4.0/sdk-cluster.txt)使用本地开发基础镜像与当前 Linux 二进制。记录覆盖双 Worker 直连、单次解析、凭据轮换与撤销、在线配置、短时控制面故障和节点排空。[管理端联调记录](benchmarks/data/v0.4.0/browser.txt)覆盖租户范围、停止任务、加入命令和浏览器权限。为镜像配好 `deploy/healthcheck.sh` 后，可在上述命令中增加 `RUNBOX_CHECK_IMAGE_HEALTH=1`，同时检查三个容器在 Docker 中的健康状态。部署方需在目标环境验证跨主机存储和故障恢复。[短时混合负载](benchmarks/README.md#v040-开发版混合负载)另行记录。

## 排空、整卷迁移与恢复

普通重启沿用原卷、地址和 Node Token。若只需暂时停止新分配，先排空，再调用 `POST /admin/v1/nodes/{id}/resume`。恢复调度要求心跳健康、网关已同步、所有身份的策略都已确认。排空期间已有身份仍可工作。

1. 暂停业务接入。通过 Admin 排空，等待任务结束，再停止源 Worker。确认源实例不会被编排系统重启，并在存储层撤销它的写权限。失联只能说明心跳中断。
2. 离线移动或恢复该节点独占的完整卷。保留 `.runbox-volume`、`state/`、`workspaces/`、数字 UID/GID、权限和 ACL。核对恢复点、文件与身份映射。不要合并不同 Worker 的 SQLite 数据库。
3. 等到 `lease_until` 之后至少 5 秒。具有 `nodes.write` 的管理员在节点页输入原 `volume_id`、目标 HTTPS 源地址并确认旧写入者已隔离。等效调用为 `POST /admin/v1/nodes/{id}/relocate`，正文为 `{"volume_id":"原卷标识","endpoint":"https://worker-new.example.com","source_fenced":true}`。确认字段是操作员声明，Runbox 无法代替存储系统断开源主机。
4. Controller 在同一事务中撤销旧 Node Token，更新地址及租约代次，清空回执并保留全部身份归属。响应中的 `restore_token` 只显示一次，有效期 15 分钟。将其作为 `RUNBOX_RESTORE_TOKEN` 注入目标 Worker，并移除 `RUNBOX_JOIN_TOKEN`。正确挂载原卷、设置新 `RUNBOX_ADVERTISE_URL` 后启动。注册成功后移除恢复变量。若凭据过期或注册响应丢失，在旧写入者仍被隔离时重新签发。
5. 核对策略与文件后恢复调度，再恢复业务流量。原会话和任务内存状态不会迁移。旧客户端可能仍持有原地址，先刷新路由或重建客户端。源端地址不再可信时应阻断对它的访问。

Go、Python、Node 的管理方法分别为 `RelocateNode`、`relocate_node`、`relocateNode` 和 `ResumeNode`、`resume_node`、`resumeNode`。

## 签名密钥和撤销回执

启用管理监听后，受信运维人员可在 Controller 本地运行 `runboxd admin signing rotate`。命令通过私有控制套接字轮换签名密钥，返回新公钥标识。新请求等候 Worker 确认新公钥。旧公钥保留 16 分钟供旧的短期访问 Token 验签，重叠期内不能再次轮换。持久化的私钥文件位于 `state/route-signing.<公钥摘要>.seed`。备份和恢复需匹配 PostgreSQL 中的集群状态。

同时拥有 `tokens.read` 和 `nodes.read` 时，Token 列表的 `revocation` 显示短期凭据最晚到期时间、仍在租约窗口内的节点数及确认最新撤销清单的数量。新增撤销可能使之前的回执暂时显示待同步。未收到当前清单回执的节点不会计为已确认。
