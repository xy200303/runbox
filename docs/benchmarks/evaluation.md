# 在本机用 Sandbox Bench、Harbor 和 Inspect AI 评测 Runbox

[Sandbox Bench](https://aisandboxbench.com/methodology/) 记录工作区、命令和文件操作的耗时。[Harbor](https://docs.harborframework.com/sandboxes/custom-sandboxes) 与 [Inspect AI](https://inspect.aisi.org.uk/sandboxes.html) 分别准备任务文件、执行命令并由评分器核对结果。Runbox 提供三个适配器和一个统一启动脚本，计时、评分与报告都由上游工具生成。

## 第一次运行

准备本机 Linux Docker 引擎、Git、uv、Node.js、npm 和 Bun 1.4.4。首次安装会下载依赖。评测时已通过[本地补丁](../../evaluations/sandbox-bench/offline.patch)关闭上游客户端与沙箱的公网 IP 查询。在仓库根目录的 Bash 执行下面的命令，Windows 可用 Git Bash。

```bash
uv venv --python 3.12 evaluations/harbor/.venv
if [ -f evaluations/harbor/.venv/bin/activate ]; then
  source evaluations/harbor/.venv/bin/activate
else
  source evaluations/harbor/.venv/Scripts/activate
fi
uv pip install -r evaluations/harbor/requirements.txt -r evaluations/inspect/requirements.txt -e evaluations/inspect ./sdk/python
npm --prefix sdk/node ci
npm --prefix sdk/node run build
bash evaluations/sandbox-bench/setup.sh
docker build -f deploy/docker/Dockerfile.minimal -t runbox:ci-minimal .
python evaluations/local.py --image runbox:ci-minimal --runs 3
```

本地已有镜像时可省略构建，将 `--image` 改成对应标签。后续复跑只需激活环境并执行最后一行。Windows PowerShell 可直接使用 `.\evaluations\harbor\.venv\Scripts\python.exe evaluations/local.py --image runbox:ci-minimal --runs 3`。

启动脚本创建独立的 Runbox 容器，关闭宿主机容器池，根目录放在 128 MiB 的临时内存文件系统。服务只发布到本机随机回环端口。Runbox 和 Sandbox Bench 两个容器各限制 1 核 CPU、512 MiB 内存和 128 个进程。Harbor 和 Inspect AI 在宿主机串行运行，一次只打开一个沙箱。全程使用临时凭据，不需要生产 Token 和模型 API Key。

## 在哪里看结果

打开命令打印的 `output/evaluations/<运行编号>/`。每次运行都有自己的目录。

| 路径 | 检查要点 |
| --- | --- |
| `environment.json` | 镜像 ID、架构、资源限制、存储和评测框架提交 |
| `sandbox-bench/<编号>/index.html` | 每轮记录首次命令、环境指纹、后续命令、两种文件往返、删除和工作区存续时间，三轮共 21 条观测 |
| `sandbox-bench/<编号>/results.json`、`samples.ndjson` | 每一项都应成功，`cleanup` 中没有残留工作区或清理错误 |
| `harbor/oracle/<任务>/result.json` | 标准答案从工作区读取两个整数并把乘积写入 `answer.txt`，预期得 1 分 |
| `harbor/nop/<任务>/result.json` | 新工作区内不交答案，预期得 0 分，两次执行异常数都为 0 |
| `inspect/oracle/<评测>.json` | Inspect AI 标准求解器在沙箱内算完乘积，准确率 `1.0`，状态为 `success` |
| `inspect/nop/<评测>.json` | Inspect AI 空求解器不改工作区，准确率 `0.0`，状态为 `success` |

缺失样本、超时、清理失败、评分器异常或分数不符都会使统一命令失败。上传报告前检查本机路径、环境指纹、任务文件和日志，避免带出敏感信息。

## 怎样解释这些结果

- `cold` 从创建工作区句柄计到第一条 `true` 命令完成。Runbox 服务容器已经运行，耗时不包含镜像下载或虚拟机启动。`command` 是同一工作区后续执行短命令的时间。
- `files-1kb` 和 `files-10mb` 分别对 1 KiB 和 10 MiB 文件执行上传、下载和逐字节比对。这里使用内存存储，不能据此推算真实磁盘的单向写入速度。
- 删除前由独立的只读身份确认工作区可访问，删除后再确认同一路径返回 `404 not_found`。删除耗时包含前置读取。权限不足会导致验证失败。
- Harbor 与 Inspect AI 样例使用工作区用户权限运行，验证文件写入、命令执行、文件读取、评分和工作区销毁链路。两个适配器面向预置 Runbox 分组与工作区相对路径，不支持任意 Dockerfile、Compose、切换 root 用户或宿主机挂载。
- 本地适配器与上游公开榜单的运行条件不同。三轮适合验证接入，不能据此给其他厂商排名。需要单独运行、连接专用服务或查看上游版本时，参阅[适配器说明](../../evaluations/README.md)。历史测量见[归档报告](README.md)。

## 一次公平的对比

1. 固定硬件、CPU 和内存限制、镜像版本及摘要、客户端位置、网络延迟和并发数。记录 Git 提交、
   SDK 版本、连接复用和路由缓存状态。自托管回环请求与跨区云服务分别呈现。
2. 将镜像拉取、已有镜像但需要新建容器、命中预热池、复用已有容器分开记录。首次访问新身份
   也可能命中共享容器。用容器生命周期记录核对实际发生了什么。
3. 独立测量 `shared`、`dedicated` 和 `ephemeral`。第一条命令用 `true`，从客户端发起请求
   计时到收到退出码。再测第二条命令。上传和下载分开计时，校验文件长度和摘要。
4. 每个条件建议至少尝试 100 次，报告成功数、失败数、超时数、成功样本 P50 和 P95 以及置信区间。
   单列冷启动失败和重试。保留慢样本，避免只展示最快的一次。
5. 发布原始样本、统计脚本和一条能复现的命令。样本只记录必要的运行参数、时长、状态和字节数。
   去掉令牌、签名链接、真实文件内容和用户标识。

## 另外运行功能与隔离回归测试

从仓库根目录准备[开发依赖](../../CONTRIBUTING.md)，再按测试目标运行下列命令。
它们验证功能与边界，耗时包含测试环境初始化，不能直接当作性能数据。

```sh
docker build -f deploy/docker/Dockerfile.minimal -t runbox:ci-minimal .
make test-integration TEST_IMAGE=runbox:ci-minimal TEST_VARIANT=minimal
make test-sdk-integration TEST_IMAGE=runbox:ci-minimal
docker pull postgres:17-alpine
docker pull redis:7-alpine
make test-cluster TEST_IMAGE=runbox:ci-minimal
```
