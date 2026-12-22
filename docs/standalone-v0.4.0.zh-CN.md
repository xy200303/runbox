# Runbox v0.4.0 单机验证指南

本页适用于 v0.4.0 源码。请使用同版本的 SDK 和镜像。集群、控制台和完整验收标准见[设计方案](design-v0.4.0.zh-CN.md)。

## 启动隔离的测试实例

在仓库根目录执行。使用新的数据卷、容器名和回环端口，避免占用原实例的资源。以下示例使用 Linux 容器，宿主机须能运行 Docker。

```sh
export RUNBOX_TOKEN="$(openssl rand -hex 32)"
docker build -f deploy/Dockerfile.minimal -t runbox:dev-040 .
docker run --name runbox-dev-040 -d --read-only \
  --tmpfs /tmp:rw,exec,nosuid,size=1g --security-opt no-new-privileges:true \
  --cap-drop ALL --cap-add CHOWN --cap-add FOWNER --cap-add SETUID \
  --cap-add SETGID --cap-add DAC_OVERRIDE --cap-add KILL \
  --cpus 2 --memory 2g --pids-limit 256 \
  -p 127.0.0.1:18099:8099 -p 127.0.0.1:18100:8100 \
  -v runbox-dev-040-data:/workspace -e RUNBOX_TOKEN \
  -e RUNBOX_ADMIN_ENABLED=1 -e RUNBOX_ADMIN_ADDR=:8100 runbox:dev-040
export RUNBOX_URL=http://127.0.0.1:18099
export RUNBOX_ADMIN_URL=http://127.0.0.1:18100
curl -fsS "$RUNBOX_URL/ready"
```

等待服务就绪。默认 Compose 只启用业务入口。可用 `docker compose -f docker-compose.yml -f deploy/compose.admin.yml up -d --build` 单独启用管理 API 和[内嵌控制台](console-v0.4.0.zh-CN.md)，此时宿主机默认使用 8099 和 8100。管理 API 仅应通过受保护的网络访问，容器网络内还需限制其他容器的访问。

## 选择数据库和缓存

单机按需组合以下两项。Compose 与直接运行 `runboxd` 使用相同的变量。

| 变量 | 默认值 | 外部服务 | 连接配置 |
| --- | --- | --- | --- |
| `RUNBOX_DB_DRIVER` | `sqlite` | `postgres` | 仅 PostgreSQL 需要 `RUNBOX_DB_DSN` |
| `RUNBOX_CACHE_DRIVER` | `memory` | `redis` | 仅 Redis 需要 `RUNBOX_REDIS_URL` |

外部连接由部署平台注入。使用独立数据库和受保护的缓存，避免把凭据写入源码、命令行或镜像。Redis 需要支持 `GETDEL`。进程内缓存重启后会话和一次性传输凭证失效。使用 Redis 时它们可在到期前继续使用，前提是原始授权仍有效。连接失败时启动报错，运行期间 `GET /ready` 在检查失败时返回 503。普通命令和已有工作区的文件操作使用本地鉴权与 UID 映射，不逐次查询外部服务。

使用 SQLite 时，卷根目录的 `.runbox-volume` 和 `state/runbox.db` 必须一起保留。服务会独占该卷，核对标识、目录以及 UID 映射。缺少标识的旧数据卷会被拒绝。不要把旧数据库拷贝到新卷，也不要手工创建标识文件。PostgreSQL 同样与原卷绑定，恢复时应同时核对卷和数据库。直接切换驱动不会迁移已有数据。

## 领取管理 Token

启动时可分别用 `RUNBOX_TOKEN_FILE` 和 `RUNBOX_ADMIN_TOKEN_FILE` 指定业务与管理凭据文件。同一用途的环境变量值和文件只能二选一。管理 Token 应与业务 Token 分开保管。初始化后服务从数据库读取授权记录，重新设置引导值不会恢复已撤销的权限。

首次启用管理 API 时，如果未指定 `RUNBOX_ADMIN_TOKEN`，请在十分钟内从运行中的容器领取一次自动生成的凭据。命令替换可避免在终端直接打印原文。

```sh
export RUNBOX_ADMIN_TOKEN="$(docker exec runbox-dev-040 runboxd admin token show)"
test -n "$RUNBOX_ADMIN_TOKEN"
```

