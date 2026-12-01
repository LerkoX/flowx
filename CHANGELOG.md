# 更新日志

## [Unreleased]

- 空 `steps` 节点改为**显式失败**（此前只打一行 `no steps to execute` 就按 success 返回，导致「什么都没做」的节点看起来成功：执行日志无痕迹、`outputs` 为 `null`）。现在节点终态 FAILED、错误进日志流、`NodeRuntimeStatus.Custom["error"]` 带原因，错误信息含节点 id（`node "A": no steps to execute（节点未物化/未提供 steps，无法执行）`），可用 `errors.Is(err, core.ErrNodeNoSteps)` 判别；续跑跳过（节点 SUCCESS）、占位节点（无 executor，改为推 warn 日志）、步骤级跳过（step 状态非 PENDING）三条合法「不执行」路径不受影响

## [Unreleased]

- 取消/超时终止改为**优雅终止**：先向整棵进程树发 SIGTERM（发信号前快照 pid 列表，避免根进程退出后后代被 reparent 而无法回收），等待可配置宽限期 `interruptGrace`（local 执行器 config，默认 10s，`0` 表示立即强杀）内进程退出，超时才 SIGKILL。节点脚本据此可回收自己在第三方服务上的后台任务（如推理服务上 running 的 job），解决“终止流水线后远程任务变孤儿继续占 GPU”的问题；三条取消路径（`killCurrentProcess`、`prepareCmd` 的 `cmd.Cancel`、`executeCommandWithStreaming` 的 ctx 取消分支）统一走该逻辑，不再各自立即强杀；僵尸进程不再被误判为存活（否则白等满宽限期，`/proc/<pid>/stat` 状态判定）
- 修复 docker 执行器在 daemon 不可达时永久挂起的问题：host 端口能 TCP 连上但 daemon 不响应（隧道断开后中间设备仍接受连接）时，docker client 只设了拨号超时、没有响应头超时，控制面请求会一直等下去，节点永远停在 running（exec 407 事故）。现对镜像探测/容器创建启动、exec 创建与探测、镜像拉取、exec attach 等控制面调用统一加 daemon 响应超时（配置键 `daemonTimeout`，默认 15s，支持 `"15s"`/秒数），超时即失败并给出 `docker daemon not responding (host=...)` 提示；daemon 不可达时不再误入镜像拉取分支。响应体/流式输出读取不受该超时限制。
- 新增 `LoadWorkflow`：加载流水线配置（含 `ExportConfig` 快照中的节点运行时状态）但不运行，按节点状态推导流水线状态（FAILED > STOPPED > SUCCESS），随后可 `UpdateConfig` 改图、`Rerun` 增量续跑——支持进程重启后从快照恢复已完成的流水线
- 新增 `Rerun`：重新运行处于可修改状态的流水线，已终结状态（SUCCESS/FAILED/CANCELLED）的节点自动跳过，仅执行新增/未运行节点
- 修复 `Rm` 未释放 `workflowIds`，同进程无法同名重建实例的问题
- 修复 `buildGraph` 复用 `config.Nodes` 的 Steps 切片回填运行时 ID 污染存储配置，导致 `UpdateConfig` 误判未修改节点的问题（深拷贝 Steps；`nodeConfigEqual` 忽略步骤 ID）
- 修复 `validateImmutableFields` 将 nil 与空 map/切片误判为不等（Param、Logging.Headers、AI.Constraints、Metadate.Data、Executors.Config）
- Docker executor 支持远程 daemon：`host`（tcp://… 或 ssh://user@host，未设置时回退 DOCKER_HOST）、`tlsVerify`、`certPath` 配置

## [Unreleased] - 2026-04-07

- 新增程序主动请求输入功能：通过输出 `{"flowx":"wait-input",...}` JSON 标记请求用户输入
- 流水线自动检测输入请求标记，将节点状态设为 PAUSED
- 新增 InputRequest 信息到 NodeRuntimeStatus，包含 prompt、type 等提示信息
- 支持输入类型：text、password、confirm
- 新增 wait_input_example.yaml 示例配置
- 新增 INTERACTIVE_INPUT_V2.md 文档

## [Unreleased] - 2026-04-06

- 新增交互式命令输入功能：支持在流水线执行过程中接收用户输入
- 新增流水线运行时配置导出功能：支持导出当前运行时的完整配置
- 新增 Docker executor 示例配置：`examples/workflows/docker_build_example.yaml`
- 修复 K8s 执行器资源配置：支持 cpu/memory 限制配置
- 修复 K8s 执行器 Pod 清理问题：使用独立上下文确保清理完成
- 修复 K8s 执行器镜像名称解析：正确处理带 registry 前缀的镜像
- 修复 Docker executor 通道阻塞和死锁问题

## [Unreleased] - 2026-04-30

- 新增完整的示例代码：`examples/workflows/`（数据ETL、文件处理、天气飞书通知、CI/CD 部署）
- 新增测试用例配置：`test/fixtures/runtime/`（22个配置文件，覆盖数据传递、并行执行、运行时恢复、条件边等场景）
- 增强条件边功能：评估上下文支持 "NodeID.key" 格式的元数据转换为嵌套结构，支持复杂的条件表达式和多条件逻辑
- 统一布尔值处理：模板引擎中布尔值统一使用字符串表示，确保条件评估一致性
- 优化元数据提取流程：在节点完成后统一提取元数据，避免每个 step 后重复处理
- 增强节点间数据传递支持，通过 `extract` 字段提取数据并在后续节点使用
- 新增条件边测试用例：支持参数条件、元数据条件、复杂条件、多条件逻辑和边界情况
- 简化本地执行器流输出处理：统一使用 `streamOutput` 方法
- 完善并行节点执行和步骤级别的运行时恢复功能
- 优化执行器信息追踪（Kubernetes、Local）
- 更新示例工作流运行器：支持命令行参数指定配置文件，移除交互式选择
- 修复 Docker executor 返回值错误和资源泄漏问题
- 修复 Kubernetes executor 类型断言安全问题（ContainerStatuses 长度检查）
- 修复 Docker executor channel 关闭检测，避免资源泄漏

---

## [Unreleased] - 2026-03-22

- 新增 Workflow 运行时状态持久化功能
- 新增控制台日志推送
- 增强 Metadata 线程安全性和渲染功能
- 新增执行器信息追踪（Docker、Kubernetes、Local）
- 新增可执行程序支持（`bin/main.go`）
- 优化配置解析和错误处理
- 大幅提升测试覆盖率

---

## [Unreleased] - 2026-03-15

- 新增参数模板渲染功能，支持 Param 自引用和嵌套结构
- Metadata 支持引用 Param
- 更新 README 和配置文档

---

## [2026-03-14] - 2026-03-14

- 新增输出提取功能（CodecBlockExtractor、RegexExtractor）
- 完善 Workflow 执行逻辑
- 新增 README_ZH.md 中文文档
- 添加描述配置和 GitNexus 支持

---

## [2026-02-26] - 2026-02-26

- 新增 Docker 执行器
- 新增 Local 执行器
- Kubernetes 执行器重构：放弃 CRD 方式，改为直接创建 Pod
- 优化代码组织

---

## [2026-02-25]

- 新增模板引擎支持
- 新增条件边执行功能
- 新增元数据管理系统
- Workflow Runtime 重构，支持进程安全的并发执行
- 配置文件系统增强
- 新增 Graph 文本绘图支持
- 修复死锁和多起始节点问题
- 大幅提升测试覆盖率
