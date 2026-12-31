# 原生 DSH 验证记录

日期：2026-12-30。范围是开发与隔离兼容性验证，以及用户在目标 Windows 上完成的简单实机验收。隔离探测未读取、复制或记录真实凭据和个人会话内容；实机验收未记录任何凭据。

## 实机环境与路径

- Windows：Windows NT 10.0.26300 AMD64，交互式 PowerShell 5.1，当前用户为提升的 Administrator。`LOCALAPPDATA`、`TEMP`、`COMSPEC` 均已设置；`DSH_HOME`、`MULTICA_DSH_PATH` 未设置；`PATH` 中没有 `dsh` 或 `multica`；`%USERPROFILE%\.multica` 不存在。
- Windows 官方安装：DeepSeek Harness `0.4.0-rc.2`，标准用户级路径为 `%LOCALAPPDATA%\Programs\DeepSeek Harness\resources\runtime\cli\bin\dsh.cmd`。启动器是 `.cmd` 批处理，转发到应用自带运行时；验证使用这个标准安装路径，没有用临时复制或手填路径替代。
- 本机凭据路径：`%USERPROFILE%\.dsh` 下的常规 DSH 用户数据目录存在，凭据文件路径存在但内容未读取。探测时用临时 `DSH_HOME`，不验证模型认证。
- macOS：官方 Desktop `0.4.0-rc.2`，标准路径 `/Applications/DeepSeek Harness.app/Contents/Resources/runtime/cli/bin/dsh`；探测使用临时 `DSH_HOME` 和临时 `TMPDIR`。此前 macOS `0.3.0-rc.5` 的握手证据保留在设计文档中。
- 测试会话是提升的管理员用户，不是普通非管理员账户。普通非管理员 Windows 用户的 daemon 启动环境暂缓验收，当前只验收管理员账户场景。

## Windows 握手与会话隔离

官方 `.cmd` 启动器在临时 `DSH_HOME` 和临时存储补丁下完成：

- `initialize`：`protocolVersion` 为 1，公布 `mcpCapabilities`、`promptCapabilities`、`sessionCapabilities`；会话能力包含 `close`、`list`、`resume`。
- `session/new`：返回 `sessionId`；`configOptions` 包含 `model`（1 项）和 `reasoning_effort`（4 项）。
- `session/close`：成功；进程退出码 0，stderr 0 字节。
- 临时存储中只写入 `storage/sessions/.../session.v4.jsonl.zstd`（347 B）和 `storage/storages/session_projcache/sessions/....json`（2603 B）等本次探测文件。
- 个人 `.dsh` 的 `profiles` 只包含 `desktop`；探测前后 `profiles`、`sessions`、`storages` 的文件数和最新修改时间一致。
- 实际 Go 路径返回版本 `0.4.0-rc.2`，`ProbeDshNativeACP` 成功，`ListModels` 返回 1 个模型 `deepseek-official:deepseek-v4-flash`，未使用回退目录。
- 临时目录和 `DSH_HOME` 同时包含空格时，直接启动 `.cmd` 导致握手失败（退出码 2）。原生 DSH 在 Windows 改为显式通过 `cmd.exe /d /s /c` 传入完整命令行后，含空格路径的版本探测、握手和模型查询均成功。补充的 Windows 自动化用例验证含空格和 `&` 的补丁路径。

## macOS 当前版本复核

macOS 官方 `0.4.0-rc.2` 在临时 `DSH_HOME` 和临时 `TMPDIR` 下返回版本 `0.4.0-rc.2`；握手成功；模型查询返回同 1 个模型且未回退。临时会话和投影文件写入临时目录；个人 `~/.dsh` 的 `profiles`、`sessions`、`storages` 文件数和最新修改时间前后一致。

## 自动化检查

- macOS 本地：`go test ./pkg/agent -count=1` 全部通过。
- macOS 本地：`go test ./internal/daemon -run 'TestDshNativePlatformPaths|TestDshNativeRouting|TestDshNativeBuiltinChatAndResume|TestDshDesktop|TestProbeDsh' -count=1` 通过。
- Windows 交叉编译后运行：`TestDshNativePlatformPaths` 通过。
- Windows 交叉编译后运行：`TestWindowsBatchCommandLineQuotesSpacedArguments`、`TestDshNativeBatchInvocationPreservesSpacedAndAmpersandArguments` 通过。
- Windows 交叉编译后运行：全部 `TestDshACP*` 通过，覆盖握手、模型查询、原生执行与续接、权限拒绝、认证失败与崩溃、取消和超时。

## 本地 Windows 包校验

- 产物为本地构建，源码是 HEAD `459e7d4b0fd4559b3b6324060e370729dc980210` 加未提交改动，构建标记为 dirty；没有创建提交或发布标签。
- `multica-windows-amd64.zip` 含 `multica.exe`、`LICENSE`、`NOTICE`；SHA-256 为 `b71c5a475fc5494cd4d382fccd35efec34782fc2ae2227d74fe4e26b1c386a10`。
- `install-dsh-windows.ps1` 在目标 Windows 上以临时 `LOCALAPPDATA` 验证：使用同目录 zip 安装成功；设置本地 HTTP 的 `MULTICA_DSH_BASE_URL` 后下载安装成功；篡改校验和后退出码 1，未生成可执行文件；临时目录已清理。安装后的二进制版本输出为 `0.17.4-dsh`、`windows/amd64`。
- 本地包验证时 release 名 `dsh-v0.17.4-windows` 尚未上传 GitHub；随后已发布为预发行，包含安装脚本、Windows 压缩包和校验文件。隔离验证阶段没有执行 setup、登录、连接自建站点或写入真实用户安装目录；这些步骤随后由用户在目标 Windows 上完成。

## 目标 Windows 实机验收

- 用户在目标 Windows 以管理员账户安装本地候选包 `0.17.4-dsh`，daemon 在线并识别官方 DSH `0.4.0-rc.2` 运行时。
- 真实聊天成功返回回复，使用第三方模型供应商，执行环境为 Windows，工作目录位于 `%USERPROFILE%\multica_workspaces\...`。
- 看板任务由 `dsh` 自动接单，执行 `pwd`，把 Windows 工作目录评论到任务，并将状态改为已完成。
- 未手工验收权限交互、取消、用量展示、跨设备换跑和同一工作区双设备场景。普通非管理员 Windows 用户启动环境暂缓验收；OpenSpec 功能验收仅剩 4.1 未完成。发布与回退检查属于发布流程，不计入功能验收。
