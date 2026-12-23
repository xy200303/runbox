# Runbox v0.4.0 设计方案

> **v0.4.0 设计与验收范围。** 本次包含破坏性变更，服务端、Admin 和 Go、Python、Node SDK 同步更新。本文的接口、配置和示例描述目标设计。当前实现见[架构](architecture.md)、[HTTP API](api.md)与[验收记录](README.md#v040-verification-status)。

**每个工作区由必填的 `identity` 和可选的 `namespace` 确定。** 单标识直接定位工作区。多租户场景下，`namespace` 划分租户，`identity` 在租户内定位工作区。Token 只负责鉴权。集群只在需要时向 Controller 解析节点，随后由 SDK 直连 Worker。

| 设计问题 | 决定 |
| --- | --- |
| [如何划分租户](#单标识与多租户) | 全局标识可单独使用。需要按租户隔离、查询用量或设置策略时，另传 `namespace` |
| [同一用户有多个项目](#4-agent-接口与-sdk) | 在同一命名空间内，由调用方为每个独立项目提供不同的 `identity` |
| [不同 Token 能否共享目录](#token-与目录归属) | 可以。鉴权通过后，命名空间和标识均相同的请求共享目录、节点归属和资源预算 |
| [如何找目录](#直接计算目录名) | 对完整身份计算一次 SHA-256，直接拼接本地路径，零数据库查询 |
| [文件存放在哪里](#相对路径上传与下载) | 调用方指定工作区相对路径，上传和下载共用同一路径，读写遵循[当前身份的 Linux 权限](#文件操作使用身份权限) |
| [如何部署](#2-部署与存储) | 单机默认 SQLite 和内存缓存，集群控制面使用 PostgreSQL 和 Redis。三个工具镜像共用同一套服务角色 |
| [Worker 如何加入集群](#worker-如何加入集群) | 管理后台一键生成加入命令。多个 Worker 共用固定、可轮换的 `RUNBOX_JOIN_TOKEN` 注册，重启后各用独立的 Node Token 重连 |
| [如何找节点](#3-集群路由与-worker-直连) | 首次分配后保持节点与数据卷的绑定。路由可缓存，文件、命令和日志均直连 Worker |
| [如何修改配置](#5-管理端与认证) | 管理 API 与内嵌 Admin 共用权限和策略服务。运行参数动态生效，启动参数单独标注 |
| [如何保护宿主机](#6-资源控制与性能) | 按身份汇总内存、CPU、进程和网络用量，保留节点总上限。取消工作区字节软配额，不限制文件总数 |
| [如何组织代码](#7-工程组织) | 外层按领域划分，领域内部按需采用 MVC。服务、SDK 与文档按[同一验收计划](#8-发布与验收)交付 |

## 1. 身份与目录

### 单标识与多租户

仅靠调用方拼接租户和用户编号可以区分目录，但 Runbox 无法从哈希中恢复租户归属。把 `namespace` 作为独立字段后，管理端可以按租户筛选工作区、汇总用量、设置默认策略和限定 Token 的授权范围。

全文的“身份”指 `(namespace, identity)` 这对值。省略 `namespace` 时，单标识工作区独立于所有具名租户，包括名为 `default` 的租户。每个身份只对应一个目录，租户内的不同身份各自独立。

| `namespace` | `identity` | 工作区归属 |
| --- | --- | --- |
| 省略 | `alice` | 仅用全局标识定位的独立目录 |
| `company-a` | `alice` | A 租户的 Alice，多个获授权的 Agent 可以协作 |
| `company-b` | `alice` | B 租户的 Alice，与上面两个目录隔离 |
| `company-a` | `alice-p9` | A 租户的独立项目，由调用方决定项目标识 |

调用方决定 `identity` 的业务含义，可以使用用户、项目或会话的稳定 ID。Runbox 不拆分字符串。例如单标识 `company-a:alice` 与 `namespace="company-a", identity="alice"` 指向不同目录。变更命名空间会选择另一个工作区，不会自动移动文件。

### Token 与目录归属

业务后端从已授权的业务记录中取得 `namespace` 与 `identity`，剥离外部请求自行携带的身份头。Runbox 校验 Token 是否允许访问该范围及执行该操作。目录、Worker 归属、节点本地 UID 与资源预算由完整身份确定。Token 原文、摘要和编号均不参与目录哈希或节点分配。

| 请求 | 结果 |
| --- | --- |
| Token A 写入 `(company-a, alice)`，Token B 读取同一身份 | 两个 Token 分别获准写入和读取时，B 读到 A 写入的文件 |
| 同一个 Token 获准访问两个租户的 `alice` | 两个独立目录，同名文件互不覆盖 |
| 仅获准访问 `company-a` 的 Token 改传 `company-b` 或省略租户 | 返回 403，不分配节点、UID 或目录 |
| 撤销 Token A，Token B 继续访问同一身份 | A 无法通过新的鉴权，B 继续访问原目录，数据和节点归属不变 |
| 无效 Token 携带 `alice` | 鉴权失败，不创建目录、不分配 UID |

### 身份请求头

业务后端通过 `Authorization: Bearer <token>` 认证。单机工作区请求与集群路由解析使用相同的身份字段。

| 字段 | HTTP 请求头 | 规则 |
| --- | --- | --- |
| `identity` | `X-Runbox-Identity` | 必填，1–256 个可见 ASCII 字符，不含空白 |
| `namespace` | `X-Runbox-Namespace` | 可选，提供时须匹配 `[A-Za-z0-9._-]{1,128}`，排除 `.` 和 `..` |

- 两个字段均区分大小写。缺少 `identity`、显式空命名空间、重复头或格式错误均返回 `400 bad_request`。禁止从 Token 猜测或补全命名空间。
- 两种用法共用一个接口。v0.4.0 统一用 `X-Runbox-Identity` 传入标识，拒绝旧的 `X-Runbox-Principal` 头。
- 无需 `client.workspace()`、`workspace_id` 或单独创建工作区。`DELETE /v1/workspace` 清理当前身份的目录。轮换 Token 不会改变身份。

### 直接计算目录名

单标识直接取 `identity` 的 ASCII 字节。提供命名空间时，在两个字段之间加入一个 `0x00` 字节。两个字段都不允许包含该字节，因此字段边界明确，带租户与不带租户的输入也可区分。

```text
input = ASCII(identity)
if namespace is present:
    input = ASCII(namespace) || 0x00 || ASCII(identity)
identity_hash = lowercase_hex(SHA256(input))
root = join(RUNBOX_ROOT, "workspaces", identity_hash)
```

`||` 表示字节拼接。目录名使用完整的 64 个小写十六进制字符，路径中不出现租户名或标识原文。各语言实现用下表验证结果。

| `namespace` | `identity` | 目录名 |
| --- | --- | --- |
| 省略 | `alice` | `2bd806c97f0e00af1a1fc3328fa763a9269723c8db8fac4f93af71db186d6e90` |
| `company-a` | `alice` | `47219734f1e98932d772e12386deb0aee2fcb36b87a00b4cf0e4e874b3ecd0fe` |
| `company-b` | `alice` | `5dea543f1043e2684db76f60a27f47ddd5ae656cabf3c2f8667891ea945a26b9` |

在默认容器挂载下，第二个身份调用 `write_text("main.py", ...)` 后，文件位于工作区根目录。

```text
/workspace/workspaces/47219734f1e98932d772e12386deb0aee2fcb36b87a00b4cf0e4e874b3ecd0fe/main.py
```

上传文件和命令附件由调用方指定工作区相对路径。需要由执行结果自动列出的产物放在 `out/`，其他文件也能按路径下载。任务、路由和资源控制复用同一个 `identity_hash`。调用方无需自行计算或传入工作区根目录名。

`identity` 原文不落库、不写日志。单机或 Controller 在身份记录中保存可空的 `namespace` 并建立索引，省略时存 `NULL`。管理端据此分组，无需遍历目录或解析标识。节点本地按 `identity_hash` 分配 UID，使用同号的私有主组（GID 等于 UID）。命令与文件操作共用这套映射。知道哈希值不会获得访问权。

### 哪些操作需要持久化

| 操作 | 处理方式 |
| --- | --- |
| 从身份定位本地目录 | 纯计算。无需查询 SQLite、PostgreSQL 或 Redis，无需分配目录 ID 或维护路径映射表 |
| 读取不存在的文件 | 不创建目录、不分配 UID。首次需要写入或执行时再初始化 |
| 获取 Linux UID | [启动时恢复映射](../internal/identity/registry.go)，常规请求查进程内存。[首次分配](../internal/identity/allocator.go)先持久化再开放使用，避免 UID 冲突 |
| 确定所属 Worker | 单机省略。集群按 `identity_hash` 保存节点归属。路由缓存命中且访问 Token 有效时，直接访问原节点 |
| 策略、审计与活跃时间 | 配置持久化，Worker 使用本地策略快照。管理变更与审计同事务提交。普通活跃时间合并写入，清理前复核活动状态 |

目录寻址和 UID 分配相互独立。UID 属于节点本地资源，必须从可用池中唯一分配，不能直接截断哈希作为 UID。

清理前阻止新任务进入，确认所有进程与活动会话结束，删除目录后再归还 UID。任务仍活跃时手动删除返回 `409 busy`，定时清理跳过。清理完成后，同一个身份再次写入会在同一相对路径创建空目录。

## 2. 部署与存储

### 运行角色

同一份 `runboxd` 通过拟议的 `--role` 切换角色。`minimal`、`toolbox`、`full` 决定[镜像内的开发工具](toolchain.md)，各角色独立选择所需镜像。默认以单容器运行。

| 角色 | 职责 | 数据位置 |
| --- | --- | --- |
| `standalone` | 直接处理所有执行和文件请求，可选开启管理端 | 一个持久卷保存 `workspaces/` 和 `state/` |
| `controller` | 认证、节点注册、调度、签发访问 Token、下发策略和汇总指标，承载管理端 | PostgreSQL 保存控制面状态，Redis 保存可重建状态 |
| `worker` | 校验请求、管理本地 UID 和进程、执行命令、提供文件与会话接口 | 每个节点独占持久卷，保存工作目录与本地 UID 数据库 |

单机的 GORM 存储支持 SQLite 或 PostgreSQL，缓存独立选择进程内存或 Redis，四种组合均可用。默认 SQLite 文件位于 `RUNBOX_ROOT/state/runbox.db`。选择外部数据库后仍须持久化工作目录。多个实例连接同一数据库不会自动形成集群。

集群中，PostgreSQL 保存节点、唯一的身份归属、租约、策略、Token 摘要、加密的集群 Join Token 与审计。Redis 用于心跳、负载、调度协调和缓存失效通知。Redis 清空后从持久状态和新心跳恢复。文件内容、终端输入与任务输出留在 Worker。多个 Worker 不得同时读写同一工作区根目录。

拟议启动参数为 `RUNBOX_DB_DRIVER`、`RUNBOX_DB_DSN`、`RUNBOX_CACHE_DRIVER` 和 `RUNBOX_REDIS_URL`。启动时校验角色与依赖组合。变更数据库类型需暂停写入、备份、迁移并核对记录，切换连接后重启。连接失败时禁止直接启用空库。

### 作为其他网站的一部分部署

接入方在自己的编排文件中将业务后端和 Runbox 声明为独立服务。

1. 部署时为可信后端生成业务 Token。通过 `RUNBOX_TOKEN` 注入，或用 `RUNBOX_TOKEN_FILE` 指向挂载的文件。镜像可跨部署复用，构建参数和镜像层不含 Token。
2. 在私有服务网络内，业务后端使用 `RUNBOX_URL=http://runbox:8099`，等待 `GET /ready` 成功。为 Runbox 挂载持久卷到 `/workspace`。仅内部使用时无需向公网发布端口。
3. 后端沿用网站登录体系，从授权后的业务对象获取 `identity`，多租户部署同时传入 `namespace`。普通执行无需管理权限。接入集群时将 SDK 入口指向 Controller，并确保后端能直连各 Worker。
4. 平台需要管理配置时，启用管理 API 并为平台单独签发仅含所需权限的 Token。内嵌 Admin 可以独立关闭。

### Worker 如何加入集群

**每个集群共用一个长期有效、可轮换的 Join Token。** Controller 首次初始化集群时自动生成，也可通过 `RUNBOX_JOIN_TOKEN` 指定初始值。多个 Worker 可以同时使用它注册，各自使用独立的 HTTPS 地址和持久卷。每台 Worker 注册后获得独立的 Node Token，用于心跳、续租和重连。扩容无需逐台签发凭据。

持有 Join Token 的 Worker 可以申请加入。默认采用**人工审批**，需在 Controller 启用管理 API，由管理员核对地址和卷标识后放行。受信内网可开启**自动批准**，新 Worker 通过检查后即可接受调度。切换策略只影响新申请，已有待审批节点仍需明确批准。暂停加入只阻止新注册，已登记节点照常运行。

#### 1. 一键生成加入命令

在集群管理后台打开「节点 → 添加 Worker」，确认 Worker 的 HTTPS 地址，点击**生成加入命令**。Admin 使用当前 Join Token 填好完整命令。管理员点击**复制命令**，粘贴到目标主机执行即可。生成或复制命令不改变 Token，之前的扩容配置仍然有效。

| 表单项 | 默认行为 |
| --- | --- |
| Controller 地址 | 从集群配置读取 Worker 可访问的 HTTPS 注册入口，缺失时提示配置。不能直接使用浏览器所在的管理端地址 |
| Worker 地址 | 填写 SDK 可直连的 HTTPS 地址，自动填入 `RUNBOX_ADVERTISE_URL`。部署环境已提供该变量时可留空 |
| 启动方式 | 默认生成 Docker 命令。目标机已安装 `runboxd` 时可选直接启动 |
| 高级选项 | 默认使用与 Controller 同版本的 `full` 镜像，也可选 `minimal` 或 `toolbox`。自动生成独立的容器名和卷名，允许调整端口和资源限制 |

Admin 与第三方平台通过 `GET /admin/v1/cluster/join` 获取加入配置。该接口只返回元数据，默认采用以下设置。

```json
{
  "controller_url": "https://controller.example.com",
  "enabled": true,
  "approval": "manual",
  "token_id": "join-01"
}
```

- Join Token 默认遮罩。显示、复制或生成含凭据的命令时，调用 `POST /admin/v1/cluster/join/reveal`。Controller 单独校验读取加入凭据的权限，记录审计并返回 `Cache-Control: no-store`。Admin 只在内存中保留原文，关闭弹窗或收到轮换通知时清除。
- Admin 使用固定模板，校验地址、名称和端口并按目标 Shell 转义参数。只允许选择受信镜像。命令不包含管理 Token、业务 Token 或数据库凭据。编排平台已注入机密变量时可复制不含原文的命令。
- 页面按 Worker 地址定位新注册事件，登记后按 `node_id` 跟踪「待审批」「检查中」「已就绪」或失败原因。未指定地址时展示新登记的节点列表。多个节点共享一个 Token 编号，不能用它区分节点。

#### 2. 在目标主机执行命令

以下是 **Docker** 模式的生成示例。假设同机反向代理已将 `https://worker-03.example.com` 转发到 `127.0.0.1:8099`。文档用 `<join-token>` 隐去实际值，复制的完整命令已填好当前集群的 Join Token，无需挂载 Token 文件。

```bash
RUNBOX_JOIN_TOKEN='<join-token>' docker run -d --name runbox-worker-03 \
  --restart unless-stopped --read-only --tmpfs /tmp:rw,exec,nosuid,size=1g \
  --cap-drop ALL --cap-add CHOWN --cap-add FOWNER --cap-add SETUID \
  --cap-add SETGID --cap-add DAC_OVERRIDE --cap-add KILL \
  --security-opt no-new-privileges:true --memory 2g --cpus 2 --pids-limit 256 \
  -p 127.0.0.1:8099:8099 -v runbox-worker-03-data:/workspace \
  -e RUNBOX_ROOT=/workspace -e RUNBOX_JOIN_TOKEN \
  -e RUNBOX_CONTROLLER_URL=https://controller.example.com \
  -e RUNBOX_ADVERTISE_URL=https://worker-03.example.com \
  xy200303/runbox:v0.4.0 --role=worker
```

选择**直接启动**时，目标机需已安装同版本的 `runboxd`，并准备好独占持久卷和 HTTPS 入口。以下环境变量只对本次启动生效。

```sh
RUNBOX_CONTROLLER_URL=https://controller.example.com \
RUNBOX_ADVERTISE_URL=https://worker-03.example.com \
RUNBOX_JOIN_TOKEN='<join-token>' \
RUNBOX_ROOT=/workspace \
runboxd --role=worker
```

- `RUNBOX_CONTROLLER_URL` 是 Worker 发起注册、心跳和续租的控制面入口。节点接口 `/cluster/v1` 只向受信的节点网络开放。通过 HTTPS 校验 Controller 的证书与主机名，私有 CA 需预先加入信任库。参见 [RFC 6750 的传输要求](https://www.rfc-editor.org/rfc/rfc6750.html#section-5.2)。
- `RUNBOX_ADVERTISE_URL` 是 Controller 返回给 SDK 的节点地址。若表单留空，直接启动时继承主机环境变量，Docker 命令用 `-e RUNBOX_ADVERTISE_URL` 传入主机已有的值。缺少有效的 HTTPS 地址时，在注册前提示补充地址。即使 Worker 能连接 Controller，也需要从 SDK 所在网络验证该地址可达。
- `RUNBOX_JOIN_TOKEN` 只在 Worker 首次注册时必填。复制前提示完整命令含有长期凭据，剪贴板、Shell 历史和容器配置可能留存原文。批量部署推荐由编排平台注入机密变量。Worker 从进程环境移除该变量，不将 Join Token 写入节点状态库、日志或沙箱进程环境。注册完成后可从该节点的部署配置移除变量。

#### 3. 注册并接受调度

1. 新 Worker 检查 `RUNBOX_JOIN_TOKEN`。缺失或为空时拒绝注册并提示缺少该变量。Worker 在独占卷上生成并持久化 `volume_id`，用 `Authorization: Bearer <join-token>` 调用 `POST /cluster/v1/nodes/join`，上报卷标识、服务地址、版本、工具和资源限制能力。
2. Controller 在注册事务内确认允许加入、Join Token 属于当前集群且仍有效，校验节点地址、登记卷归属并分配稳定的 `node_id`。多个独立节点可并发使用同一 Token。地址或卷标识冲突时返回 `409`，不得覆盖已有节点或重新签发其凭据。
3. Controller 返回集群标识、`node_id` 和仅限本节点使用的 Node Token。Worker 将重连所需信息保存到持久卷中仅服务进程可读的节点状态数据库。人工审批时，`pending` 节点只可查询自身状态和上报心跳，管理员通过 `POST /admin/v1/nodes/{id}/approve` 批准。自动批准时直接进入检查阶段。
4. 获批后，Worker 获取访问 Token 验签公钥与策略快照，确认卷可用，完成能力检查并上报首次有效心跳。核验通过后节点进入 `ready`，调度器才会为它分配新身份。SDK 仍然直接向 Worker 发送命令、文件和终端流量。

#### 4. 重连与退出

| 场景 | 行为 |
| --- | --- |
| 正常重启 | 已登记的 Worker 使用原卷中的 `node_id` 和 Node Token 自动重连，核对集群、卷标识和租约，重新同步策略。即使部署配置仍保留 `RUNBOX_JOIN_TOKEN`，也不再次注册 |
| 轮换 Join Token | 旧值立即失去注册权限。更新扩容模板和编排平台的机密变量即可，已登记的 Worker 无需重启。若怀疑凭据泄露，还需检查近期注册记录并撤销异常节点 |
| 心跳中断 | Worker 定期调用 `POST /cluster/v1/nodes/{id}/heartbeat`。例如每 5 秒一次，连续 3 次缺失后停止新分配。Worker 退避重连，已有工作区按[租约规则](#故障与迁移)处理 |
| 注册响应或 Node Token 丢失 | 核对管理端登记状态。Join Token 无权接管已登记的卷或补领 Node Token。管理员核验原卷、确认旧节点已停止写入并撤销失效登记后，才能授权重新绑定 |
| 节点退出 | 先调用 `POST /admin/v1/nodes/{id}/drain` 停止新分配。迁走已有工作区并确认无活动租约后，调用 `DELETE /admin/v1/nodes/{id}` 注销节点、撤销 Node Token，保留磁盘数据。待审批节点可直接拒绝并注销 |

## 3. 集群路由与 Worker 直连

目录哈希能确定卷内路径。文件实际位于哪块卷，则取决于首次调度和后续迁移。节点增减时保留现有分配，避免对节点数取模导致同一身份突然访问空目录。

```mermaid
sequenceDiagram
    participant S as 业务后端与 SDK
    participant C as Controller
    participant W as Worker
    opt 首次访问或访问 Token 即将过期
        S->>C: POST /v1/routes/resolve
        C->>C: 校验身份权限并复用或创建节点分配
        C-->>S: Worker 地址、短期访问 Token、有效期
    end
    S->>W: HTTP 流式上传
    W->>W: 验证 Token 和租约，按身份哈希定位目录
    S->>W: 执行命令、创建任务或打开终端
    W-->>S: 输出流、任务日志或终端帧
    S->>W: HTTP 下载或 Range 读取
    W-->>S: 文件字节流
    W-->>C: 心跳、资源摘要、策略应用结果
```

### 首次分配与复用

1. Worker [加入集群](#worker-如何加入集群)后用 Node Token 上报心跳、可用槽位与剩余容量。仅 `ready` 节点参与新身份分配。
2. SDK 携带业务 Token 和[身份请求头](#身份请求头)请求路由。Controller 校验租户范围与操作权限，按完整身份计算 `identity_hash`。已有分配只定位原节点。新身份在健康、允许接收新任务且满足能力要求的节点中，按内存、CPU、磁盘余量和执行槽位选择。
3. PostgreSQL 用 `identity_hash` 唯一约束和事务登记分配。并发首次访问只产生一个有效归属。Worker 确认卷、租约和策略已就绪后才签发可用路由。准备失败可重复确认，避免分配出两个可写副本。
4. SDK 按部署入口和 `identity_hash` 缓存节点归属。每个客户端独立缓存短期访问 Token，按身份合并并发刷新。两个客户端使用不同的业务 Token 访问同一工作区时，分别获取短期访问 Token，轮换或撤销互不影响。缓存命中后复用 Worker 连接，普通数据请求无需访问 Controller、PostgreSQL 或 Redis。

[集群联调指南](cluster-v0.4.0.zh-CN.md)包含实测接口、SDK 配置和测试复现步骤。`expires_in` 以秒为单位。Controller 根据接入网络返回可达地址，业务 Token 只发送给配置的可信入口。

```http
POST /v1/routes/resolve HTTP/1.1
Authorization: Bearer <token>
X-Runbox-Namespace: company-a
X-Runbox-Identity: alice
```

```json
{
  "node_id": "worker-03",
  "endpoint": "https://worker-03.example.com",
  "access_token": "<short-lived-worker-token>",
  "expires_in": 900
}
```

Controller 将 `identity_hash` 写入短期访问 Token（JWT）的 `sub`，具名租户同时写入 `namespace` 声明。直连 Worker 时 SDK 只发送 `Authorization: Bearer <access_token>`。Worker 本地验证签名、目标节点、权限和有效期，核对租约绑定的命名空间与身份哈希，再用 `sub` 定位目录。拒绝通过额外请求头或参数覆盖租户和标识。客户端只接受可信路由返回的地址，禁止跨域重定向携带 Token。

### 数据传输

- **后端直连。** 文件上传下载、执行、增量日志、WebSocket、MCP 和会话调用都发往所属 Worker。业务后端需要转发 HTTP 请求时，边读边写，传递取消信号与背压。中间层无需临时文件。目标 Worker 在目标目录暂存完整上传，再原子替换，失败时清理。
- **浏览器直传。** 后端调用 `POST /v1/transfers` 并指定 `presign: true`，获得单次使用的预签名 URL。网页按原方法和完整 URL 访问 Worker。JWT 只在后端使用。签名覆盖请求方法、数据入口、来源、文件路径、授权标识与过期时间。Worker 按授权记录核对卷、身份、权限与大小，原子核销凭证。每次重试和分段读取分别签发。旧版一次性 Bearer 凭证仍适用同一授权模型。
- **受限网络。** Worker 无法直接暴露时，使用可独立扩容的数据网关，按已授权节点转发流量。Controller 只处理路由和管理元数据，禁止将其配置成上传、终端或日志代理。

### 故障与迁移

| 情况 | 处理规则 |
| --- | --- |
| 访问 Token 过期或路由失效 | SDK 重新解析路由。仅自动重试可安全重放的读取。执行、创建任务、写入等请求若结果未知，将不确定状态交给调用方 |
| 节点进入 `draining` | 停止分配新身份，已有身份继续访问，等待活动任务结束或由管理员显式停止 |
| 心跳丢失或卷不匹配 | 保留原分配并报告不可用。禁止将既有身份静默指向新建的空目录 |
| Controller 或 Redis 暂时不可用 | 短期访问 Token 和本地租约均有效时可继续直连。无法确认新归属时暂停分配。租约到期停止受理请求，隔离仍在写入的进程 |
| 计划迁移或备份恢复 | 暂停接入，停止源端进程并确认旧节点已失去写权限，复制或恢复卷，校验文件和 UID，再切换归属并签发新 Token |

租约代次由控制面维护，用于拒绝已失效的节点授权。迁移前必须确认旧写入者已经停止，网络失联本身不足以证明这一点。长连接需续期或到期断开。本轮不承诺跨节点热迁移、自动恢复内存会话或多 Controller 高可用。

## 4. Agent 接口与 SDK

Go、Python、Node 保持相同的业务操作。单机直连，集群由 SDK 内部解析路由、复用连接并刷新访问 Token。集群接入时，Go 设置 `Cluster: true`，Python 设置 `cluster=True`，Node 设置 `cluster: true`。通过 `GET /v1/capabilities` 标明角色、协议、工具与可用限制。能力发现用于选择节点和工具，SDK 不探测或回退到旧版协议。

执行客户端和管理客户端分别传入符合用途的 Token。三种 SDK 共用以下参数约定。

| SDK | 鉴权 | 工作区标识 | 可选租户 |
| --- | --- | --- | --- |
| Go `ClientOptions` | `Token` | `Identity` | `Namespace` |
| Python `Client` | `token` | `identity` | `namespace` |
| Node `ClientOptions` | `token` | `identity` | `namespace` |

以下为 v0.4.0 的 Python SDK 设计示例。只用单标识时，省略 `namespace` 参数即可。切换到同租户的另一个独立项目时，由业务后端传入另一个 `identity`。

```python
import os

from runbox import Client

with Client(
    os.environ["RUNBOX_URL"],
    token=os.environ["RUNBOX_TOKEN"],
    namespace="company-a",
    identity="alice",
) as client:
    client.write_text("main.py", "print(6 * 7)\n")
    print(client.exec("python main.py")["stdout"])
```

| 能力 | 接口与生命周期 |
| --- | --- |
| 前台执行 | `POST /v1/exec` 或 `POST /v1/exec/stream`。流式输出使用 NDJSON，请求取消时停止执行 |
| 后台任务 | `POST /v1/jobs` 返回任务 ID。提交成功后断开连接仍可执行。按 `next_offset` 续读日志，`dropped_bytes` 标明缺口。任务状态与环形日志保留在节点内存 |
| 交互式终端 | `GET /v1/terminal` 升级为 WebSocket，支持输入、调整窗口和中断，断开时结束 |
| 文件与补丁 | `/v1/text` 按行读、整文件写、精确替换。`POST /v1/patch` 使用 `git apply`。`/v1/path`、`/v1/files/batch` 与 `/v1/archive` 负责[流式传输](#相对路径上传与下载) |
| MCP | `/mcp` 使用 Streamable HTTP，直接连接 Worker，与 HTTP 复用同一套权限、身份和资源控制 |
| 可复用会话 | 通过 `/v1/sessions` 按需启动 Shell、Python 或 Node 进程，显式创建、执行和关闭，设置空闲与总时限。会话 ID 只选择当前身份下的进程。普通执行仍独立启动 |

文本编辑采用原文匹配和可选起始行，整批替换按同一份原文定位。单次文件替换原子提交。多个写入都可能成功，最后一次实际写入决定内容。调用方协调并发与顺序，接口无需文件版本号或先读后写。

搜索由 Agent 通过执行接口调用 `rg`、`grep`、`find` 等标准命令。差异比较用 `git diff` 或 `diff`，中文排版在具备 TeX 工具链的镜像中用 `latexmk -xelatex`。保留工具原名及官方简称，不新增搜索 HTTP 接口、MCP 搜索工具或镜像内自定义读写命令。

使用 Go、HTTP、WebSocket 和 MCP。优先优化目录扫描、排队、进程启动和连接复用。后续若评估 gRPC 或 Rust，以相同场景下的端到端延迟、吞吐、内存与维护成本为依据。

### 相对路径上传与下载

调用方提供相对于当前工作区根目录的完整路径，单个文件的路径须包含文件名。上传返回的 `path` 可以直接用于下载、编辑、执行和删除。命令在同一工作区生成的文件也可按相对路径直接下载，无需先登记或获取文件 ID。

| 操作 | v0.4.0 请求示例 | 行为 |
| --- | --- | --- |
| 上传单文件 | `PUT /v1/path?path=project/data/input.csv` | 直接流式写入请求体。按当前身份权限创建缺失的父目录，创建返回 201，覆盖返回 200，响应包含 `path` 和 `size` |
| 下载单文件 | `GET /v1/path?path=project/data/input.csv` | 返回原始字节流，支持 `Range` 分段读取。`HEAD` 对同一路径执行相同授权检查 |
| 下载整个目录 | `GET /v1/archive?path=project/data` | 递归收集可下载的普通文件，按工作区相对路径输出 tar 流。可重复提供 `path` 选择多个文件或目录 |
| 批量上传 | `POST /v1/files/batch` | multipart 中每个文件对应一个独立的目标路径，可上传多个不同目录下的同名文件 |

三种 SDK 将远端路径与本地文件或流分开传入。下面的 v0.4.0 Python 示例在已绑定身份的客户端中使用同一个远端路径。`source` 和 `destination` 分别是调用方的可读和可写二进制流。

```python
remote_path = "project/data/input.csv"
client.upload_stream(remote_path, source)
client.download_path_to(remote_path, destination)
```

单文件上传使用 `application/octet-stream`。v0.4.0 移除固定写入 `files/` 的旧单文件接口。批量上传和命令附件先传有大小限制的路径清单，再按顺序传文件流。每项显式声明 `path`，存储位置只由该字段决定。先校验所有路径与重复项，再按文件逐个提交。中途失败时已提交的文件保留，返回已完成项和失败位置。附件上传失败时不启动命令。

### 文件操作使用身份权限

v0.3.0 的[命令执行器](../internal/executor/process_linux.go)在 Linux 下切换用户。[上传与下载](../internal/workspace/files.go)则由服务进程打开文件，上传时再设置属主。v0.4.0 要求**实际打开、读取、写入和提交文件的进程，与该身份执行命令的进程使用相同的 Linux 权限**。

1. **确定身份。** 单机根据已授权的 `namespace` 和 `identity` 计算 `identity_hash`，集群 Worker 从已验证的访问 Token 取得同一哈希。节点从本地映射取得 UID/GID。禁止调用方指定系统用户、宿主机根目录或其他工作区。只读请求遇到未初始化的身份直接返回 404。
2. **先降权，再访问。** 特权进程只负责身份分配、首次创建私有工作区根目录和启动子进程。文件服务在独立子进程中使用目标 UID/GID、与命令一致的附加组和 `umask`，清除可绕过文件权限的能力。禁止继承特权进程预先打开的用户文件或在共享 HTTP 进程中切换用户。无法取得正确身份时拒绝服务，禁止以 root 重试。
3. **统一执行。** 同一身份的文件子进程可在空闲超时前复用，禁止跨身份复用。上传、下载、文本编辑、目录列表、删除、归档、执行附件和产物读取均走这条路径。文件数据通过有界流传输，取消时停止读写。操作期间占用 UID，销毁工作区或回收 UID 前先结束相关进程并关闭文件句柄。
4. **尊重系统权限。** 目录遍历、创建和读写由内核按[文件系统身份与权限](https://man7.org/linux/man-pages/man7/path_resolution.7.html)和 [ACL](https://man7.org/linux/man-pages/man5/acl.5.html)判定。新文件按所在目录的默认 ACL、创建模式与适用的 `umask` 生成。接口不自动修改现有目录或文件的权限来让请求成功。
5. **原子覆盖。** 新内容流式写入目标目录内独占创建的临时文件，完整接收后再原子替换。由于 [rename 的权限检查涉及父目录](https://man7.org/linux/man-pages/man2/rename.2.html)，覆盖已有文件时还要以该身份无截断打开原文件确认可写。保留原有普通权限位及访问 ACL，不继承特权位。无法安全保留时拒绝覆盖。取消、超限或提交失败时清理临时文件，原文件保持不变。

### 路径边界与越权防护

- **逐次授权。** 持有业务 Token 的可信后端能选择身份，必须先验证用户对相应业务对象的权限。不得把业务 Token 交给浏览器或透传用户指定的身份。文件服务[逐请求校验权限](https://cheatsheetseries.owasp.org/cheatsheets/Authorization_Cheat_Sheet.html#validate-the-permissions-on-every-request)。浏览器的一次性传输 Token 绑定身份、路径与操作，单文件授权不能用于目录归档、其他路径或反向传输。不同 Token 通过鉴权后，同一身份适用相同的文件系统权限。
- **统一路径格式。** URL 参数按协议解码一次，清单和 SDK 接收原始 UTF-8 相对路径，分隔符统一为 `/`。拒绝绝对路径、盘符、反斜杠、控制字符、空路径段、`.` 和 `..` 路径段。单文件请求只允许一个 `path`。校验、Token 授权检查与文件操作使用同一份路径，禁止二次解码、静默截断或改名。
- **限制实际文件访问。** 从可信工作区根目录句柄出发，创建目录、打开、归档、替换和删除都使用相对句柄操作。Linux 可用 [openat2](https://man7.org/linux/man-pages/man2/openat2.2.html) 约束路径位于根目录下、禁止跟随符号链接和跨挂载点。核对已打开对象的类型，文件传输只处理普通文件。拒绝指向符号链接或特殊文件的显式请求，递归归档跳过此类条目。使用路径受限的传输 Token 时，文件服务还需拒绝具有多个硬链接的文件。避免先校验字符串再按绝对路径重新打开导致的[并发路径替换风险](https://go.dev/blog/osroot)。
- **错误可区分。** 路径格式错误返回 400，未通过鉴权返回 401，权限不足返回 403，工作区内目标不存在返回 404，超出传输限制返回 413。响应不泄露宿主机路径、其他身份的文件信息或内部 UID。流开始后发生错误时中止传输，客户端不得把残缺内容标记为成功。

## 5. 管理端与认证

### 入口与 Token

拟使用 `8099` 作为单机和 Worker 的数据入口、Controller 的路由解析入口。管理 API 与 Admin 共用独立的 `8100` 监听端口，默认关闭。启用后默认仅向宿主机回环地址发布，通过受保护的内网或 HTTPS 入口访问。`RUNBOX_ADMIN_ENABLED` 控制管理服务，`RUNBOX_ADMIN_UI_ENABLED` 控制页面。Worker 不开放管理登录。

所有调用方使用同一套 Token 认证。服务根据 Token 的签发用途、允许访问的服务、租户范围、操作权限和有效期授权。每个长期 Token 可以独立轮换或撤销。`namespace` 和 `identity` 只用来选择业务工作区，不能用于登录。

| 用途 | 使用者 | 授权范围 |
| --- | --- | --- |
| 业务调用 | 可信业务后端 | 在单机执行获准的数据操作，或向 Controller 请求路由 |
| Admin 登录 | 运维人员 | 使用有管理权限的 Token 换取短期会话。默认无需用户名和密码 |
| 管理 API | 第三方平台后端 | 只访问获授权的管理操作和身份范围 |
| 节点加入 | 新 Worker | 集群共享的 Join Token 通过 `RUNBOX_JOIN_TOKEN` 注入，仅用于注册新 Worker，无管理和工作区访问权限 |
| 节点通信 | 已登记的 Worker | 使用专属 Node Token 重连、上报心跳、接收策略与续租，不可用于注册其他节点 |
| Worker 直连 | SDK | 使用 Controller 签发的短期访问 Token，在指定节点上对指定身份执行获准操作 |
| 一次性文件传输 | 浏览器 | 使用绑定路径与操作的一次性 Token 完成一次上传或下载 |

管理权限与数据权限分别授予。只读监控权限不能读取用户文件，业务执行权限不能修改系统配置。无效或过期 Token 返回 401，权限不足返回 403。

**租户授权。** 签发业务或管理 Token 时可限定允许的命名空间。仅授予某个租户的 Token 无权访问单标识工作区。服务端在返回数据或产生副作用前校验范围。管理查询省略租户筛选条件时，列表、统计和审计只覆盖获授权的范围。按哈希或任务 ID 直接访问时也要核对资源归属。

**初始化与轮换**

1. 部署时用 `RUNBOX_TOKEN` 或 `RUNBOX_TOKEN_FILE` 初始化业务调用权限。首次启用管理端时用 `RUNBOX_ADMIN_TOKEN` 或 `RUNBOX_ADMIN_TOKEN_FILE` 初始化管理权限。每组配置只能选择一个来源。两种用途分别注入独立的 Token。
2. 首次启用管理端且未提供管理 Token 时，单机服务或 Controller 在初始化事务中生成一次高熵随机 Token。单机或 Controller 的认证库只保存业务、管理和节点通信 Token 的摘要、编号、权限、时间与撤销状态。自动生成的管理 Token 原文仅通过本机受保护的限时文件提供一次，拟用 `runboxd admin token show` 领取，读取或到期后销毁。
3. 引导配置只在首次初始化时生效。重启或升级不会重新启用已撤销的 Token。管理端可签发多个 Token，查看最后使用时间并独立轮换或撤销。丢失全部管理权限时，运维人员可在受控主机用拟议的 `runboxd admin token reset` 重置管理 Token，撤销旧会话并记录审计。
4. Admin 使用 `HttpOnly`、`Secure` 和 `SameSite` Cookie，校验来源与 CSRF Token，限制登录频率。Token 原文不进入浏览器持久存储、URL、日志或沙箱子进程环境。

**集群加入凭据**

- 为支持反复[生成加入命令](#1-一键生成加入命令)，Controller 除了保存 Join Token 的校验摘要，还保存可解密的密文。加密密钥由部署平台独立提供，与 PostgreSQL 分开保管。密钥不可用时禁止返回原文或自动重置凭据。Worker 的正常重连与心跳无需解密 Join Token。
- `PATCH /admin/v1/cluster/join` 可设置 `enabled` 和 `approval`（`manual` 或 `auto`）。`POST /admin/v1/cluster/join/rotate` 在同一事务中替换 Token 编号、摘要和密文并记录审计。轮换提交后，旧值不能再注册节点。Controller 重启时忽略初始化环境变量中的旧值。
- 查看节点、读取 Join Token、调整加入策略和轮换凭据分别授权。只有拥有对应集群级权限的管理员可以获取 Join Token。读取、轮换、策略变更、注册与审批均记录审计，不记录原文或完整命令。怀疑泄露时可先暂停加入，再轮换和核查节点。

**Worker 验证**遵循 [JWT 安全实践 RFC 8725](https://www.rfc-editor.org/rfc/rfc8725.html)。Controller 持有签名私钥，Worker 仅持有受信公钥，限定签名算法与 Token 用途，校验 `iss`、`aud`、`exp`、身份哈希、权限和租约代次。签名密钥轮换覆盖旧 Token 的有效期。撤销长期 Token 后，Controller 停止为它签发短期 Token。短期 Token 关联签发它的长期 Token 编号。Worker 在收到对应撤销通知或短期 Token 到期时立即停止接受该短期 Token。管理端显示撤销通知的应用状态与剩余有效期。

### 管理 API 与页面

Admin 与第三方平台使用同一组 `/admin/v1` 接口，提供 OpenAPI 描述和 Go、Python、Node 的独立 `AdminClient`。以下为接口分组，管理资源中的 `{identity_hash}` 使用授权范围内的身份哈希。

| 页面 | 拟议接口，省略 `/admin/v1` | 操作 |
| --- | --- | --- |
| 概览 | `GET /overview`、`GET /events` | 查看节点资源、活跃身份、排队时长、拒绝率和告警，通过 SSE 更新 |
| 租户 | `GET /namespaces`、`GET /identities?namespace=company-a`、`GET /overview?namespace=company-a` | 按命名空间查看身份、活跃任务和资源用量。无命名空间的身份单独汇总 |
| 租户策略 | `GET/PATCH /namespaces/{namespace}/policy` | 为租户内的工作区统一设置默认值，展示身份级覆盖 |
| 资源策略 | `GET/PATCH /policies/default`、`GET/PATCH /identities/{identity_hash}/policy` | 配置全局默认值和身份覆盖，查看实际生效来源 |
| 身份与任务 | `GET /identities`、`GET /tasks`、`POST /tasks/{id}/stop` | 查看节点归属、用量与任务状态，授权后停止任务。集群任务引用需包含所属节点与身份 |
| 集群加入 | `GET/PATCH /cluster/join`、`POST /cluster/join/reveal`、`POST /cluster/join/rotate` | [一键生成加入命令](#1-一键生成加入命令)，查看、复制、轮换 Join Token，暂停加入或设置审批方式 |
| 节点 | `GET /events`、`GET /nodes`、`POST /nodes/{id}/approve`、`POST /nodes/{id}/drain`、`POST /nodes/{id}/relocate`、`POST /nodes/{id}/resume`、`DELETE /nodes/{id}` | 跟踪注册状态、审批、查看心跳与卷归属、排空和注销 |
| 配置 | `GET/PATCH /settings` | 校验修改，查看各节点期望值、实际值与失败原因 |
| 访问与审计 | `GET/POST /tokens`、`POST /tokens/{id}/rotate`、`DELETE /tokens/{id}`、`GET /audit` | 管理业务和管理 Token，按 Token 编号、操作者、目标与请求 ID 追踪变更 |

Worker 只上报必要的状态和计数。管理端不汇集命令正文、文件内容或用户日志。平台查询单个任务的输出仍需持有数据访问权限并直连 Worker。

### 动态配置如何生效

可覆盖字段按 **身份策略 → 命名空间策略 → 全局持久化配置 → 环境变量 → 内置默认值** 取第一个已设置的值。单标识跳过命名空间策略。显式的 `0` 与未设置分别处理。所有策略都受宿主机硬上限和管理员授予的权限约束。

| 生效时间 | 示例 | 处理原则 |
| --- | --- | --- |
| 保存后 | 新请求的并发准入、队列长度、上传与输出上限 | 原子切换只读配置快照。降低并发时等待已有任务自然释放 |
| 下次启动任务 | 执行超时、会话限制、网络与进程策略 | 明确显示仍在使用旧策略的任务。同一身份共享的资源组需在安全切换点统一更新 |
| 下次清理 | 保留时长、清理周期 | 跳过活跃身份，缩短保留期前预览影响范围 |
| 重启或重新部署 | 角色、监听地址、数据卷、数据库与缓存驱动、宿主机委派能力 | 在页面标为启动参数。切换持久化后端走迁移流程 |

保存时先校验权限、取值和节点能力，再在事务中写入期望配置与审计记录。单机直接应用。集群由 Controller 通知 Worker 拉取快照，Worker 确认应用后回报结果，重连时主动补齐。页面分别呈现待应用、已生效和失败节点。应用失败时保留最近可用配置，无法满足强制限制的任务拒绝启动。回滚通过重新提交已知可用配置完成，保留操作历史。

## 6. 资源控制与性能

### 基线与优先级

[2026-12-21 测试报告](../website/public/reports/runbox_benchmark_report.pdf)和[原始统计](benchmarks/data/summary.json)记录了 Linux 容器、2 CPU、2 GiB 内存、回环网络和 tmpfs 下的结果。它们用于确定本轮优化顺序，不能作为集群实测值。

| 场景 | 基线观测 | 对应措施 |
| --- | --- | --- |
| `src/` 从空目录增加到 10,000 个文件 | 短命令 P50 从 3.99 ms 增至 75.51 ms，定点读取从 0.58 ms 增至 0.63 ms | 移除执行前的工作区全量扫描，独立测量目录准备、进程启动和输出收集 |
| 8 个执行槽位 | 8 个独立身份约 527.96 次/秒，共用身份约 378.45 次/秒。16 个客户端的拒绝率达 45.16% | 默认由调用方协调并行度。管理员显式启用并发预算时提供可取消的有界等待，区分排队与实际执行耗时 |
| 64 KiB 工作区软配额 | 命令能写入 128 KiB，下一次执行才被拒绝 | 移除滞后的软检查，按节点监控容量。硬上限由卷或文件系统执行 |

### 限制以身份为单位

同一个 `identity_hash` 的前台命令、后台任务、文件进程、补丁进程、终端、可复用会话及其子进程共用预算。节点保留整体上限，并给服务自身和系统预留空间。管理端按 `namespace` 汇总各身份用量。租户默认限制分别应用于每个身份。例如租户默认内存上限为 1 GiB 时，未单独配置的两个身份各自最多使用 1 GiB，仍受节点总上限约束。

| 资源 | 执行机制 | 运行时反馈 |
| --- | --- | --- |
| 内存 | Linux [cgroup v2](https://docs.kernel.org/admin-guide/cgroup-v2.html) 委派子树，按身份设置 `memory.high`、`memory.max`，按需限制交换空间 | 当前用量、峰值、内存压力与 OOM 事件 |
| CPU 与进程数 | `cpu.max`、`cpu.weight`、`pids.max`，进程运行用户代码前完成归组 | CPU 用量、节流时间、进程数和创建失败 |
| 网络 | 支持委派的节点通过 cgroup v2 与 eBPF 过滤 IP 报文并计量。分别配置出站权限与上下行带宽 | 实际启用的规则、流量和限速情况。平台文件传输在 Worker HTTP 层独立计量 |
| 并发与时间 | 调用方自行协调并行度。资源网关按需配置节点和身份并发上限、按身份公平排队，默认不限并发且不排队。任务支持超时和取消 | 队列长度、等待时间、`409 busy`、超时和取消原因 |
| 磁盘与 inode | 采集卷剩余容量和可用 inode，低水位告警并停止新增分配。需要硬上限时接入卷或文件系统配额 | 容量、告警和清理进度，保留删除与释放空间的通道 |

网络策略分为禁网、白名单、仅公网和完全开放。仅公网模式阻断内网、链路本地、云元数据及管理网段，覆盖 IPv4 与 IPv6。平台管理入口始终独立设防。强制策略必须由节点执行，不能只依赖子进程环境变量。

启动时探测可用能力，管理端展示容器总限制与身份级限制的差异。现有 [Compose](../docker-compose.yml) 的 2 CPU、2 GiB 和 256 个进程是整个容器的预算。缺少内核委派或网络权限时，拒绝无法兑现的策略，明确提示缺失能力。保留普通单机模式，不默认开启特权容器或挂载 Docker 套接字。[共享内核的隔离边界](security.md)仍然存在。

### 并发与资源网关

调用方决定同一身份的操作顺序。命令、上传、下载、文本读写、归档、任务、终端和补丁统一经过资源网关。默认不限制并行数，不用工作区锁、进程池容量或文件版本机制串行化请求。只有管理员明确设置并发上限时才按该预算准入。任务状态、日志和停止请求无需等待执行槽位。容器和内核的资源边界仍然适用。

首次并发创建只初始化一份目录和 UID。正常访问共享就绪结果，正在执行或传输的操作持有活动引用，回收时检查引用。同一路径的并发写入各自准备临时文件，以最后成功原子替换的内容为准。读请求持有已打开的文件句柄。并行命令共享 `out/`，自动发现的产物可能重叠，需要精确归属时由调用方分配独立相对路径。

### 文件规模与请求开销

- 移除工作区字节软配额、`RUNBOX_QUOTA_BYTES` 和依赖全目录遍历的写入增长检查。工作区不限制文件总数。请求体、单次上传、批量操作、标准输出和返回附件仍有独立上限。
- 常规执行只为返回产物扫描 `out/`。HTTP、流式执行和 MCP 的 `skip_outputs: true` 允许调用方跳过这一步。无需返回产物的后台任务、终端和补丁跳过快照。
- 大量文件仍会占用 inode，增加备份和清理成本。按周期分批清理过期目录，避免在每次命令前统计文件总量。UID 映射与卷归属异常时停止接入并告警，普通请求不得触发递归改属主。
- 优化[按行读取](../internal/workspace/text_file.go)的分配与复制，使用有界缓冲区，维持 UTF-8、总行数和续读位置语义。统计总行数时仍需读到文件末尾。

## 7. 工程组织

按领域划分外层模块，领域内部按需使用 MVC、应用服务和仓储接口。领域边界决定包结构，删除被替代的实现和冗余适配层。

| 拟议位置 | 责任 |
| --- | --- |
| `cmd/runboxd/` | 解析启动参数、组装角色依赖、启动和优雅关闭 |
| `internal/server/` | Gin 路由、中间件、WebSocket 与 MCP 适配。统一请求上下文和错误映射 |
| `internal/auth/`、`identity/`、`workspace/` | Token 与授权、身份编码与 UID、目录与文件生命周期 |
| `internal/execution/`、`task/`、`session/` | 分离现有 Runner 中的执行编排、后台任务、终端和常驻进程。复用底层 `executor` |
| `internal/node/`、`scheduler/` | 节点注册、健康状态、分配、租约和排空 |
| `internal/resource/`、`policy/`、`settings/` | 内核资源控制、策略合并、配置发布与应用确认 |
| `internal/audit/`、`monitor/` | 管理审计、资源采样、指标与事件 |
| `internal/infrastructure/` | 复用的 GORM 数据库、缓存、存储、通信与事件适配器 |
| `admin/`、`website/` | 运行时管理界面和独立发布的 Fumapress 产品官网 |
| `sdk/`、`deploy/` | 三种语言的执行与管理客户端，三套 Dockerfile。根目录保留 `docker-compose.yml` |

以策略修改为例，`Controller` 解析管理请求，`Service` 检查授权并协调事务，`Model` 校验策略约束，`Repository` 持久化配置与审计，`View` 用响应对象和 Admin 页面呈现实际状态。HTTP 处理器和 MCP 适配器复用相同服务。领域代码通过接口访问基础设施，公开 SDK 独立于 `internal/`。

Admin 基于 [shadcn-admin](https://github.com/satnaing/shadcn-admin) 模板，采用 React、TypeScript、Vite、Tailwind CSS 和 shadcn/ui，TanStack Query 管理服务端状态，Recharts 展示指标，SSE 推送变化。支持中英文与浅色、深色主题。静态产物通过 Go 嵌入二进制，运行时无需单独的 Node 服务。

## 8. 发布与验收

### 版本边界

v0.4.0 采用一套协议、配置和存储模型，遵循[贡献规范](../CONTRIBUTING.md#design-constraints)。允许直接删除旧实现，服务端和调用方一起更新。

| 范围 | v0.4.0 决定 |
| --- | --- |
| 协议与 SDK | 只维护当前接口，不提供旧路由别名、双格式解析、旧 SDK 包装器或自动降级。`/v1` 是接口路径前缀，与产品版本独立 |
| 配置 | 认证配置统一使用 Token 命名，不提供旧参数别名。删除废弃参数和旧默认值分支。配置示例、管理页面与服务校验共用一套字段定义 |
| 状态与目录 | 使用全新数据库和数据卷。保留可空的 `namespace` 字段和租户查询索引，移除旧版 `mode`、`principal` 字段及旧目录查找逻辑。不开发旧库迁移器、目录双读或双写 |
| 发布 | 服务、Admin 与三种 SDK 同批交付，验收针对同版本组合。旧测试报告只作性能基线 |

**旧数据不会自动出现在新目录中。** 两种用法均使用 v0.4.0 的目录编码规则。部署时使用新的数据根目录，保留旧环境及其备份。需要带入的业务文件由调用方按新身份显式导入。新版本不自动清空、改写或接管旧卷。

### 发布验收

| 范围 | 最低验证要求 |
| --- | --- |
| 身份与寻址 | 三种 SDK 和服务端核对三组哈希样例。验证缺少标识、空租户、大小写、重复头、旧 `Principal` 头拒绝、Token 轮换与重启。目录计算零数据库查询，并发首次写入只分配一个 UID |
| 租户隔离 | 使用同名 `alice` 验证无命名空间和两个具名租户的文件、任务、终端、路由缓存与资源预算相互隔离。限制到单租户的 Token 不得通过省略或更改租户、直接传入其他租户的哈希或任务 ID 越权 |
| 按租户管理 | 核对租户筛选、用量汇总与审计范围。修改 A 的默认策略只影响 A 内未设置相应覆盖项的身份，B 和无命名空间的身份保持原策略 |
| 跨 Token 共享 | 在单机和集群分别用 Token A 写入、Token B 读取，同一身份只产生一份目录、一个节点分配和一组资源预算。确认 A、B 在集群中独立获取短期访问 Token。撤销 A 后，A 无法再发起单机请求或获取新的访问 Token。Worker 收到撤销通知后拒绝 A 的旧访问 Token，B 仍能读写原文件 |
| 相对路径传输 | 在工作区根目录与多层子目录上传同名文件，按原路径下载并核对字节。覆盖中文、空格、空文件、Range、批量、附件和目录归档。验证取消和超限时原文件不变 |
| 文件权限 | 在 Linux 核对文件进程与命令的 UID/GID、附加组、权限和 ACL。验证无读权限时下载失败、只读文件无法覆盖、无写权限的目录不能创建文件。验证父目录无遍历权限、降权失败、并发传输与 UID 回收 |
| 路径与授权 | 各入口统一拒绝越界路径、链接跳转、跨挂载访问和传输 Token 越权。覆盖并发目录替换，确认工作区外数据未被读取或改动，错误不暴露实际路径 |
| 大工作区 | 在同一测试环境中交替测量 100、10,000、100,000、300,000 个源文件，独立记录 `out/` 规模。执行和写入路径均无源目录全量扫描。10,000 文件短命令 P50 目标低于 10 ms，[本轮实测](benchmarks/data/v0.4.0/workspace_scale.json)为 3.61 ms |
| 资源与稳定性 | 同一身份多任务共享预算。验证内存压力、CPU 节流、进程与网络限制、超时取消、容量告警及其他身份的可用性。用短时混合负载检查残留进程、内存与文件描述符，本版无需长时间稳定性结果 |
| 生成加入命令 | 验证读取权限、参数校验、重复生成不轮换、节点状态独立更新。分别在 Docker 和已安装 `runboxd` 的主机上执行完整命令及外部注入模式，确认命令不含管理凭据 |
| Worker 入群 | 多个 Worker 并发使用同一 `RUNBOX_JOIN_TOKEN`，各获独立的 `node_id` 和 Node Token。拒绝缺失、空值、错误集群与已轮换的旧值。验证 Join Token 不进入日志、节点状态库或沙箱环境。移除变量或保留旧值后挂原卷重启均可重连 |
| Join Token 轮换 | 核对集群自动生成和显式初始化两种方式。暂停加入或轮换不影响现有节点。核对并发注册与轮换的事务顺序、Controller 重启不恢复旧值、密钥缺失不重置凭据、读取与变更审计不含原文 |
| 节点生命周期 | 验证人工审批、自动批准、地址冲突、卷重复登记、心跳超时和排空注销。未批准或未就绪的节点不能接收工作区。注销只撤销目标节点的 Node Token，其他节点不受影响 |
| 集群与数据传输 | 至少两个 Worker。并发首次解析只有一个归属。对比不同文件大小下 Controller 与 Worker 的字节计数，确认控制面无文件、命令、日志和终端载荷。验证缓存命中无需控制面往返 |
| 故障恢复 | 验证旧租约、节点失联、Redis 清空、Controller 重启、卷错挂、迁移和恢复。测试响应丢失后 SDK 不重复执行命令或写入 |
| 管理与认证 | 验证首次引导、重启、轮换、撤销、越权拒绝、不同用途的 Token 不可混用、传输 Token 单次使用、会话保护、策略部分失败和回滚。核对管理接口与 Admin 权限一致 |
| 同版本联调 | Go、Python、Node 在单机与集群运行相同场景。覆盖 HTTP、WebSocket、MCP、命令、文本编辑、传输和任务。三种镜像分别核验工具清单，`full` 加测中文 LaTeX |

沿用[测试与报告复现流程](benchmarks/README.md)，保留旧数据，新增真实网络和持久卷测试。分别记录冷启动与缓存命中、P50/P95/P99、成功吞吐、拒绝率、资源峰值和隔离检查结果。通过验收后统一发布服务、镜像、SDK、破坏性变更说明和新版 LaTeX 测试报告，官网同步更新。