若丢失所有管理权限，受信主机管理员可在容器内执行 `runboxd admin token reset`。此操作撤销全部旧管理 Token，返回新凭据并记录审计。它不会轮换业务 Token。领取与重置使用私有状态目录下的本地套接字。

### 控制台会话

管理入口可独立设置 `RUNBOX_CONSOLE_ENABLED=false` 关闭会话接口，管理 API 仍可使用管理 Token。启用后，受保护的 HTTPS 同源页面可用管理 Bearer Token 调用 `POST /admin/v1/session`，得到最长 15 分钟的 `Secure`、`HttpOnly`、`SameSite=Strict` Cookie 和 CSRF 值。反向代理需保留外部 Host。登录按来源 IP 每分钟最多 10 次。`GET /admin/v1/session` 读取会话权限。使用 Cookie 变更配置或通过 `DELETE /admin/v1/session` 登出时，必须携带同源 Origin 和 `X-CSRF-Token`。父 Token 轮换、撤销或过期后会话失效。

### 监控和停止任务

以下接口位于独立管理入口。获取状态需要 `monitor.read`，停止后台任务另需 `tasks.stop`。受限 Token 省略 `namespace` 只会看到授权租户，指定其他租户返回 403。全局管理员可传 `?namespace=` 单独查看无租户的身份。列表与事件不含原始身份、命令、文件或日志。

| 请求 | 返回内容 |
| --- | --- |
| `GET /admin/v1/overview` | 活跃身份数、正在执行与等待中的请求数、运行中的后台任务数。仅无租户限制且未筛选租户时返回节点总量，包括整卷容量和可用的容器 cgroup v2 计数 |
| `GET /admin/v1/events` | SSE `overview` 事件。约每 3 秒复核会话或 Token 并更新状态 |
| `GET /admin/v1/namespaces` | 每个租户的工作区数、运行数和排队数 |
| `GET /admin/v1/identities` | 按身份哈希分页，默认 100 条，`limit` 为 1 到 500。将返回的 `next` 作为下一页的 `after` |
| `GET /admin/v1/tasks` | 当前及近期后台任务的 ID、身份哈希、租户、状态与时间 |
| `POST /admin/v1/tasks/{id}/stop` | 在授权范围内停止后台任务并记录请求审计。其他租户的任务 ID 返回 404 |

`running` 包含占用网关许可的命令、文件传输、终端与后台任务，`running_jobs` 是运行中的后台任务子集，两者不要相加。容器指标反映整个服务所在资源组。单个身份的内存和 CPU 硬限制仍需内核委派。

## 验证授权和目录共享

以下代码使用仓库中的 Python SDK。先安装 `sdk/python` 的依赖，在仓库根目录运行。以业务 Token 写入数据，再签发只读 Token 读取相同身份的文件。不要把两种长期 Token 交给前端浏览器。

```sh
PYTHONPATH=sdk/python/src python - <<'PY'
import os
from runbox import AdminClient, Client, RunboxError

url = os.environ["RUNBOX_URL"]
with Client(url, os.environ["RUNBOX_TOKEN"], "alice", namespace="team") as writer:
    writer.upload("project/输入 文件.txt", b"hello")

with AdminClient(os.environ["RUNBOX_ADMIN_URL"], os.environ["RUNBOX_ADMIN_TOKEN"]) as admin:
    grant = admin.create_token("business", ["files.read"], namespaces=["team"])
    with Client(url, grant["token"], "alice", namespace="team") as reader:
        assert reader.read_text("project/输入 文件.txt")["content"] == "hello"
        admin.revoke_token(grant["id"])
        try:
            reader.read_text("project/输入 文件.txt")
        except RunboxError as exc:
            assert exc.status == 401
        else:
            raise AssertionError("revoked token accepted")
    print(admin.list_audit()[0]["action"])
PY
```

业务用途为 `business`，可选权限包括 `files.read`、`files.write`、`execute`、`workspace.delete` 和全局 `metrics.read`。授予 `execute` 即允许以该身份运行命令，包括通过命令读写文件。限制只读访问时只授予 `files.read`。省略 `namespaces` 表示不限制租户，指定非空列表后必须匹配其中一个租户，单标识请求也会被拒绝。

