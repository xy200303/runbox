---
icon: Code
title: HTTP 接口
description: Runbox v0.5 的命令、会话、补丁、宿主机裸盘文件传输、三态容器路由与管理 API。
---

## 请求入口

单机请求携带业务 Token、身份头及可选的容器隔离头（`X-Runbox-Isolation: shared|dedicated|ephemeral`、`X-Runbox-Stateless: true`）。集群由 SDK 调用 `POST /v1/routes/resolve` 解析路由，直连归属宿主机 `:8099` 时只携带短期访问 JWT。在宿主机容器池模式下，`/v1/path`、`/v1/files/batch`、`/v1/archive`、`/v1/transfers` 与 `DELETE /v1/workspace` 直接走宿主机本地磁盘（不唤醒休眠容器），其余执行与终端接口经本机 `exec.sock` 零缓冲转发至沙箱容器。[管理 API](/guide/operations) 使用独立监听地址。

## 命令和文件

| HTTP | Endpoint |
| --- | --- |
| GET | `/health` · `/ready` · `/metrics` · `/v1/capabilities` |
| POST | `/v1/exec` · `/v1/exec/stream` · `/v1/patch` |
| GET / POST | `/v1/jobs` · `/v1/sessions` |
| GET / DELETE | `/v1/jobs/{id}` · `/v1/sessions/{id}` |
| GET | `/v1/jobs/{id}/output` · `/v1/terminal` (WebSocket) |
| POST | `/v1/sessions/{id}/exec` |
| GET / PUT / PATCH | `/v1/text?path=src/main.py` |
| GET / HEAD / PUT / DELETE | `/v1/path?path=src/main.py` |
| GET | `/v1/list` · `/v1/archive?path=out` |
| POST | `/v1/files/batch` · `/v1/transfers` |
| DELETE | `/v1/workspace` |
| GET / POST / DELETE | `/mcp` (Streamable HTTP) |

## 上传与下载

路径相对工作区根目录，需使用正斜杠。上传时自动创建父目录，成功新建返回 201，覆盖返回 200。下载支持 `Range`。

```bash
url=http://127.0.0.1:8099
headers=(-H "Authorization: Bearer $RUNBOX_TOKEN" -H 'X-Runbox-Identity: alice')
curl -fsS "$url/v1/path?path=project/report.tex" "${headers[@]}" \
  -H 'Content-Type: application/octet-stream' -T report.tex
curl -fsS "$url/v1/path?path=project/report.tex" "${headers[@]}" -o copy.tex
curl -fsS "$url/v1/files/batch" "${headers[@]}" \
  -F 'manifest=[{"path":"a/report.tex"},{"path":"b/report.tex"}]' \
  -F 'files=@report.tex' -F 'files=@copy.tex'
```

批量上传或执行附件先发 `manifest`，再按相同顺序发 `files`。按文件提交，部分失败时已提交项保留。[网页直传](/guide/transfers)由后端向 `POST /v1/transfers` 提交 `presign: true`，只向浏览器返回预签名 URL。

## 出错后如何处理

401 检查凭据，403 检查权限和租户范围，409 `busy` 表示资源暂时不可用，413 表示超过请求上限。命令、写入或删除请求丢失响应时，请先核对状态。详见[接口说明](https://github.com/xy200303/runbox/blob/main/docs/api.md)。
