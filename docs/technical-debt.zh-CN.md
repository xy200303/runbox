# Runbox 0.6.6 技术债务治理与验证

本次以 `main` 的 `19b66fa` 和当时工作区的 SDK 自动选路、Admin 命名改动为基线。审查的七项工作统一纳入 0.6.6。本文记录代码与本地验证结果，发布状态以仓库的 Release 为准。

## 1. 改动与验收依据

| 范围 | 0.6.6 的行为 | 可复查的用例 |
| --- | --- | --- |
| 迁移中止 | 导出操作在退出时配对释放。取消请求、响应丢失、目标拒收均保留源文件，允许恢复访问和重试 | [传输故障](../internal/daemon/module/transfer/service/migration_test.go) · [请求失败](../internal/daemon/module/cluster/service/migration_test.go) |
| 迁移归属 | 目标端校验完整压缩流后暂存。归属、迁移决定和审计在同一数据库事务提交。确认目标启用后再回收源目录 | [事务回滚](../internal/daemon/module/cluster/model/migration_test.go) · [双节点迁移](../internal/daemon/router/primary_cluster_test.go) |
| 容器回收 | 不持有槽位锁等待状态请求。状态未知时保留容器。连续失败后通过 Docker 确认实例是否已退出，回收前复查并发活动 | [状态探测与槽位变动](../internal/daemon/module/pool/service/reaper_test.go) |
| 分组统计 | 按 Group 和 Namespace 同时筛选，再聚合、分页和检查停止任务的权限。同名 Namespace 独立计数 | [不同组同名空间](../internal/daemon/router/groups_auth_test.go) · [多节点监控](../tests/integration/test_cluster.py) |
| SDK 路由 | 三个 SDK 自动识别集群。显式 ephemeral、stateless 和服务端返回的一次性路由分别取凭证，普通路由仍合并并发查询 | [统一请求与响应样例](../sdk/testdata/routes.json) |
| 空槽位 | 创建失败、显式移除和到期回收后删除空槽。等待者复查索引，避免使用已经摘除的槽位 | [槽位管理](../internal/daemon/module/pool/service/slots.go) |
| 工程维护 | 拆分 CLI、Node SDK、Admin 访问管理、容器池及鉴权存储。权限名、对象动作和位标记共用一份定义 | [权限往返测试](../internal/daemon/module/auth/contract/permissions_test.go) · [CLI 配置](../internal/cli/wizard_test.go) · [Admin 表单](../admin/test/access.test.mjs) |

### 运维注意事项

- 迁移前请一起升级 Server 和 Worker。迁移只暂停当前工作区，普通执行和文件读写仍可以并发进行。对忙碌的工作区请在任务结束后重试。
- `copying` 超时或失败后，主节点持久化中止决定，恢复源端并清理目标暂存。归属已经提交后，主节点重试目标启用和源清理。收到 `migration_pending` 时请保留两端数据卷，确认新路由和文件内容后再下线旧节点。
- 目前迁移支持目录和普通文件。遇到符号链接或特殊条目会停止并保留源目录。迁移不会覆盖目标端已有工作区。
- 已有归属记录的 Group 可从节点身份登记、心跳回执或后续经验证的路由请求补齐。尚未确认分组的旧记录不会被猜测性地归到某个组。需要精确按组统计时，先让对应的 Worker 上线并核对登记信息。
- 保留 `Client` 和 `AdminClient` 两个公共入口。仅指定 `ephemeral` 时仍使用该身份的持久工作区。指定 `stateless` 后，每次调用使用临时工作区。浏览器签名直传保持独立，Worker 凭证留在后端。

### 一次性路由验证

同一客户端、同一身份并发发起 8 次解析。下表是三个 SDK 各自的解析请求数和不同凭证数，能力探测不计入。每行三个 SDK 的两项计数均相同。

