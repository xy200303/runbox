---
icon: SlidersHorizontal
title: 管理控制台
description: 启用独立管理端口，以 Token 登录，调整并发、内存、网络与保留时间，通过 OpenAPI 对接业务平台。
---

## 首次登录

在仓库根目录配置私有 `.env`，填入随机的 `RUNBOX_TOKEN`。单机默认使用 SQLite 和内存缓存。以下命令会构建镜像，并将管理端口发布到本机回环地址。

```bash
docker compose -f docker-compose.yml -f deploy/compose.admin.yml up -d --build
docker compose exec runbox runboxd admin token show
```

未预设 `RUNBOX_ADMIN_TOKEN` 时，可在受信终端领取一次初始管理 Token。通过受保护的同源 HTTPS 代理连接管理端口 8100，粘贴管理 Token 登录。浏览器使用短期 Cookie 和 CSRF 值。业务 Token 只能用于业务接口。

## 在线设置

- 在概览查看运行与等待数量、平均排队时间、拒绝率和磁盘告警。在租户页选择命名空间，核对活跃身份的采样覆盖数。
- 节点并发、身份并发、等待队列默认均为 0。前两项表示不限并行度，第三项表示不排队。调用方应自行协调冲突写入。
- 资源策略按身份、命名空间、全局默认值依次继承。修改任务限制时，已有任务沿用启动时的预算。缩短保留时间前先预览，清理跳过活跃身份。
- Linux 身份级内存、CPU 和进程数需要 cgroup v2 委派。网络模式和上下行限速还需要 eBPF。默认 Compose 未启用这些内核能力。详见[资源策略](https://github.com/xy200303/runbox/blob/main/docs/resource-policies-v0.4.0.zh-CN.md)。

## 接入平台

通过独立的 `AdminClient` 调用 `/admin/v1`。使用具备所需权限的管理 Token 获取本实例的 OpenAPI 3.1 描述。

```bash
curl -fsS "$RUNBOX_ADMIN_URL/admin/v1/openapi.json" \
  -H "Authorization: Bearer $RUNBOX_ADMIN_TOKEN" -o runbox-admin.json
```

管理 Token 可按权限和租户授权。可用 `GET /admin/v1/audit` 跟踪配置和授权变动。配置好 [Controller](/guide/cluster) 后，节点页还可生成 Worker 加入命令。
