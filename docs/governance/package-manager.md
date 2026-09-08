# package_manager 治理评审（E1 灰度③）

## 风险面
yum/dnf install/remove 直接影响系统完整性；remove 关键包（openssh/kernel/systemd/glibc）
可导致不可远程恢复。

## 上线前置
1. bianque 宿主侧 ScreenSteps 拦截 remove 关键包（openssh/kernel/systemd/glibc）。
2. install 一律先 dry-run（`yum install --assumeno`）回显事务摘要再实装。
3. 仅 heal-execute 审批后调用；源仓库限麒麟官方源。

## 实弹记录
- [ ] 待麒麟目标机复验
