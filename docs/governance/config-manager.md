# config_manager 治理评审（E1 灰度④）

## 风险面
config_manager 提供受控的配置读取/修改/回读。与 shell sed/重定向等价但绕过 shell 语法层；
错误配置直接破坏启动与认证面——fstab 错→重启无法挂载、sshd_config 错→远程失联、
sudoers 错→提权面损坏。且 server 端 API 直改不经 shell，宿主侧黑名单只能拦"方案步骤文本"
（shell 形态）里的等价灾难动作，server 端 `_safety_gate` 是配置写操作的主闸。

## 上线前置（全部满足才允许绑定）
1. bianque 宿主侧 ScreenSteps 已覆盖配置类灾难模式（重定向覆写/就地改写 fstab、sshd_config、
   sudoers、/etc 权限清零等，见 executors/blacklist.go 灰度④段）。
2. MCP server 端 `_safety_gate` 对 config_manager 写操作按 MEDIUM/HIGH 评级：
   认证与启动挂载面（fstab/passwd/shadow/sudoers/sshd_config）一律 HIGH（触发 L4 双确认）。
3. 仅 heal-execute 在审批通过后调用；写前必须快照备份（.bak+时间戳），方案回退步骤须含快照恢复。

## 实弹记录
- [ ] 待目标 Linux 机复验（容器环境文件系统/SELinux 语义受限）
