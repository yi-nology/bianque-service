# 凭证主密钥轮换 Runbook（批次二百七十六，企业级 P1 密钥治理）

> 2026-10-10。主密钥（AES-256-GCM）密封两块面：`bq_credential.payload_enc`
> （凭证字段）+ `bq_setting` 前缀行 `llm.profile_key.*`（设置页模型 API Key）。
> 轮换 CLI 覆盖两面；丢失主密钥=两面密文全部永久不可解（备份纪律见
> docs/BACKUP_DR_RUNBOOK.md §1 credentials.key 最高优先）。

## 1. 主密钥来源链（三选一，env > key_command > 文件）

| 来源 | 配置 | 适用 |
|---|---|---|
| 环境变量 | `credentials.master_key_env`（缺省 BQ_CREDENTIAL_KEY） | 容器/K8s secret 注入 |
| **KMS 命令** | `credentials.key_command`（env BQ_CREDENTIAL_KEY_COMMAND） | Vault/云 KMS CLI 对接（不引厂商 SDK） |
| 密钥文件 | `<data>/credentials.key`（0600，缺则生成） | 单机缺省 |

KMS 命令示例（stdout 须为 32 字节 hex/base64）：

```yaml
credentials:
  key_command: "vault kv get -field=key secret/bianque"       # HashiCorp Vault
  # key_command: "aws kms decrypt --ciphertext-blob fileb://enc.bin --output text --query Plaintext --output text"  # 云 KMS（需自建 wrapper 输出 hex）
```

安全纪律：命令按空白切 argv **直 exec 不过 sh**（防配置面变任意脚本入口）；需要
管道/引号的场景先包一层脚本文件（`/opt/bianque/bin/get-key.sh`，0700 root 属主）
再指给 key_command。5s 超时；密钥不回显日志。

## 2. 轮换时机

- **定期**（合规基线通常 90~365 天）；
- **即时**：主密钥疑似泄露（credentials.key 外泄/离职交接/供应链事件）；
- 主密钥人员权限变更后。

## 3. 标准轮换序（单副本/多副本通用骨架）

```bash
# 0) 前置：备份 credentials.key + pg_dump/sqlite 快照（BACKUP_DR_RUNBOOK §2/§3）——
#    轮换失败回退依赖旧钥在手
NEW=$(openssl rand -hex 32)            # 32 字节 hex；base64 亦可
# 1) 轮换（旧钥按配置链取；新钥经 BQ_CREDENTIAL_KEY_NEW）
BQ_CREDENTIAL_KEY_NEW=$NEW bianque credentials rekey -env prod
#   → 凭证行轮换: 成功=N 失败=0 / llm 档案密封行轮换: 成功=M 失败=0
#   ⚠ -env 读的是**相对当前工作目录**的 etc/config-<env>.yaml（conf.LoadFrom 拼相对路径）：
#     在部署机（/opt/bianque 等）上跑，先 cd 到含 etc/config-prod.yaml 的目录，
#     否则报「读取配置 etc/config-prod.yaml 失败」；数据目录用 -data <dir> 显式指定。
# 2) 落新钥（按你的来源链）：
#    文件型：加 -write-key-file 顺手落 credentials.key（0600）
#    env 型：更新容器/K8s secret
#    KMS 型：更新 KMS 里的密钥版本，key_command 取新值
# 3) 滚动重启主进程（多副本逐个）——进程内存里的旧钥随重启换新
# 4) 验证：凭证页任选一条「测试连接」+ 设置页模型档案回读 + /health 全绿（data.status=ok）
```

**失败语义**：逐行推进失败计数不回滚（部分失败要可见而非整体回滚）；失败行保留
旧密文——修复（通常是某行旧密文本就损坏）后**重跑即收敛**；`失败>0` 时退出码 1
且**勿切新钥/勿重启**（混钥状态下重启=失败行永不可解）。

## 4. 密钥泄露应急（与定期轮换的差异）

1. 先断面：疑似泄露即在 KMS/env 侧作废旧钥访问（若 KMS 型）；
2. 轮换同 §3，但 **视为安全事件**：轮换后按 docs/TOOL_PERMISSION_AUDIT 与审计链
   （bq_audit_log）回查泄露窗内的 credential.* 动作；
3. 泄露凭证本身（不只是主密钥）要逐条重置——主密钥轮换不修复已外泄的明文凭证。

## 5. 常见故障

| 症状 | 处置 |
|---|---|
| rekey 报「旧主密钥加载失败」 | 来源链没取到旧钥（env 没配/key_command 失败/credentials.key 不在 dataDir）——**切勿放任其生成新钥**（chain 只在全未配置时生成；命令失败即报错不冒充） |
| 部分行解密失败 | 旧行密文损坏或属于**更老一代密钥**（历史换钥残留）——按行核 payload_enc；修不了的行记工单，重跑收敛其余行 |
| 换钥后模型档案读不出 | 漏了 llm 档案密封行（本 CLI 已覆盖双面；若用历史 cmd/cred-rotate 工具干的活会踩此坑——已撤销该工具） |
| 双副本同时跑 rekey | 勿做——逐行 CAS 无互相覆盖但计数会互相干扰；单点执行 |
| 新钥丢了 | 从备份还原 credentials.key/密文快照回退（步骤 0 的价值）；无备份=密文永久不可解，按凭证重录处置 |

## 6. 与备份/升级剧本的关系

- 主密钥是备份清单第一优先（BACKUP_DR_RUNBOOK §1）；
- 换钥不动 schema、不进迁移账本（UPGRADE_ROLLBACK_RUNBOOK 无关）；
- e2e/评测沙盘各自独立密钥（BQ_SQLITE_PATH 目录派生），互不干扰。
