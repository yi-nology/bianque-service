# system_manager 治理评审（E1 灰度⑤）

## 风险面
system_manager 提供受控的服务单元/系统状态操作（start/stop/restart/enable/disable/mask、
账户状态等）。mask/disable 关键服务（sshd/journald/dbus）、锁定或删除 root 账户、
清空 crontab 属于失联/不可救援动作——比一次错误重启严重得多。宿主侧黑名单拦方案步骤
文本（shell 形态）里的等价动作；server 端 `_safety_gate` 对 API 直操是主闸。

## 上线前置（全部满足才允许绑定）
1. bianque 宿主侧 ScreenSteps 已覆盖系统类灾难模式（mask/disable 关键服务、删除/锁定
   root、crontab -r 等，见 executors/blacklist.go 灰度⑤段）。
2. MCP server 端 `_safety_gate` 评级：mask/disable/账户操作一律 HIGH（触发 L4 双确认）；
   restart/reload 走审批常规档（MEDIUM）。
3. 仅 heal-execute 在审批通过后调用；对 sshd 等远程通道服务的变更，方案必须含
   "连接保活"回退步骤（变更后自检连接，失败即回滚单元状态）。

## 实弹记录
- [ ] 待目标 Linux 机复验（容器环境 systemd 语义受限）