管理用途为 `admin`。当前 Token 管理接口要求 `tokens.read` 或 `tokens.write`，审计查询要求 `audit.read`。写权限允许签发业务访问凭据，应只授予可信管理员。`expires_at` 接收 RFC 3339 时间。创建、轮换成功时仅在响应中返回一次原文。

| HTTP | Go | Python | Node |
| --- | --- | --- | --- |
| `GET /admin/v1/tokens` | `ListTokens` | `list_tokens` | `listTokens` |
| `POST /admin/v1/tokens` | `CreateToken` | `create_token` | `createToken` |
| `POST /admin/v1/tokens/{id}/rotate` | `RotateToken` | `rotate_token` | `rotateToken` |
| `DELETE /admin/v1/tokens/{id}` | `RevokeToken` | `revoke_token` | `revokeToken` |
| `GET /admin/v1/audit` | `ListAudit` | `list_audit` | `listAudit` |
| `GET /admin/v1/settings` | `GetSettings` | `get_settings` | `getSettings` |
| `PATCH /admin/v1/settings` | `UpdateSettings` | `update_settings` | `updateSettings` |

## 浏览器直传

后端先鉴权，再为具体业务对象选定身份和路径。下面的 Python 示例为网页申请一次 PUT 权限。

```python
with Client(base_url, business_token, "alice", namespace="team") as client:
    grant = client.create_transfer(
        "PUT", "drafts/report.tex", max_bytes=1048576,
        origin="https://app.example.com", ttl_seconds=60,
    )
```

Go 使用 `Client.CreateTransfer`，Node 使用 `client.createTransfer`。HTTP 请求为 `POST /v1/transfers`，同样携带业务 Token 和身份头。传输凭证默认 60 秒有效，最长 300 秒，不能超过上级 Token 的有效期。网页仅需获得此次授权和可信的 HTTPS 数据入口。

```js
const url = new URL('/v1/path', dataEndpoint)
url.searchParams.set('path', grant.path)
const response = await fetch(url, {
  method: grant.method,
  credentials: 'omit',
  redirect: 'error',
  headers: {
    Authorization: 'Bearer ' + grant.token,
    'Content-Type': 'application/octet-stream',
  },
  body: file,
})
if (!response.ok) throw new Error('上传未完成，请重新申请传输凭证')
```

下载用 GET 重新申请凭证，省略请求体和 Content-Type。单个 Range 请求也要单独申请，大小限制针对整个文件。凭证仅能使用一次，包括请求失败或中断的情况。不要把凭证放入 URL，也不要附加身份头。跨域直传需指定完整 HTTPS 来源，不含尾部斜杠。省略 `origin` 时只接受不带 Origin 的请求。传输会拒绝多重硬链接，并用工作区 UID 检查文件权限。

## 资源网关与并行请求

单独调整某个命名空间或身份时使用[分级资源策略](resource-policies-v0.4.0.zh-CN.md)。策略与审计一起持久化。仅在提供可写的专用 cgroup v2 子树后，才可配置身份级内存、CPU 与进程限制。

默认由调用方安排并行度，网关和文件进程池都没有固定并发上限。同一身份的命令、上传、下载、编辑和终端可以同时工作。一次成功覆盖提交完整文件，同一路径的并发写入以最后成功提交的内容为准。并行命令共享 `out/`，自动发现的产物可能重叠。需要明确区分时，为各任务使用独立的相对路径。

以下参数仅用于部署方按需开启网关保护。需要全部交给外层调度时，保持三项为 0。操作期间不允许回收正在使用的 UID，删除活动工作区返回 `409 busy`。任务状态、输出和停止接口始终可用。

全局管理 Token 使用 `settings.read` 查看并发配置和计数，使用 `settings.write` 保存变更。控制参数只影响新的准入决定，降低上限时保留已启动任务。修改和审计在同一事务中提交。数据库中只保存明确覆盖的字段，传入 `null` 可以恢复环境变量值。

| 字段 | 环境变量 | 默认值 | 含义 |
| --- | --- | ---: | --- |
| `max_concurrency` | `RUNBOX_MAX_CONCURRENCY` | 0 | 节点所有命令、终端、补丁、后台任务和文件操作共享，0 表示不限制并行数 |
| `max_identity_concurrency` | `RUNBOX_MAX_IDENTITY_CONCURRENCY` | 0 | 单一完整身份的并发上限，0 表示不增加身份级上限 |
| `max_queue` | `RUNBOX_MAX_QUEUE` | 0 | 节点上等待准入的请求总数，显式设置并发上限后，0 表示无可用槽位时立即返回 `409 busy` |

