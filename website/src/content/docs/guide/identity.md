---
icon: UserRound
title: 身份与工作区
description: 用 identity 和可选 namespace 定位持久工作区。了解跨 Token 共享、UID 权限和清理。
---

## 同一个用户如何回到原来的目录

后端校验登录状态后，填入稳定的业务 ID。只要服务、命名空间和身份相同，两个有权访问的 Token 就会进入同一目录。轮换 Token 不移动文件。

```http
Authorization: Bearer <token>
X-Runbox-Identity: alice
X-Runbox-Namespace: acme
```

单标识请求省略 `X-Runbox-Namespace`。`alice`、`acme/alice` 和 `beta/alice` 分属三个工作区，这里斜杠表示两个独立的请求头。若同一用户要有多个独立项目，调用方可以将项目编号编入身份。

`identity` 区分大小写，允许 1 至 256 个非空格可见 ASCII 字符。`namespace` 允许 1 至 128 个英文字母、数字、点、下划线和连字符，排除 `.` 与 `..`。空值、重复头和旧版 Principal 头会被拒绝。

## 目录计算

目录名为下列 UTF-8 字节的 SHA-256 小写十六进制值。单标识仅使用身份。带租户时中间插入一个零字节。SDK 已实现此规则。

```python
from hashlib import sha256

def workspace_key(identity, namespace=None):
    data = identity if namespace is None else namespace + "\0" + identity
    return sha256(data.encode("utf-8")).hexdigest()
```

## 隔离边界

Linux 命令与文件进程使用该身份的 UID/GID。卷标记、UID 映射和工作区必须一起备份。服务拒绝越界路径，保留期清理会跳过活跃身份。各身份仍共享宿主机内核。请为敌对负载另设隔离边界。参阅[部署](/guide/deploy)和[Admin](/guide/operations)。
