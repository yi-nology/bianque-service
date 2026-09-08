# bianque 部署（麒麟 standalone）

## 1. 产物
`make release-standalone` 产出 bin/release/{bianque-linux-arm64,amd64}.tar.gz 形态文件
（二进制 + etc/ + sha256sums.txt）。**免 CGO、静态链接**，拷入麒麟即可运行。

## 2. 目录约定（/opt/bianque）
```
/opt/bianque/
├── bianque                 # 二进制
├── etc/config-prod.yaml    # 配置
├── knowledge/              # 知识库（飞轮自动归档 cases/）
├── data/                   # SQLite（自动创建）
└── bin/                    # （可选）辅助脚本
```

## 3. systemd
```bash
sudo cp deploy/systemd/bianque.service /etc/systemd/system/
sudo systemctl daemon-reload && sudo systemctl enable --now bianque
journalctl -u bianque -f
```
加固项（NoNewPrivileges/ProtectSystem/ReadWritePaths）已内置 unit。

## 4. 健康与验收
- `curl 127.0.0.1:8900/health` → {"status":"ok"}
- 控制台：`http://<host>:8900/console`（创建会话/审批/事件流）
- 一键验收：`./scripts/e2e-acceptance.sh`（BASE 变量可指向远端）

## 5. cluster 形态（Phase③ 后段）
compose 参考 deploy/docker-compose.yml（PG+Redis+NATS）；
systemd 同理多副本：各自 -env cluster-a/cluster-b（不同端口与 instance_id）。

## 6. 升级
停服务 → 替换二进制 → 起服务（AutoMigrate 只增不改，数据天然兼容；
跨版本 schema 变更见 CHANGELOG 迁移说明）。
