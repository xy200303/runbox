# Runbox Admin

Admin 随 `runboxd` 发布，单机和 Controller 可启用。页面、图标、图表与字体从管理端口加载，运行时不依赖外部前端服务。界面基于 [shadcn-admin](https://github.com/satnaing/shadcn-admin/tree/de00d9aecf83d50a2aba9770fdf25c4811b39281) 的响应式布局和组件，保留[原始许可](../admin/public/SHADCN-ADMIN-LICENSE.txt)。

![Controller 上的运行概览与节点状态](benchmarks/data/v0.4.0-dev/console/controller-overview.png)

查看[登录页](benchmarks/data/v0.4.0-dev/console/controller-login.png)、[添加 Worker](benchmarks/data/v0.4.0-dev/console/controller-add.png)、[单机资源配置](benchmarks/data/v0.4.0-dev/console/standalone-settings.png)和[窄屏布局](benchmarks/data/v0.4.0-dev/console/controller-mobile.png)。截图来自[开发镜像的浏览器联调](benchmarks/data/v0.4.0-dev/console.txt)，使用临时地址和测试数据。

## 打开 Admin

默认只启用业务端口。单机部署时，先在部署环境中注入独立的 `RUNBOX_TOKEN` 和 `RUNBOX_ADMIN_TOKEN`。如需一次性本机领取管理凭据，可留空管理 Token 并按照[单机指南](standalone-v0.4.0.zh-CN.md)操作。

```sh
docker compose -f docker-compose.yml -f deploy/compose.admin.yml up -d --build
```

管理入口默认绑定宿主机 `127.0.0.1:8100`。使用 HTTPS 反向代理时将独立管理域名转发到该地址，保留外部请求的 Host 和 Origin，关闭 `/admin/v1/events` 的代理缓冲。也可为进程配置服务内 TLS 证书。访问管理域名根路径，输入管理 Token 登录。仅使用管理 API 时，设置 `RUNBOX_ADMIN_UI_ENABLED=false` 关闭页面和会话入口。

登录会话最长 15 分钟，到期后重新登录。关闭或刷新标签页不会延长有效期。页面只为界面偏好保存语言、主题和侧栏状态。共享终端使用完毕应点击侧栏底部的退出登录。

## 常用操作

| 页面 | 可执行的操作 | 权限 |
| --- | --- | --- |
| 运行概览 | 单机显示当前运行和排队的操作、活跃身份、后台任务和主机资源。集群显示节点负载与持久分配数量。趋势从连接事件流时开始采样 | 工作负载 `monitor.read`，集群节点概览 `nodes.read` |
| 租户与身份 | 按命名空间过滤身份、查看活动状态和任务，集群显示所属 Worker。未分组对应省略命名空间的身份 | `monitor.read` |
| 后台任务 | 按任务 ID、Worker、身份或租户筛选任务，检查状态并停止运行中的任务 | `monitor.read`，停止另需 `tasks.stop` |
| 节点 | 查看心跳、卷、地址、能力与资源，批准、排空或移除 Worker | `nodes.read`，变更另需 `nodes.write` |
| 资源配置 | 留空继承部署值，显式设置 0 或正值，保存后检查生效状态。可恢复上次保存前的覆盖值 | `settings.read`，变更另需 `settings.write` |
| 访问令牌 | 创建、轮换或撤销业务和管理 Token。创建和轮换后立即保存只显示一次的新凭据 | `tokens.read`、`tokens.write` |
| 审计日志 | 在最近 100 条可见记录中筛选操作、操作者、目标、请求编号 | `audit.read` |

并行度默认由调用方处理。设置并行预算或排队长度时不需要重建容器。集群里查看各 Worker 的实际配置和待应用项。改变角色、监听地址、卷或数据库驱动仍需重新部署。节点指标反映整个容器的用量。身份级内核限制需要节点已委派 cgroup v2 子树。

## 分级资源策略

在「租户与身份」中选择命名空间，点击[命名空间策略](benchmarks/data/v0.4.0-dev/console/controller-policy.png)调整每个身份的预算。点击某行的「身份策略」可以查看当前值及来源，保存后可在同一个弹窗恢复上次更改。全局管理员还可以修改默认策略。

查看需要 `monitor.read` 或 `policies.write`，保存需要 `policies.write`。仅有策略写入权限时，可在「资源配置」中直接指定授权的命名空间或已有身份哈希。集群下发后，具备节点和配置读取权限的管理员可在「资源配置」中检查待确认与失败数量。详见[字段和生效规则](resource-policies-v0.4.0.zh-CN.md)。

## 跨节点查看工作负载

[租户与身份](benchmarks/data/v0.4.0-dev/console/controller-identities.png)按分配记录展示工作区归属。只授予 `monitor.read` 时，概览展示该账号有权查看的工作负载。限制到某个命名空间的管理员不会看到节点地址、加入设置或整台机器的指标。

在[后台任务](benchmarks/data/v0.4.0-dev/console/controller-tasks.png)中，可以用业务端拿到的任务 ID 搜索。确认停止时核对命名空间、节点和任务编号。Admin 使用完整的管理引用发起请求，停止动作需要单独的 `tasks.stop` 权限。若响应中断，请刷新查看任务状态。

当 Worker 离线或观测超时时，列表会提示数据不完整，受影响身份的运行和排队计数显示为横线。节点恢复后页面自动更新。[管理 API 与 SDK 行为](cluster-v0.4.0.zh-CN.md#跨节点监控与停止任务)和[联调记录](benchmarks/data/v0.4.0-dev/monitor.txt)可用于复核。

## 添加 Worker

1. 登录 Controller 的管理域名，进入「节点」，点击「添加 Worker」。Controller 地址来自集群的 `RUNBOX_CONTROLLER_URL`。
2. 填写 SDK 可访问的 Worker HTTPS 地址。目标主机已注入 `RUNBOX_ADVERTISE_URL` 时可以留空。
3. 选择 Docker 或直接启动。Docker 模式默认选用同版本 full 镜像，提供 minimal 和 toolbox 选项。检查端口、自动生成的名称、独立卷和资源参数。默认映射至主机回环地址，需由反向代理提供 HTTPS。
4. 点击「生成加入命令」，核对后复制，在目标主机的 POSIX Shell 执行。需要读取固定凭据时授予 `join.reveal`。编排平台能注入 `RUNBOX_JOIN_TOKEN` 时，取消勾选「在命令中包含 Join Token」。
5. 保持弹窗打开可以跟踪新登记的节点。默认人工审批，核对节点地址和卷后再批准。状态变为已就绪即可接受新的工作区。

「加入设置」可暂停加入、切换审批方式或轮换固定凭据，分别需要 `join.configure` 和 `join.rotate`。已登记 Worker 不依赖旧 Join Token 续约。轮换后重新生成加入命令。页面会在收到新的凭据编号后清除旧命令，已经写入系统剪贴板或命令历史的内容由操作者清理。

## 构建与验证

- 在仓库根目录运行 `make build`，先安装前端依赖并构建静态资源，再将其嵌入 Go 二进制。三种 Dockerfile 分别包含前端构建阶段。
- 直接从未构建前端的源码运行 `go build` 时管理 API 可用，页面入口会提示缺少静态资源。调试页面前先执行 `make admin-build` 并重新编译 Go。
- 准备含当前二进制、OpenSSL 和标准工具的 Linux 镜像，以及本地 PostgreSQL 17 Alpine、Redis 7 Alpine、Chrome 和 Node 24。运行 `make test-admin TEST_IMAGE=runbox:dev-040`。测试在回环地址启动临时单机和集群，使用随机凭据、独立卷和专用测试证书。
- [开发镜像联调记录](benchmarks/data/v0.4.0-dev/console.txt)覆盖 Docker 和直接启动两种模式，每种分别验证命令内包含 Join Token 和外部环境注入。Docker 测试使用本地镜像和专用测试网络，保留 Admin 生成的端口、卷和资源参数。
- [集群接入与直连验证](cluster-v0.4.0.zh-CN.md)描述各管理 SDK 的方法名和路由缓存行为。

## 平台对接和清理预览

携带管理 Token 请求 `GET /admin/v1/openapi.json` 获取当前角色的 OpenAPI 3.1 文档。Go、Python、Node 对应方法为 `OpenAPI`、`openapi` 和 `openAPI`。Admin 与第三方平台使用相同管理 API。

`PATCH /admin/v1/settings` 的 `retention_seconds` 和 `sweep_interval_seconds` 使用正整数秒，传 `null` 恢复启动值。缩短保留期前，发送 `POST /admin/v1/settings/preview` 和 `{"retention_seconds":86400}`。`eligible` 表示当前可清理的身份数，`active` 表示超过期限但仍活跃的身份数。集群中 `partial=true` 表示部分节点未回复。预览只读，真正清理时会再次检查活动引用。

概览按进程启动以来的累计值显示平均排队时间和拒绝率。前者是 `wait_us / waited`，仅统计曾进入队列并取得许可的请求。后者是 `rejected / (admitted + rejected)`。任务页的 `policy_changed` 表示运行中的任务沿用的策略和当前执行预算有差异。
