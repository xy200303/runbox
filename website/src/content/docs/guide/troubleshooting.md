---
icon: LifeBuoy
title: 故障排查
description: 按现象判断请求停在业务后端、Admin、Controller 还是 Worker，处理授权、路由、文件与并发问题。
---

## 先确认请求发到了哪里

检查请求方法、路径、响应状态码和 `X-Request-Id`。把这些信息连同时间和节点名称交给运维人员。不要粘贴完整授权头、Cookie、加入命令或预签名 URL。

| 现象 | 先查什么 | 接下来怎么做 |
| --- | --- | --- |
| `401` 或 `403` | 服务地址、Token 用途和授权范围 | [对照客户端和端口](/guide/clients)，再看凭证是否到期、命名空间是否获准 |
| Admin 页面打不开 | 是否启用了 Admin、代理是否指向 8100 | 只开 API 时页面不可用。登录使用同源 HTTPS，保留 Host 和 Origin |
| 命令能执行，文件却不见了 | 上传和执行使用的身份及目录 | 比较 namespace、identity、相对路径及大小写。先运行 `pwd` 和 `ls -la` |
| `409 busy` | Admin 的运行数、队列、拒绝率 | 降低提交速度，按资源余量调节并发。确认是否需要等待队列 |
| 请求成功但没有产物列表 | 目标是否在 `out/`，是否跳过了扫描 | 按已知相对路径下载或关闭 `skip_outputs` |
| 宿主机容器池未就绪或命令报 `503` | Docker 服务、池镜像或 `runsc` 配置 | 在宿主机执行 `sudo runbox doctor`、`sudo runbox status` 与 `sudo runbox logs -f` |

## Primary / Controller 可用，归属宿主机请求失败

路由解析成功只代表拿到了归属宿主机的地址。从实际运行 SDK 的机器确认 `RUNBOX_ADVERTISE_URL` 对应的域名、端口和证书可用。在 [Admin](/guide/operations) 或通过 `sudo runbox status` 查看节点审批、心跳、容器池镜像与卷状态。已有身份绑定原节点，节点意外离线时不会静默切到空目录；计划维护前可通过 Admin“热迁移”或 `sudo runbox relocate` 在线迁移工作区。

命令提交后连接中断，先检查任务列表、日志或目标文件再决定是否重试。耗时操作可以改为[后台任务](/guide/agent)，保存任务 ID 后分批读日志。

## 网页上传失败

1. 打开浏览器网络面板，区分申请链接、OPTIONS 预检和 PUT 文件上传。预检失败时确认代理允许 OPTIONS，网页与 Worker 都能通过 HTTPS 访问。
2. `403` 检查签发时的源地址与实际 Origin 是否相同。不要自行追加参数。`401` 时检查链接是否已经用过或过期。
3. `413` 比较文件大小、签名上限、服务和反向代理的大小限制。`415` 时发送原始二进制正文及 `application/octet-stream`。
4. 链接中断后先核对文件结果。确需重试时重新[申请链接](/guide/transfers)。
