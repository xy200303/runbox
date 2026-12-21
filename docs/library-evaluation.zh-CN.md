# Runbox 依赖选型与性能实测

服务端保留现有的 Go 依赖。镜像按构建目标安装标准命令行工具，直接使用各工具的原生命令和参数。

## 文件访问与依赖选型

[文件读写](../internal/workspace/files.go)和[归档下载](../internal/workspace/archive.go)已使用 Go 标准库 [os.Root](https://go.dev/blog/osroot)。服务端基于打开的工作区目录句柄访问文件，限制并行任务替换路径时的访问范围。保留了相对路径规则、普通文件检查和 Range 下载。

| 位置 | 候选方案 | 预期收益 | 迁移时要验证的行为 |
|---|---|---|---|
| [指标导出](../internal/server/metrics.go) | [prometheus/client_golang](https://pkg.go.dev/github.com/prometheus/client_golang/prometheus) 和 [promhttp](https://pkg.go.dev/github.com/prometheus/client_golang/prometheus/promhttp) | 用独立注册表管理计数器和直方图，减少手写文本格式。可分别统计执行、工作区扫描、归档的耗时分布 | 保留原指标名、鉴权和标签。避免将身份、命令或路径放进标签。监测采集耗时和额外内存 |
| [环境变量加载](../internal/config/env.go) | [caarlos0/env](https://github.com/caarlos0/env) | 用字段标签简化重复解析，借助自定义解析器处理字节数和时长 | 继续复用现有的单位、默认值和组合校验。覆盖空值、零值、裸秒数、天数和未知变量。主要收益是维护成本 |
| [Linux 进程信息](../internal/executor/process_linux.go) | [prometheus/procfs](https://pkg.go.dev/github.com/prometheus/procfs) | 用结构化进程状态读取 UID，减少手写字段解析 | 保持真实 UID 的匹配语义。区分进程已退出和扫描失败，确认清理成功后再回收 UID。先测大量进程下的耗时 |

后续建议先评估指标采集。后两项可以等相应模块扩展时再引入。以上第三方库尚未进行性能对比。

## 文件扫描实测

每条命令执行前需要检查工作区配额，同时记录最近修改的产物，避免连续调用时重复报告旧文件。两项工作原本可以各遍历一次。当前 [Scan](../internal/workspace/quota.go) 在同一次遍历中完成两项工作，执行后再收集变更。关闭配额时只遍历 `out/`。

本机 Linux amd64 容器、临时文件系统、每个文件 4 字节、全部位于 `out/`，每组 3 次迭代。基线取自本次重构过程中分开扫描的版本，不代表已发布版本。基线总耗时是两项独立测试均值之和。

| 文件数 | 单独检查配额 | 单独记录及收集产物 | 合并后总耗时 |
|---|---:|---:|---:|
| 100 | 1.04 ms | 1.78 ms | 1.50 ms |
| 10,000 | 69.44 ms | 150.50 ms | 149.75 ms |

这些数值只覆盖文件扫描。实际请求还包括网络、进程启动、命令运行和结果传输。文件系统、缓存状态和最近写入的文件数量都会影响结果。产物变化判断依赖文件标识、大小和修改时间，三者均保持不变的覆写可能无法识别。

复测当前实现可运行以下命令。

```sh
go test ./internal/workspace -run '^$' -bench BenchmarkWorkspaceScans -benchmem -benchtime=3x
```