| 请求或策略 | Go | Python | Node.js |
| --- | ---: | ---: | ---: |
| shared | 1 | 1 | 1 |
| dedicated | 1 | 1 | 1 |
| ephemeral，挂载持久工作区 | 8 | 8 | 8 |
| ephemeral，stateless | 8 | 8 | 8 |
| 服务端返回 one_shot | 8 | 8 | 8 |
| 服务端返回 stateless | 8 | 8 | 8 |

### 代码组织

原审查中的六个千行文件均已拆分。CLI 向导入口从 1,643 行降至 640 行，命令入口从 1,010 行降至 457 行。Node SDK 入口只保留 15 行导出。Admin 访问管理入口为 613 行，容器池管理器为 416 行，鉴权存储入口为 168 行。分拆后的实现仍计入覆盖率。

### 验证记录

在仓库根目录运行 `make coverage` 可重新生成统计。两个模块均使用 `-count=1` 避免缓存中旧代码的位置影响计数。

在 Windows 上以 `-coverpkg=./internal/...,./cmd/...,./admin` 采集根模块跨包语句覆盖率，按代码块去重。Go SDK 单独采集。覆盖率反映本机测试执行到的语句，不代表所有平台的可靠性。

| 范围 | 基线 | 0.6.6 已覆盖语句 / 总数 | 0.6.6 覆盖率 |
| --- | ---: | ---: | ---: |
| 根模块所选生产包 | 53.6% | 7,654 / 13,313 | 57.5% |
| 集群 | 49.5% | 1,032 / 1,728 | 59.7% |
| 策略 | 13.3% | 310 / 578 | 53.6% |
| 容器池 | 71.5% | 537 / 743 | 72.3% |
| 传输 | 68.1% | 574 / 834 | 68.8% |
| Go SDK 的 runbox 包 | 47.4% | 627 / 963 | 65.1% |
| 其中 admin.go | 6.0% | 174 / 201 | 86.6% |

- 两套 Go 模块的测试、静态检查及依赖一致性检查通过。Go SDK 全包和容器池、传输、集群及路由的重点用例通过竞态检测。Python 通过 25 项，Node SDK 通过 23 项，Admin 通过 6 项。在 Linux 容器内另跑传输服务的 6 项测试，覆盖中断、跨重启恢复、符号链接保护、清理和 UID 释放。浏览器测试覆盖单机和集群登录、角色切换、分组选择、重新打开表单、令牌轮换、配置回退、审计和 Worker 加入。
- Docker 集群使用 PostgreSQL、Redis、TLS 和多个 Worker。三个 SDK 分别并发上传 12 次，普通路由各解析一次。验证了命令、WebSocket、MCP、跨节点监控、撤销、Redis 暂时不可用、重启和点对点迁移。测试中主节点文件流量计数为 0。该结果只说明这组请求走了直连路径。
- 复用了本地 0.6.5 minimal 运行环境，换入本次 Linux 二进制和内嵌 Admin。基础镜像层下载过慢，未将完整 Dockerfile 重建计作通过。未执行长期压测、完整三档工具链镜像构建或远程发布。
- [工程检查](../scripts/check_project.py) 覆盖本地 Markdown 与 MDX 文档链接、公共 Docker 构建阶段。版本号由 [发布检查](../scripts/verify_release.py) 校验。CI 和发布仍需手动触发。

---

以下保留原审查的复现依据与拆分动机。旧行为和文件规模属于审查基线，当前实现与验证结果见上文。

## 2. 基线中的发布风险

### 2.1 迁移中止后需要释放源工作区