```sh
curl -fsS -X PATCH "$RUNBOX_ADMIN_URL/admin/v1/settings" \
  -H "Authorization: Bearer $RUNBOX_ADMIN_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"max_concurrency":4,"max_identity_concurrency":2,"max_queue":16}'
```

结果包含 `defaults`、`overrides` 和 `effective`。`effective` 同时列出正在运行、排队、拒绝和取消的数量。队列按身份轮流出队，队内先到先服务。客户端断开连接会取消等待。命令结果中的 `queue_ms` 记录排队耗时，`duration_ms` 记录执行耗时。并发上限无法替代容器内存、CPU 或网络限制。

### 卷容量保护

Linux 部署可在 `GET /admin/v1/settings` 的 `volume` 字段查看可用字节、inode 和暂停分配的原因。`PATCH /admin/v1/settings` 支持 `min_free_bytes` 和 `min_free_inodes`，对应环境变量为 `RUNBOX_MIN_FREE_BYTES` 与 `RUNBOX_MIN_FREE_INODES`。两项默认均为 0，显式设为 0 关闭，传 `null` 继承部署值。

例如提交 `{"min_free_bytes":1073741824,"min_free_inodes":4096}` 后，卷剩余空间不足 1 GiB 或可用 inode 不足 4096 时，首次创建工作区返回 503。低水位判断只在新建时读取文件系统统计，已有工作区可继续读取、写入和清理。此策略无法为卷预留空间，也不限制单个用户的文件总数。`effective.allocation_rejected` 记录当前进程因容量保护拒绝的分配次数。

### 只需要命令输出时

在 `POST /v1/exec`、`POST /v1/exec/stream` 和 MCP 的 `execute_command` 传入 `skip_outputs: true`，可跳过命令前后的 `out/` 扫描。标准输出、退出码和实际文件仍保留，响应中的 `files` 为空数组。带附件执行也支持该参数。Go 设置 `SkipOutputs: true`，Python 使用 `skip_outputs=True`，Node 使用 `skipOutputs: true`。默认仍自动发现产物。并行命令需要区分产物时，建议各自写入调用方指定的不同路径。

## 复现实测

验证外部存储使用临时隔离网络、临时文件系统和一次性数据库。先在本机准备 `postgres:17-alpine`、`redis:7-alpine` 及待测镜像，再运行以下命令。可用 `PG_IMAGE` 和 `REDIS_IMAGE` 切换测试版本。

```sh
TEST_IMAGE=runbox:dev-040 python tests/integration/test_storage.py
PG_IMAGE=postgres:18-alpine REDIS_IMAGE=redis:8-alpine TEST_IMAGE=runbox:dev-040 python tests/integration/test_storage.py
docker run --rm -i --cpus=2 --memory=2g --pids-limit=256 --network none --read-only \
  --tmpfs /tmp:rw,exec,nosuid,size=256m --cap-drop ALL --cap-add CHOWN --cap-add FOWNER \
  --cap-add SETUID --cap-add SETGID --cap-add DAC_OVERRIDE --cap-add KILL \
  --security-opt no-new-privileges:true --entrypoint python3 runbox:dev-040 - --stress \
  < tests/integration/storage_probe.py
```

[本机验证记录](benchmarks/data/v0.4.0-dev/storage-matrix.txt)保留二进制、开发镜像和外部服务镜像摘要。四种配置在两组外部服务版本下全部通过，覆盖重启、卷绑定、授权、跨租户监控、任务停止和低水位恢复。并发回归每轮用 6 个不同凭证向同一路径写入不同数据，再让 6 个读取请求使用同一凭证。100 轮共成功写入 600 次、读取 100 次、拒绝重复使用 500 次。每次读取都匹配一份完整写入。

```sh
go test -race -count=1 ./...
python -m pip install './sdk/python[mcp]'
npm --prefix sdk/node ci
make test-integration TEST_IMAGE=runbox:dev-040
make test-sdk-integration TEST_IMAGE=runbox:dev-040
docker run --rm --cpus=2 --memory=2g --network none --read-only \
  --tmpfs /tmp:rw,exec,nosuid,size=1024m,nr_inodes=600000 \
  -v "$PWD/validation:/v:ro" --entrypoint python3 \
  runbox:dev-040 /v/workspace_scale.py > workspace-scale.json
```

