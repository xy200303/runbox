# Runbox v0.4.0 分级资源策略

在[Admin](admin-v0.4.0.zh-CN.md)的「租户与身份」中，打开「默认策略」设置所有身份的默认值。选择一个命名空间后可以修改其策略，也可以在表格中单独调整某个身份。修改配置不需要重建容器。

![Admin 显示命名空间上传上限和字段来源](benchmarks/data/v0.4.0-dev/console/controller-policy.png)

## 如何生效

每个字段依次查找身份、命名空间、默认策略和部署配置。未分组的身份跳过命名空间。两个 Token 只要获准访问同一个命名空间和身份，就共享目录和预算。命名空间策略会给该范围内的每个身份设定独立上限，租户内的身份之间不共用一个计数器。

编辑时留空或提交 `null` 可恢复继承。数字 `0` 是明确设置。单次上传、捕获输出和超时仍然受服务的部署上限约束。策略视图的 `effective` 显示继承合并结果，实际操作还会取部署与请求允许的较小值。`sources` 显示字段来源，`overrides` 只显示本层设置。

例如默认单次上传上限为 14 MiB，`acme` 配为 4 MiB，`acme/alice` 配为 8 MiB。在节点部署上限足够时，Alice 能上传 8 MiB，其他 acme 身份上限为 4 MiB。清除 Alice 的覆盖后，她也继承 4 MiB。其他租户和未分组的身份仍使用 14 MiB。

## 管理接口

管理入口接受管理 Token 或 Admin 会话。读取需要 `monitor.read` 或 `policies.write`，修改需要 `policies.write`。受限管理员只能访问获准的命名空间和其中的身份，不能读写全局默认策略。通过身份哈希操作时，服务从已有分配或本地身份记录确认归属。

| GET 和 PATCH 路径 | 范围 |
| --- | --- |
| `/admin/v1/policies/default` | 全局默认策略 |
| `/admin/v1/namespaces/{namespace}/policy` | 一个命名空间 |
| `/admin/v1/identities/{hash}/policy` | 身份列表中的完整哈希 |

用已注入的管理地址和管理 Token 设置 acme 的上传上限及超时，保留其他字段。

```sh
curl -fsS -X PATCH "$RUNBOX_ADMIN_URL/admin/v1/namespaces/acme/policy" \
  -H "Authorization: Bearer $RUNBOX_ADMIN_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"max_upload_bytes":4194304,"max_timeout_seconds":120}'
```

用同一路径提交 `{"max_upload_bytes":null}` 清除上传限制的覆盖。Admin 的「恢复上次策略」会重新提交上次更改前的字段值。多个操作者同时编辑时，由调用方协调写入顺序。修改、审计事件 `policy.update` 与集群中涉及的分配更新在同一事务内提交。

| 字段 | 取值与含义 |
| --- | --- |
| `max_identity_concurrency` | 0 至 4096，0 由调用方协调并行度。无覆盖时继承资源网关设置 |
| `max_upload_bytes` | 单次上传字节数，0 沿用部署上限。文本写入还受接口自身的大小上限约束 |
| `max_stdout_bytes` | 0 或 1024 至 2147483647。限制命令捕获、后台任务保留的输出和按行读取的字节数。实时流和交互终端未做带宽整形 |
| `max_timeout_seconds` | 命令运行秒数，0 沿用部署上限，最大 9223372036 |
| `memory_high_bytes`、`memory_max_bytes` | 内存回收阈值和硬上限。0 清除本层额外限制，正值至少 4096 |
| `memory_swap_max_bytes` | 交换空间字节数，0 禁用交换空间 |
| `cpu_millis` | 1000 表示 1 核的时间预算，正值至少 10，0 清除额外上限 |
| `cpu_weight` | 1 至 10000，0 恢复 100 |
| `pids_max` | 进程与线程总数，0 清除额外上限 |

网关对新请求和等待中的请求按准入时的策略分配预算。并发上限和队列默认均为 0，文件数量不计入配额。已有任务保留原预算。变更共享的内核限制时，需要该身份使用旧限制的操作先结束。在此期间新请求遵循网关排队设置，未开启排队时返回 `409 busy`。其他身份可继续运行。

## 集群确认

Controller 保存后唤醒 Worker。每台 Worker 只接收已分配身份的合并策略，每批最多 128 个身份。`GET /admin/v1/nodes` 中的 `policy_pending` 是尚未由当前 Worker 进程确认的分配数量，`policy_failed` 是已报告能力缺失的数量。Admin 在「资源配置」显示这两项。计数包括新分配和重启后的同步。

