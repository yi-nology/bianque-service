#!/usr/bin/env bash
# deploy-transfer.sh — 发版**传输判定面**（纯函数；deploy-215.sh 与门禁共用同一入口）。
#
# 定位（2026-11-12 实弹）：rsync 路径此前只信「rsync 退出码 0」——实测 openrsync 的
# --partial 重试会产出「尺寸对、内容错」的文件（rsync 自己认为成功）⇒ 坏二进制会被
# 直接送进 compose build ⇒ 坏版本上线。
# ⇒ 两个判定点抽成纯函数（与 deploy-gate.sh / deploy-preflight.sh 同一形态）：
#   ① deploy_transfer_same_verdict <local_sha> <remote_sha>：内容判等（sha256）
#      0 = 同版免传；1 = 需传输。
#   ② deploy_transfer_verify_verdict <local_sha> <remote_sha>：传输后逐字节校验
#      0 = 一致；1 = 不符（**必须中止发版**）。
#
# 形态纪律：判定点写在脚本主体里 ⇒ 测试只能是文本匹配（自指、恒绿）；抽成纯函数后，
# 门禁能直接喂**边界值**并断言退出码（含最容易漏的「空哈希」）。
#
# ⭐ 边界纪律：**空哈希永远不算通过**。
#   「空 == 空」是字符串相等，不是「内容一致」——若把两个空串判成一致，则
#   ①「本地文件不存在」会「校验通过」⇒ 假绿（坏产物零校验进生产）；
#   ②「远端文件不存在」会「判同版免传」⇒ 永远发不出去（静默空操作）。
#   ⇒ 两个判定点都要求**两端哈希非空**。
#
# 退出码：0=通过（同版/一致）；1=需传输 / 不符。
# 用法：
#   source scripts/lib/deploy-transfer.sh
#   deploy_transfer_same_verdict  <local_sha> <remote_sha>
#   deploy_transfer_verify_verdict <local_sha> <remote_sha>

# deploy_transfer_same_verdict：内容判等（远端 sha256 == 本地 sha256 ⇒ 同版免传）。
#   0 = 同版（可跳过传输）；1 = 需传输（含「取不到哈希」与「哈希不同」）。
deploy_transfer_same_verdict() {
  local lh="${1:-}" rh="${2:-}"
  [ -n "${lh}" ] || return 1
  [ -n "${rh}" ] || return 1
  [ "${lh}" = "${rh}" ] || return 1
  return 0
}

# deploy_transfer_verify_verdict：传输后逐字节校验。
#   0 = 两端 sha256 一致（可继续发版）；1 = 不符/取不到（**必须中止发版**）。
deploy_transfer_verify_verdict() {
  local lh="${1:-}" rh="${2:-}"
  [ -n "${lh}" ] || return 1
  [ -n "${rh}" ] || return 1
  [ "${lh}" = "${rh}" ] || return 1
  return 0
}
