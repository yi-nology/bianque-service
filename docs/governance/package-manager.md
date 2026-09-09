# package_manager 治理评审（E1 灰度③）

## 风险面
包管理 remove/erase 直接影响系统完整性——RPM 系（yum/dnf/rpm -e）与 Debian 系（apt/apt-get remove|purge、dpkg -r/-P）同险；
remove 关键包（openssh / kernel|linux-image / systemd / glibc|libc6 / dbus / sudo）
可导致不可远程恢复。

## 上线前置
1. bianque 宿主侧 ScreenSteps 拦截 remove 关键包（openssh / kernel|linux-image / systemd /
   glibc|libc6 / dbus / sudo；覆盖 yum/dnf/rpm 与 apt/apt-get/dpkg 两族，另拦防火墙失防
   iptables -F / nft flush ruleset / ufw disable|reset）。
2. install 一律先 dry-run（`yum install --assumeno` / `apt-get -s install`）回显事务摘要再实装。
3. 仅 heal-execute 审批后调用；源仓库限目标平台官方源（麒麟/CentOS/openEuler/Ubuntu 官方源）。

## 实弹记录
- [ ] 待目标 Linux 机复验
