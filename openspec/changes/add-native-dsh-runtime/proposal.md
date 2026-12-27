# Proposal: Multica 内置 DeepSeek Harness 原生接入

## Why

Multica 已有内置 DeepSeek Harness（DSH）运行时，但现有执行入口依赖旧桥接，不能直接使用当前官方 Desktop 自带的原生 ACP。用户应能在 Windows 和 macOS 上安装官方 DSH 后直接派单，不必配置自定义运行时或安装桥接。

## What Changes

- 在 Windows 和 macOS 执行设备上自动发现兼容的官方 DSH，沿用现有 `dsh` 内置身份。每台设备保留一条内置记录；多台设备可各自提供运行时。
- 用原生 ACP 在被选中的设备执行任务。继续使用 Multica 现有的智能体、模型选择、聊天、看板、权限、MCP、取消和会话续接规则，不建立第二套业务流程。
- 保留现有桥接路径和历史记录。原生路径不触发桥接安装或卸载，也不会把旧桥接会话当作 ACP 会话续接。
- 复用运行时详情页。原生路径没有计费用量时明确显示未上报，不将未知记成零；已有统计保留，部分覆盖不当作完整总量。
- 本次只改 Multica。两平台完成执行和展示验收即可发布；DSH 上游用量出口是独立事项，不是此次发布依赖。不做第三方计价改造、通用 ACP 配置页或跨设备会话同步。

## Capabilities

### New Capabilities

- `deepseek-harness-runtime`: DSH 内置运行时的跨设备发现、原生执行、会话兼容与缺用量展示。现有行为尚无对应 OpenSpec 规格，本次用一个能力规格记录。

### Modified Capabilities

## Impact

- Multica daemon：DSH 发现、探测、注册和进程执行。
- Multica agent backend：原生 ACP 的模型、任务事件、权限和续接适配，保留已有桥接后端。
- 共享运行时界面：沿用原有详情页及访问规则，准确展示缺用量。只在现有数据不能表达该状态时调整 Multica 内部状态链路；不另建统计系统。
- 部署验证包含 Windows 和 macOS daemon；服务器和 Web 仅发布本变更实际依赖的兼容或展示改动。官方 DSH 不改动。
