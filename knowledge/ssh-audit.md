# SSH 安全检查要点（暴力破解/Root 登录）

## 暴力破解判定
- /var/log/secure（RHEL 系）或 /var/log/auth.log（Debian 系）中 "Failed password" 1 分钟内 ≥10 次且源 IP 集中 → 高概率暴破。
- lastb 输出集中扫描是首选。

## 配置基线
- PermitRootLogin no（或 prohibit-password）；PasswordAuthentication no（仅密钥）；MaxAuthTries ≤4。
- 默认基线因发行版而异：麒麟 V10 历史默认允许 root 密码登录（需整改项）；Ubuntu 默认 prohibit-password。按实测 sshd_config + 运行时判读，不按发行版刻板印象。

## 无法验证的场景
- 日志文件不存在/服务未启用：标注"需人工核查"，不得判"无攻击"。
- 容器环境 sshd 未启用：SSH 暴破风险本身不成立，但需确认宿主侧。
