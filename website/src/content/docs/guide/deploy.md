---
icon: Server
title: 部署与加固
description: 卷布局、能力集、反向代理、资源上限，以及 egress 与磁盘配额该放在哪一层。
---

生产环境推荐在装有 Docker 的 Linux 宿主机上直接安装 `runbox` 系统包。系统包会部署 `/usr/bin/runbox` 运维工具、`/usr/bin/runboxd` 守护进程与 `/etc/runbox/runboxd.env` 配置文件（权限 `0600`）。

## 宿主机系统包与镜像构建

使用一键安装脚本在 Debian/Ubuntu（`.deb`）或 RHEL/Rocky/Fedora（`.rpm`）上启动双语交互向导（国内服务器直接走 Gitee 源，支持 `--port` / `--admin-port` 自定义端口与自动检测端口占用）：

```bash
curl -fL --progress-bar https://gitee.com/xiaoyun2003/runbox/raw/main/deploy/install.sh -o install.sh && sudo sh install.sh
```

向导完成后验证服务与容器池环境：

```bash
sudo runbox status
sudo runbox doctor
```

日常启停、端口变更、镜像加速与模式切换直接通过 `runbox` 命令完成：`sudo runbox start|stop|restart|logs -f`、`sudo runbox setup`、`sudo runbox mode standalone --port 18099 --restart`、`sudo runbox mirror --reload`、`sudo runbox cluster init`、`sudo runbox token --raw`。

宿主机首次启动会自动拉取同版本的 `full` 镜像（`xy200303/runbox:v0.5.1`），国内网络会自动启用加速源回退。你可以随时执行 `sudo runbox pull minimal --save` 切换默认池镜像，也可在仓库根目录运行 `make package` 从源码交叉编译 `.deb` 与 `.rpm` 安装包，或自建沙箱镜像：

```bash
docker build -f deploy/Dockerfile.minimal -t runbox:minimal .
docker build -f deploy/Dockerfile.toolbox -t runbox:toolbox .
docker build -f deploy/Dockerfile.full -t runbox:full .
```

| 镜像 | 内置工具 |
|---|---|
| minimal | Python、Node.js、Git、rg、fd、grep、diff、patch 和 PDF 提取工具 |
| toolbox | 在 minimal 上增加编译器、开发头文件、pytest、Black、TypeScript 和 Prettier |
| full | 在 toolbox 上增加 LibreOffice、Pandoc、科学计算库、中文字体、XeLaTeX、latexmk |

## 数据目录与 gVisor 运行时

每个宿主机实例独占一个 `RUNBOX_ROOT` 数据目录（系统包默认为 `/var/lib/runbox`，单容器模式为 `/workspace`）：

```text
/var/lib/runbox/
├── .runbox-volume               卷标识
├── workspaces/<identity-key>/   各身份的 0700 工作区（父目录 0711）
└── state/
    ├── runbox.db                身份、UID、节点分配与元数据（SQLite，WAL）
    ├── runbox.db-wal
    └── runbox.db-shm
```

一起备份卷标记、工作区和状态。SQLite 在 WAL 模式下运行时，直接拷贝主文件可能拿到不一致的快照。请先运行 `sudo runbox stop`，或使用 SQLite 的在线备份接口复制。

若要在 `ephemeral` 一次性容器中启用 gVisor（`runsc`），请在宿主机 `/etc/docker/daemon.json` 中允许挂载目录内创建 Unix 域套接字，重载 Docker 后用 `sudo runbox doctor` 确认 `gVisor` 已就绪：

```json
{
  "runtimes": {
    "runsc": {
      "path": "/usr/local/bin/runsc",
      "runtimeArgs": ["--host-uds=create"]
    }
  }
}
```

## 包管理器镜像

沙箱命令的环境是重新构建的白名单，镜像 `ENV` 不会继承进去，所以 pip / npm 的镜像配置写在文件里：

| 文件 | 默认值 | 读取方 |
| --- | --- | --- |
| `/etc/pip.conf` | `https://pypi.tuna.tsinghua.edu.cn/simple` | `pip` |
| `/etc/npmrc` | `https://registry.npmmirror.com` | `npm` |

清华镜像站没有 npm registry，所以 npm 默认用 npmmirror。想换源不必重建镜像：

```bash
docker run ...   -e RUNBOX_PIP_INDEX=https://pypi.org/simple   -e RUNBOX_NPM_REGISTRY=https://registry.npmjs.org
```

runner 会把这两个值注入每条命令的 `PIP_INDEX_URL` 与 `NPM_CONFIG_REGISTRY`，环境变量优先级高于配置文件。要改镜像默认值则用 `--build-arg PIP_MIRROR=... / NPM_MIRROR=...`。

目录权限由 `runboxd` 在启动时设置，并在每次重启时重新校验：父目录 `workspaces/` 是 `0711`（允许穿过但禁止列举），每个身份子目录 `workspaces/<identity-key>` 是 `0700`，`state/` 是 `0700`。不要把父目录 `workspaces/` 改成 `0700`。`shared` 容器内的普通 UID 需要穿过这一层才能进入自己的 `0700` 工作目录，改掉会导致命令报 `permission denied`。

## 能力与安全姿态

容器内以 root 运行，才能为不同身份分配 UID 并切换。能力集放到最小：

```yaml
read_only: true
tmpfs:
  - /tmp:rw,exec,nosuid,size=512m
cap_drop: [ALL]
cap_add:
  - CHOWN
  - FOWNER
  - SETUID
  - SETGID
  - DAC_OVERRIDE
  - KILL
security_opt:
  - no-new-privileges:true
```

- 缺任何一个必需能力，启动直接失败，不会半残运行。
- `RUNBOX_ALLOW_MISSING_CAPS=1` 只用于开发，别带进生产。
- 根文件系统只读；`/workspace` 与 `/tmp` 是唯一可写处。
- 镜像用 tini 做 PID 1，不需要额外的 init 容器做回收。

## 资源上限

默认 Compose 为整个容器设置 2 CPU、2 GiB 内存和 256 个进程。`RUNBOX_MAX_CONCURRENCY`、`RUNBOX_MAX_IDENTITY_CONCURRENCY` 和 `RUNBOX_MAX_QUEUE` 默认均为 0。调用方自行协调并行度。启用限制后，无法排队的请求返回 `409 busy`。在[Admin](/guide/operations)设置身份预算和卷低水位，新身份分配可在空间不足时暂停。

## 反向代理

- 为 `/v1/terminal` 允许 WebSocket 升级。关闭 `/v1/exec/stream`、管理事件流和 tar 下载的响应缓冲。允许上传流通过。
- 业务网关从已认证会话生成身份头，剥离客户端自行提供的身份和认证头。管理端单独限制访问。容器内 TLS 可使用 `RUNBOX_TLS_CERT` 和 `RUNBOX_TLS_KEY`。
- 在宿主机或网络层限制出站流量，并在卷上设置磁盘硬上限。支持委派的节点还可在身份资源组上配置内存、CPU、进程数和 IP 网络规则。

## 版本升级

从 v0.4.x 升级到 v0.5.0 直接兼容原有 SQLite/PostgreSQL 数据库与工作区目录结构，启动时会自动将各身份子目录权限收紧为 `0700`。从 v0.3 或更旧版本迁移仍需使用全新的数据目录与数据库。已有单机实例需要横向扩容时，执行 `sudo runbox cluster init --advertise https://node1.example.com:8099 --restart` 即可原地无损升级为集群主节点，详见[集群部署](/guide/cluster)。