[开发阶段原始采样](benchmarks/data/v0.4.0-dev/workspace-scale.json)使用本地开发镜像中的新 Linux amd64 二进制，记录了内核、二进制摘要和每轮耗时。测量在 Docker Desktop 的 WSL2 环境进行，限制 2 CPU 和 2 GiB 内存。四个身份各使用一个规模的 `src/`，`out/` 为空。每个身份通过独立的 HTTP 回环长连接完成 5 轮预热和 100 轮正式采样，每轮轮换首个身份，串行执行 `printf ok` 和 4 字节文件覆盖。下表单位为毫秒。

| 源文件数 | 命令 P50 | P95 | P99 | 覆盖写 P50 | P95 | P99 |
| ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 100 | 4.42 | 6.37 | 11.53 | 1.59 | 2.72 | 3.73 |
| 10,000 | 4.45 | 7.58 | 13.36 | 1.58 | 2.11 | 3.06 |
| 100,000 | 4.41 | 7.30 | 10.92 | 1.55 | 2.08 | 3.55 |
| 300,000 | 4.35 | 5.89 | 12.13 | 1.58 | 2.70 | 7.01 |

数据只反映本次单机 tmpfs 热请求。真实网络、持久卷、并发压力与集群故障恢复须单独测量。

### 同一身份并发压测

使用 8 个客户端和 8 条 HTTP 长连接，先共享同一身份，再各自使用独立身份。每种情况测 5 轮，每轮各客户端同步起跑，分别执行 16 次 `printf ok`。网关并发限制关闭，容器保留 2 CPU、2 GiB 内存和 256 个 PID 上限。每轮吞吐量为成功次数除以最慢客户端的结束时间与同步起跑时间之差。

```sh
docker run --rm --cpus=2 --memory=2g --pids-limit=256 --network none --read-only \
  --tmpfs /tmp:rw,exec,nosuid,size=512m \
  -v "$PWD/validation:/v:ro" --entrypoint python3 \
  runbox:dev-040 /v/gateway_parallel.py > gateway-parallel.json
```

| 进程复用方式 | 共享身份吞吐中位数 | 独立身份吞吐中位数 | 两组累计成功数 | 拒绝数 |
| --- | ---: | ---: | ---: | ---: |
| [每个身份只保留一个空闲进程](benchmarks/data/v0.4.0-dev/parallel-before.json) | 145 次/秒 | 333 次/秒 | 1,280 | 0 |
| [允许同一身份复用多个空闲进程](benchmarks/data/v0.4.0-dev/parallel-after.json) | 322 次/秒 | 349 次/秒 | 1,280 | 0 |

两轮均已允许同一身份并行执行。空闲缓存只影响下次请求是否需要启动新进程。每个进程始终绑定同一目录和 UID。数据来自本地开发环境，宿主机负载会影响结果。

### 跳过产物扫描的对照测试

使用上面的 Docker 参数，将脚本调用改为 `/v/gateway_parallel.py --clients 16 --compare-outputs`。每组 5 轮，每轮 256 次 `printf ok`，共 5,120 次成功，无网关拒绝。下表给出每轮成功吞吐的中位数，以及每组 1,280 次请求合并后的延迟分位数。[原始样本和二进制摘要](benchmarks/data/v0.4.0-dev/gateway-16.json)可用于复核。

| 身份 | 产物发现 | 成功次数/秒 | P50 毫秒 | P95 毫秒 | P99 毫秒 |
| --- | --- | ---: | ---: | ---: | ---: |
| 共享 | 默认 | 231.9 | 79.20 | 114.41 | 210.72 |
| 共享 | 跳过 | 445.2 | 18.19 | 79.05 | 91.75 |
| 独立 | 默认 | 228.7 | 83.60 | 178.77 | 205.21 |
| 独立 | 跳过 | 560.9 | 15.67 | 73.10 | 79.20 |

测试在本机 Linux 开发镜像内运行，每种身份组合先测默认模式再测跳过模式。短命令对进程启动和目录扫描很敏感，实际编译、网络请求和大文件传输需要各自测量。
