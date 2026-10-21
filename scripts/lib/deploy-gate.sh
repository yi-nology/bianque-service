#!/usr/bin/env bash
# deploy-gate.sh — 部署后健康闸的**纯判定面**（可被 deploy-215.sh 与测试共同 source）。
#
# 定位（批次三百八十五，2026-10-21 实弹）：deploy-215.sh 的健康验证此前是
# 「sleep 30 → 打印结果 → 无条件输出『部署完成』」——**判定结果从未参与退出码**。
# 实弹形态：容器还在 "health: starting" 时 /health 已 503，脚本照样打出
# 「部署完成：adf4783c（rsync）」，操作员据此离场 ⇒ **假绿**。
# 假绿比没有门禁更坏：没有门禁时操作员知道「没验过」，假绿时他以为「验过了」。
#
# 形态纪律：**取样面与判定面分离**。
#   - 取样（ssh/curl/inspect 的执行与解析）在 deploy-215.sh；
#   - 判定（什么算通过）在本文件——纯函数、只吃入参、只吐结论与退出码。
# 理由：判定点必须能被单测**打到**。若判定写死在脚本主体里，「测试」只能是
# 文本匹配（自指、恒绿）；抽成纯函数后，测试能直接喂边界值并断言退出码。
#
# 退出码：0=放行；1=拦下（并逐项打印结论）。
#
# 用法：
#   source scripts/lib/deploy-gate.sh
#   deploy_gate_verdict <容器状态> <health_http码> <health_body> <console_http码> <容器内版本> <期望版本>

# deploy_gate_health_ok：/health 深检是否通过。
#   判据 = HTTP 200。健康包（oekit/hertz/health）在任一检查项失败时返回
#   503 + code=503（"service unhealthy"），degraded 仍返 200。
#   **不**用 body 里的 "status":"ok" 文本判定——子检查项各自也带 status 字段，
#   文本匹配会命中局部 ok 而放过整体 error（判据自指的又一形态：拿子串当真值）。
deploy_gate_health_ok() {
  [ "$1" = "200" ]
}

# deploy_gate_console_ok：控制台页面可达（内嵌资源存在且页面本身 200）。
deploy_gate_console_ok() {
  [ "$1" = "200" ]
}

# deploy_gate_version_ok：容器内二进制版本 == 本仓 HEAD 短 sha。
# 版本不符 = 发出去的不是本次要发的东西（worktree 指错 / 镜像 tag 错 / rsync 传了旧产物）
# ⇒ 必须拦下，否则「部署成功」与「跑的是新版本」是两件事。
deploy_gate_version_ok() {
  local want="$1" got="$2"
  [ -n "$want" ] && [ "$want" = "$got" ]
}

# deploy_gate_container_ok：容器健康状态为 healthy。
# starting = 还在起（探针 start_period 内），不算失败但也不算通过；
# unhealthy = 探针连续失败，是硬失败。
#
# ⚠️ 判据用 **`(healthy)` 词元**而非 `*healthy*` 子串：docker 的状态串
# "Up 1 minute (unhealthy)" 里**含子串 "healthy"**——`case "$1" in *healthy*)`
# 会把 unhealthy 判成通过（子串匹配的经典形态：拿更长的词的一部分当真值）。
# 本仓已因「裸数字匹配」交过学费（数字是更长数字的一部分），这里是同一族在
# 英文词上的形态；且本条正是被门禁的用例 ② 当场抓出来的。
deploy_gate_container_ok() {
  case "$1" in
    *unhealthy*) return 1 ;;
    *"(healthy)"*) return 0 ;;
    *) return 1 ;;
  esac
}

# deploy_gate_verdict：汇总判定，0=放行 / 1=拦下。
# 参数：容器状态 / health HTTP 码 / health body / console HTTP 码 / 容器内版本 / 期望版本
deploy_gate_verdict() {
  local cstate="$1" hcode="$2" hbody="$3" ccode="$4" gotver="$5" wantver="$6"
  local rc=0

  if deploy_gate_container_ok "$cstate"; then
    echo "  ✅ 容器状态：${cstate}"
  else
    echo "  ❌ 容器状态：${cstate}（期望 healthy）" >&2
    rc=1
  fi

  if deploy_gate_health_ok "$hcode"; then
    echo "  ✅ /health 深检：HTTP ${hcode}"
  else
    echo "  ❌ /health 深检：HTTP ${hcode}（期望 200）——响应：${hbody:0:200}" >&2
    rc=1
  fi

  if deploy_gate_console_ok "$ccode"; then
    echo "  ✅ /console：HTTP ${ccode}"
  else
    echo "  ❌ /console：HTTP ${ccode}（期望 200）" >&2
    rc=1
  fi

  if deploy_gate_version_ok "$wantver" "$gotver"; then
    echo "  ✅ 版本核对：${gotver}"
  else
    echo "  ❌ 版本核对：容器内 '${gotver}' != 期望 '${wantver}'" >&2
    rc=1
  fi

  return $rc
}