[导出逻辑](https://github.com/xy200303/runbox/blob/19b66fa600cd88f113d5c0dccb182dce247c8374/internal/daemon/module/transfer/service/service.go) 在开始时调用 `BeginRemoval`。[执行器](https://github.com/xy200303/runbox/blob/19b66fa600cd88f113d5c0dccb182dce247c8374/internal/executor/service/jobs.go) 将该身份标为移除中，并登记一项待结束的工作。导出失败会调用 `end(false)`。导出成功后，如果目标拒绝导入，[发送方](https://github.com/xy200303/runbox/blob/19b66fa600cd88f113d5c0dccb182dce247c8374/internal/daemon/module/cluster/service/worker_node.go) 调用的 [AbortExport](https://github.com/xy200303/runbox/blob/19b66fa600cd88f113d5c0dccb182dce247c8374/internal/daemon/module/transfer/service/service.go) 是空函数。

临时测试 `TestAuditAbortAfterExport` 在独立工作区写入文件，将导出流完整写入 `io.Discard`，调用中止后再写入、再次导出。两步分别返回 `workspace is being removed or runner is shutting down` 和 `workspace has active operations`。这个分支还会留下未配对的等待计数，可能阻塞服务关闭。

**审查时的建议**让导出操作返回一个只属于本次迁移的句柄，提供幂等的完成和中止操作。拿到句柄后立即登记延迟中止，明确提交才走成功分支。先覆盖目标返回非 200、请求取消、响应丢失、重复中止和正常关闭。保持普通命令与文件请求的并发模型不变。

### 2.2 归属切换应先于源数据清理

基线版本的成功路径分布在三个位置。

1. 目标端的 [ImportWorkspaceTar](https://github.com/xy200303/runbox/blob/19b66fa600cd88f113d5c0dccb182dce247c8374/internal/daemon/module/transfer/service/service.go) 直接写入工作区目录，创建或截断文件。中途失败可能留下部分内容。
2. 源端收到 HTTP 200 后执行 [out.commit](https://github.com/xy200303/runbox/blob/19b66fa600cd88f113d5c0dccb182dce247c8374/internal/daemon/module/cluster/service/worker_node.go)，经 [commitDelete](https://github.com/xy200303/runbox/blob/19b66fa600cd88f113d5c0dccb182dce247c8374/internal/daemon/module/transfer/service/service.go) 清理源目录，然后才返回迁移结果。
3. 主节点收到结果后才执行 [CutoverAssignment](https://github.com/xy200303/runbox/blob/19b66fa600cd88f113d5c0dccb182dce247c8374/internal/daemon/module/cluster/service/routes_migrate.go)。[数据库实现](https://github.com/xy200303/runbox/blob/19b66fa600cd88f113d5c0dccb182dce247c8374/internal/daemon/module/cluster/model/store.go) 在当前归属已不等于预期源节点时直接返回成功，未区分已切换到目标和已转到第三台机器。

如果结果丢失或归属事务失败，数据库可能仍指向已清理的源节点。目标上可能已有完整副本。本次没有演练真实断电或数据库故障，不能据此断言文件已经永久丢失。

**建议的顺序**为目标暂存并校验 → 持久记录已准备 → 条件切换归属 → 确认目标可服务 → 异步清理源副本。用迁移任务 ID 做幂等重试，并在切换期处理旧路由。只协调正在迁移的身份，无须给常规写入增加版本号或全局锁。数据流继续由节点间直接传输。

验收应在导入半途、目标返回成功后、数据库提交前后和源清理失败时分别中断。检查重启后唯一可写归属、文件内容、重试结果和残留目录。已有 [成功迁移测试](https://github.com/xy200303/runbox/blob/19b66fa600cd88f113d5c0dccb182dce247c8374/internal/daemon/router/primary_cluster_test.go) 可以复用。

### 2.3 空闲回收要区分“已空闲”和“状态未知”

[回收器](https://github.com/xy200303/runbox/blob/19b66fa600cd88f113d5c0dccb182dce247c8374/internal/daemon/module/pool/service/manager.go) 先看宿主机空闲时间和在途 HTTP 请求数，再向容器查询后台任务、会话与最近活动。只有查询成功才检查这些字段。查询报错后代码仍会清空实例指针并调用删除。

临时测试 `TestAuditTransientProbe` 使用超过空闲阈值的模拟实例，令状态请求失败一次。模拟 Docker 服务收到 **1 次删除**，实例指针已清空。测试没有删除真实容器，也没有测量真实任务损失。

**审查时的建议**在状态未知时跳过本轮回收，记录失败次数和上次成功探测时间。将确认已退出、连续探测失败和正常空闲分开处理。把最长 3 秒的状态请求移出槽位锁，回收前重新确认仍是原实例且没有新请求。测试应覆盖探测期间新请求到达、长时间后台任务、容器已退出及探测恢复。

### 2.4 集群和单机应使用同一个分组筛选条件

[parseMonitorFilter](https://github.com/xy200303/runbox/blob/19b66fa600cd88f113d5c0dccb182dce247c8374/internal/daemon/module/policy/controller/handler.go) 同时产生 Group 和 Namespace。单机查询使用两者，但 [clusterWorkloads](https://github.com/xy200303/runbox/blob/19b66fa600cd88f113d5c0dccb182dce247c8374/internal/daemon/module/policy/controller/handler.go) 与 [集群身份分页](https://github.com/xy200303/runbox/blob/19b66fa600cd88f113d5c0dccb182dce247c8374/internal/daemon/module/policy/controller/handler.go) 只传递 Namespace。[归属查询](https://github.com/xy200303/runbox/blob/19b66fa600cd88f113d5c0dccb182dce247c8374/internal/daemon/module/cluster/model/store.go) 同样只按 Namespace 过滤，[监控汇总](https://github.com/xy200303/runbox/blob/19b66fa600cd88f113d5c0dccb182dce247c8374/internal/daemon/module/cluster/service/routes_migrate.go) 用 Namespace 单独作键。两个业务组使用同名 Namespace 时，Admin 的统计可能合并。

**审查时的建议**由单机和集群共享包含两维筛选条件的查询类型。在归属数据中保留可查询的 Group，明确历史记录如何回填，避免仅凭身份摘要猜测分组。先筛选再分页、聚合。用两个 Group、相同 Namespace、不同负载分别比对概览、任务、身份列表、下一页游标和事件流。

## 3. 基线中的并发和回收问题

### 3.1 一次性路由在并发时会被共享

在同一身份、同一客户端上并发执行 8 次 `resolve`。模拟主节点为每次路由请求生成不同的测试凭证。下表统计 SDK 实际提交的路由解析请求数，不包含能力探测。

| 模式 | Go | Python | Node.js |
| --- | ---: | ---: | ---: |
| 挂载工作区的 ephemeral | 1 | 1 | 1 |
| stateless ephemeral | 8 | 8 | 8 |

[Go](https://github.com/xy200303/runbox/blob/19b66fa600cd88f113d5c0dccb182dce247c8374/sdk/go/runbox/routing.go)、[Python](https://github.com/xy200303/runbox/blob/19b66fa600cd88f113d5c0dccb182dce247c8374/sdk/python/src/runbox/_routes.py) 和 [Node.js](https://github.com/xy200303/runbox/blob/19b66fa600cd88f113d5c0dccb182dce247c8374/sdk/node/src/routes.ts) 都会让并发请求等待同一项未完成的查询。收到 `one_shot` 后只避免后续缓存，已经等待的请求仍共享该结果。这是路由复用现象，不能据此推断创建了同一个执行容器。

**审查时的建议**先统一接口语义。[主节点](https://github.com/xy200303/runbox/blob/19b66fa600cd88f113d5c0dccb182dce247c8374/internal/daemon/module/cluster/service/routes_migrate.go) 对保留工作区的 ephemeral 维持归属，只有 stateless 走单独的动态选址。若保留“一次调用一条路由”的约定，显式 ephemeral 就跳过合并。若由服务端策略决定模式，等待者发现结果为一次性时应各自重新解析。普通共享和独占模式仍应合并查询，写入与执行失败不自动重放。

### 3.2 空槽位让循环扫描成本随历史身份数增加

[getDedicatedSlot](https://github.com/xy200303/runbox/blob/19b66fa600cd88f113d5c0dccb182dce247c8374/internal/daemon/module/pool/service/manager.go) 和 [getSharedSlot](https://github.com/xy200303/runbox/blob/19b66fa600cd88f113d5c0dccb182dce247c8374/internal/daemon/module/pool/service/manager.go) 创建索引项。停止和回收路径会清空实例指针，未见对应的索引项删除。每轮回收复制表内的键和槽位，再逐个检查。峰值过后仍可能持续遍历大量空项。

在确保没有持有者、等待者和正在启动的实例后，再移除同一个槽位。直接按键删除可能让并发请求创建两份实例。建议观察索引项数、活动实例数、每轮扫描耗时和堆占用，配合可控时钟测试身份创建、回收和再次访问。

## 4. 基线中的主要维护成本

现有 [架构边界测试](https://github.com/xy200303/runbox/blob/19b66fa600cd88f113d5c0dccb182dce247c8374/internal/arch_test.go) 已检查跨领域导入、分层依赖和 SQL 所在位置。保留这些约束，优先拆开同一文件内变化原因不同的代码。文件长度用于定位审查入口，不作为强行拆分的标准。

| 入口 | 规模 | 建议的第一步 |
| --- | ---: | --- |
| [CLI 向导](https://github.com/xy200303/runbox/blob/19b66fa600cd88f113d5c0dccb182dce247c8374/internal/cli/wizard.go) | 1,643 行 | 交互表单和无障碍文本模式共享默认值、校验与最终配置生成。用同一批输入验证两种模式产生相同的配置。 |
| [Node SDK](https://github.com/xy200303/runbox/blob/19b66fa600cd88f113d5c0dccb182dce247c8374/sdk/node/src/index.ts) | 1,331 行 | 保留公共导出，按 HTTP 传输、Admin、业务 Client、流式上传拆开。三个 SDK 共用一组脱敏的请求与响应样例。 |
| [Admin 访问管理](https://github.com/xy200303/runbox/blob/19b66fa600cd88f113d5c0dccb182dce247c8374/admin/src/access.tsx) | 1,242 行 | 拆分分组表单、令牌授权与轮换、审计列表。为角色切换、表单重置、分组切换补充组件测试。 |
| [容器池](https://github.com/xy200303/runbox/blob/19b66fa600cd88f113d5c0dccb182dce247c8374/internal/daemon/module/pool/service/manager.go) | 1,087 行 | 先提取可独立测试的回收判断，再分离槽位管理与 Docker 生命周期。 |
| [鉴权存储](https://github.com/xy200303/runbox/blob/19b66fa600cd88f113d5c0dccb182dce247c8374/internal/daemon/module/auth/model/store.go) | 1,042 行 | 按分组、令牌、身份分配拆文件，保留事务入口，测试写入中途失败时的回滚。 |
| [CLI 命令入口](https://github.com/xy200303/runbox/blob/19b66fa600cd88f113d5c0dccb182dce247c8374/internal/cli/app.go) | 1,010 行 | 将令牌子命令及参数校验移到独立文件，保持帮助文本、错误输出和退出码稳定。 |

另外两处改动成本较低。第一，[鉴权契约](https://github.com/xy200303/runbox/blob/19b66fa600cd88f113d5c0dccb182dce247c8374/internal/daemon/module/auth/contract/contract.go) 维护权限字符串、对象动作与位标记间的多套映射，可先用表驱动测试验证互相转换一致，再收敛到一份定义。第二，三个 [Dockerfile](../deploy/docker/) 的前 38 行完全相同。保留 minimal、toolbox、full 三个入口时，可以先加入公共阶段一致性检查，防止某个镜像漏掉构建修复。