Worker 确认表示策略已载入网关。内核控制文件在身份下次准入时写入。如果写入失败，操作返回 `503 resource_unavailable`。应用需要确认新配置时，应等待涉及的 Worker 处于就绪状态且两项计数归零，再发起新请求。已有路由的客户端在同步完成前仍可能使用旧预算。恢复原设置同样需要等待下发。

## Linux 内核能力

`RUNBOX_CGROUP_ROOT` 默认为空。可在单机或 Worker 启动时提供已委派给该服务的 cgroup v2 子树绝对路径。该路径应由服务专用，属主为 root，组和其他用户不可写。需要可创建子组、可写的 CPU、内存、交换空间和进程控制文件，以及允许 [CLONE_INTO_CGROUP](https://man7.org/linux/man-pages/man2/clone.2.html) 的启动环境。控制器的启用与委派见 [Linux cgroup v2 文档](https://docs.kernel.org/admin-guide/cgroup-v2.html)。

进程启动时在临时子组探测能力，配置了不可用的路径会导致启动失败。未配置委派的节点仍支持普通网关策略。无能力的范围提交需要内核的覆盖时，整个补丁返回 `409 missing_capability`。默认 Compose 不提供委派。Admin 的容器指标反映整台实例，身份策略响应中的可选 `usage` 来自该身份的资源组。

## 复核

`make test-policy TEST_IMAGE=runbox:dev-040` 使用临时单机和双 Worker 检查范围授权、继承、超限时原文件不变、在线生效、重启与审计。参见[开发环境记录](benchmarks/data/v0.4.0-dev/policy.txt)和[集群联调准备](cluster-v0.4.0.zh-CN.md)。

已预先委派专用测试子树的 Linux 环境可设置 `RUNBOX_TEST_CGROUP_ROOT`，执行 `go test -count=1 -v ./internal/resource -run '^TestDelegatedIdentityGroup$'`。测试核对控制文件、子进程实际归组、用量读取和清理。未设置该变量时该项跳过。本轮另用[离线 Linux 虚拟机](../tests/kernel/run.sh)验证了进程归组、内存上限、CPU 节流、PID 限制和网络策略。见[内核实测记录](benchmarks/data/v0.4.0/kernel.txt)。默认 Compose 的能力边界不变。

## 会话与网络

`max_session_idle_seconds` 和 `max_session_lifetime_seconds` 限制新建解释器的空闲时间和总时长，0 表示不附加此级上限。默认空闲时限为 60 秒，总时长同时受执行时限约束。持有会话会占用一个已配置的网关名额。

三种镜像的构建阶段都编译了 [cgroup_skb 程序](../deploy/network/policy.bpf.c)。默认不加载。需要在预先委派的空 cgroup v2 子树上设置 `RUNBOX_CGROUP_ROOT`，指定 `RUNBOX_NETWORK_BPF_OBJECT=/usr/local/lib/runbox/policy.bpf.o`，并让运行环境支持加载与附加程序。请勿给默认容器添加特权模式或挂载 Docker 套接字。无法启用时，配置了该能力的节点会拒绝启动。

| 参数 | 语义 |
|---|---|
| `network_mode` | 0 开放、1 禁网、2 允许列表、3 仅公网。启用过滤器后受保护地址始终被拒绝 |
| `network_ingress_bytes_per_second` | 每身份入站速率，0 不附加限速，上限 10,000,000,000 字节每秒 |
| `network_egress_bytes_per_second` | 每身份出站速率，与入站分别计数 |
| `RUNBOX_NETWORK_ALLOW_CIDRS` | 节点启动时指定允许列表，逗号分隔的规范 IPv4/IPv6 CIDR |
| `RUNBOX_NETWORK_PROTECTED_CIDRS` | 额外保护地址，部署时应填入实际管理网段和内部服务地址 |

规则使用 [Linux cgroup_skb](https://docs.ebpf.io/linux/program-type/BPF_PROG_TYPE_CGROUP_SKB/) 检查远端 IP。节点地址和保留地址按[实现](../internal/resource/network.go)处理。允许列表需包括业务所需的 DNS 等服务。限速按报文扣减令牌，突发额度为一秒预算与 64 KiB 中较大者，额度不足时丢包。规则只处理归组进程的 IP 流量，不能代替宿主机网络隔离。HTTP 文件传输由服务进程单独计量。

`GET /admin/v1/namespaces` 的 `usage` 仅汇总采样时活跃的身份。`active`、`sampled` 和 `network_sampled` 分别给出活跃身份数、获得资源统计和网络统计的身份数。CPU 时间和流量按当前活跃资源组的累计值相加，不适合作为计费记录。未采集的指标省略。
