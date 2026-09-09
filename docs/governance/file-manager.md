# file_manager 治理评审（E1 灰度②）

## 风险面
file_manager 提供受控的文件读取/写入/移动。与 shell_execute 不同，它绕过 shell 语法层，
但任意路径写等价于任意代码执行的前置（如写 /etc/cron.d/）。

## 上线前置（全部满足才允许绑定）
1. bianque 宿主侧 ScreenSteps 已覆盖文件类灾难模式（mv /etc、全盘 find -delete 等）。
2. MCP server 端 `_safety_gate` 对 file_manager 的写入操作按 MEDIUM/HIGH 评级（路径白名单外一律 HIGH）。
3. 仅 heal-execute 在审批通过后调用；写入范围限业务目录，/etc /boot /boot/efi 禁写。

## 实弹记录
- [ ] 待目标 Linux 机复验（容器环境文件系统语义受限）
