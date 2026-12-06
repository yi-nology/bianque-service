#!/usr/bin/env bash
# set-pricing-215.sh — 在 215 生产写入 `llm.pricing` 覆盖层（影子单价），一条命令、可回滚。
#
# 用法：
#   scripts/set-pricing-215.sh --dry-run     # 只打印将要写入的值与当前值（不改任何东西）
#   scripts/set-pricing-215.sh --apply       # 写入 bq_setting 的 llm.pricing 键
#   scripts/set-pricing-215.sh --rollback    # 回滚到 --apply 前的备份（键 llm.pricing.bak-<ts>）
#
# # 为什么需要这个脚本（不是「一条 SQL 自己敲」）
#
# 1. **数字不能手抄**：本脚本内置的每个单价都带**出处与采集日期**（见 PRICES 段），
#    且带**换算自检**（--apply 前先验算「人民币原价 × 汇率 = 影子价」）。
#    §8.54 的缺陷本体就是「厂商人民币价被当美元填」——手敲数字是那个缺陷的温床。
# 2. **口径必须写在旁边**：影子价是「若按量付费要花多少」的可比口径；
#    **生产实际走百炼 Token Plan 席位订阅（¥198/座席/月，额度内边际成本 0）**
#    ⇒ 影子价 ≠ 实际账单。口径不写清楚，下一个读成本面板的人会误当真实支出。
# 3. **写完不算生效**：覆盖层落库后需触发热更（`AttachRuntimeAppliers` 的重放
#    在 boot 时做；运行中可用设置页「模型定价」保存触发，或滚动重启）。
#    本脚本打印当前生效值供核对（读的是 DB 覆盖层；生效值另见启动 WARN）。
#
# # 幂等与回滚
#
# - 幂等：同一份价格重复执行结果相同（upsert 语义，键 llm.pricing）。
# - 回滚：--apply 前把原值另存为 `llm.pricing.bak-<时间戳>` 键；
#   --rollback 读该键还原并删掉备份键（找不到备份 ⇒ 拒绝执行，不猜）。
#
# # 安全
#
# - 密钥不落盘、不回显：本脚本只碰 `bq_setting` 的 `llm.pricing` 一个键（价格，非秘密）。
# - 默认 --dry-run：不加 --apply 绝不写。
# - 依赖 215 可达（当前本机在热点网关时不可达 —— 脚本会直接失败并说明）。

set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
REMOTE="${BQ_DEPLOY_REMOTE:-root@10.44.129.215}"
DIR="${BQ_DEPLOY_DIR:-/opt/bianque}"
SSH="ssh -o ProxyJump=none -o ConnectTimeout=15 ${REMOTE}"
KEY="llm.pricing"

# ── PRICES 段：影子单价真相源（改这里就是改脚本行为，改前请同步台账 §8.54）──
#
# 采集日期 2026-10-22；汇率 CNY→USD = 0.149493（open.er-api.com 当日报价）。
# 厂商按**人民币**报价 ⇒ 影子价 = 人民币原价 × 汇率（取两位小数）。
#
#   百炼按量价（华北2北京，DeepSeek 第三方模型）：
#     deepseek-v4.1-flash  输入 忙时 ¥2 / 闲时 ¥1；输出 忙时 ¥8 / 闲时 ¥4（每百万 token）
#     busy=北京时间 08:00–22:00，idle=22:00–次日 08:00，Batch 调用半价
#   百炼按量价（qwen3.8-flash，0<Token≤1M，无峰谷分档）：
#     输入 ¥0.8 / 输出 ¥2.7（每百万 token）
#
# 影子价取**忙时档**（保守上界：闲时价减半 ⇒ 用闲时配价会系统性低估成本）。
CNY_INPUT_DEEPSEEK="2"     # ¥/1M（忙时）
CNY_OUTPUT_DEEPSEEK="8"    # ¥/1M（忙时）
CNY_INPUT_QWEN="0.8"       # ¥/1M
CNY_OUTPUT_QWEN="2.7"      # ¥/1M
FX="0.149493"              # CNY→USD

MODE="dry-run"
for a in "$@"; do
  case "$a" in
    --dry-run) MODE="dry-run" ;;
    --apply) MODE="apply" ;;
    --rollback) MODE="rollback" ;;
    *) echo "未知参数: ${a}（支持 --dry-run / --apply / --rollback）"; exit 1 ;;
  esac
done

# 换算：人民币原价 → 美元影子价（两位小数）。用 awk 做定点运算（不依赖 bc）。
shadow() { awk -v cny="$1" -v fx="$FX" 'BEGIN{printf "%.2f", cny*fx}'; }

DEEPSEEK_IN="$(shadow "${CNY_INPUT_DEEPSEEK}")"
DEEPSEEK_OUT="$(shadow "${CNY_OUTPUT_DEEPSEEK}")"
QWEN_IN="$(shadow "${CNY_INPUT_QWEN}")"
QWEN_OUT="$(shadow "${CNY_OUTPUT_QWEN}")"

NEW_VALUE="{\"deepseek-v4.1-flash-1017\":{\"input_per_m\":${DEEPSEEK_IN},\"output_per_m\":${DEEPSEEK_OUT}},\"deepseek-v4.1-flash\":{\"input_per_m\":${DEEPSEEK_IN},\"output_per_m\":${DEEPSEEK_OUT}},\"qwen3.8-flash\":{\"input_per_m\":${QWEN_IN},\"output_per_m\":${QWEN_OUT}}}"

# ── 交叉核对：算出的影子价必须与**判据侧真相源**一致 ──
#
# ⚠ 为什么不是「影子价 vs 影子价」的自检（同义反复）：
#   影子价**就是**从厂商价算出来的 ⇒ 若「厂商价」与「影子价」同时被改错，
#   「影子价 == 厂商价 × 汇率」这条自检**照样绿**（实测：把 ¥2 改成 ¥3，
#   影子价随之变 0.45，自检全绿）⇒ 那是**假门禁**。
#   真门禁必须拿**独立持有的第二份数据**来比：判据侧
#   `internal/conf/pricing_examples_test.go` 的 `vendorShadowPrice` 表
#   （那里独立记着「模型 → 厂商价 + 汇率 + 期望影子价 + 出处」）。
#   本脚本从**厂商价 + 汇率**算，判据侧**独立手填期望值** ⇒ 两者不一致即真错。
#   （两处不同步 ⇒ 必有一处错 ⇒ 拒绝写，让它当场暴露。）
#
# 判据真相源里没有的模型 ⇒ 本脚本算出的值无处核对 ⇒ 拒绝写（不写「无法核对」的值）。
EXPECT_TABLE="${ROOT}/internal/conf/pricing_examples_test.go"

check_against_truth() {
  local model="$1" got_in="$2" got_out="$3"
  local want_in want_out
  # 从判据真相源的 Go 结构体字面量里取期望值：
  #   Model: "deepseek-v4.1-flash",
  #   InputPerM: 0.30, OutputPerM: 1.20,
  # 取值方式：定位含该 Model 的行，往后找 InputPerM:/OutputPerM: 字段，
  # **只取字段名后第一个数字**（`gsub` 剥全文会把注释里的数字也粘进来——
  #  实测踩过：得到 "0.301.20" 这种串）。
  want_in="$(awk -v m="${model}" '
    index($0, "Model:") && index($0, "\"" m "\"") {found=1}
    found && /InputPerM:/ {
      s=$0; sub(/.*InputPerM:[[:space:]]*/, "", s); sub(/[^0-9.].*$/, "", s); print s; exit
    }
  ' "${EXPECT_TABLE}")"
  want_out="$(awk -v m="${model}" '
    index($0, "Model:") && index($0, "\"" m "\"") {found=1}
    found && /OutputPerM:/ {
      s=$0; sub(/.*OutputPerM:[[:space:]]*/, "", s); sub(/[^0-9.].*$/, "", s); print s; exit
    }
  ' "${EXPECT_TABLE}")"
  if [ -z "${want_in}" ] || [ -z "${want_out}" ]; then
    echo "拒绝执行：判据真相源（$(basename "${EXPECT_TABLE}")）里没有 ${model} 的期望影子价" >&2
    echo "  ⇒ 无法交叉核对 ⇒ 请先在 vendorShadowPrice 表登记厂商价与期望值" >&2
    exit 1
  fi
  if [ "${got_in}" != "${want_in}" ] || [ "${got_out}" != "${want_out}" ]; then
    echo "拒绝执行：${model} 算出的影子价 (${got_in}/${got_out}) 与判据真相源 (${want_in}/${want_out}) 不一致" >&2
    echo "  ⇒ 两处不同步必有一处错（脚本的厂商价/汇率 vs 判据的期望值）" >&2
    exit 1
  fi
}

check_against_truth "deepseek-v4.1-flash" "${DEEPSEEK_IN}" "${DEEPSEEK_OUT}"
check_against_truth "qwen3.8-flash" "${QWEN_IN}" "${QWEN_OUT}"
echo "── 交叉核对通过：算出的影子价与判据真相源一致"

echo "── 影子单价（USD / 1M tokens；采集 2026-10-22，汇率 CNY→USD=${FX}）"
echo "   deepseek-v4.1-flash : in=${DEEPSEEK_IN} (¥${CNY_INPUT_DEEPSEEK} 忙时)  out=${DEEPSEEK_OUT} (¥${CNY_OUTPUT_DEEPSEEK} 忙时)"
echo "   qwen3.8-flash      : in=${QWEN_IN} (¥${CNY_INPUT_QWEN})  out=${QWEN_OUT} (¥${CNY_OUTPUT_QWEN})"
echo "   ⚠ 口径：影子单价 = 「若按量付费要花多少」的可比口径；生产实际走百炼 Token Plan"
echo "     席位订阅（¥198/座席/月，额度内边际成本 0）⇒ 影子价 ≠ 实际账单。"
echo "   ⚠ 写完不等于生效：覆盖层需触发热更（设置页保存或滚动重启）。"

psql() { $SSH "cd ${DIR} && docker compose exec -T postgres psql -U bianque -d bianque -tAc \"$1\""; }

if [ "${MODE}" = "dry-run" ]; then
  cur="$(psql "SELECT value FROM bq_setting WHERE key='${KEY}'" 2>/dev/null || true)"
  echo "── 当前 ${KEY}（DB 覆盖层）：${cur:-<无覆盖>}"
  echo "── 将写入：${NEW_VALUE}"
  echo "── dry-run：未改动任何东西（加 --apply 执行写入）"
  exit 0
fi

if [ "${MODE}" = "rollback" ]; then
  bak="$(psql "SELECT key FROM bq_setting WHERE key LIKE 'llm.pricing.bak-%' ORDER BY key DESC LIMIT 1" 2>/dev/null || true)"
  if [ -z "${bak}" ]; then
    echo "找不到备份键 llm.pricing.bak-* ⇒ 拒绝回滚（不猜当前值该还原成什么）"; exit 1
  fi
  old="$(psql "SELECT value FROM bq_setting WHERE key='${bak}'")"
  psql "UPDATE bq_setting SET value='${old}', updated_at=now() WHERE key='${KEY}'" >/dev/null
  psql "DELETE FROM bq_setting WHERE key='${bak}'" >/dev/null
  echo "── 已回滚：${KEY} 还原为备份 ${bak} 的值"
  echo "   ${old}"
  echo "── ⚠ 需触发热更方对运行中会话生效（设置页保存或滚动重启）"
  exit 0
fi

# --apply
cur="$(psql "SELECT value FROM bq_setting WHERE key='${KEY}'" 2>/dev/null || true)"
echo "── 当前 ${KEY}：${cur:-<无覆盖>}"
if [ "${cur}" = "${NEW_VALUE}" ]; then
  echo "── 已是目标值（幂等），未改动"
  exit 0
fi
ts="$(date +%Y%m%d%H%M%S)"
if [ -n "${cur}" ]; then
  psql "INSERT INTO bq_setting(key,value,updated_at) VALUES('${KEY}.bak-${ts}','${cur}',now()) ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value" >/dev/null
  echo "── 原值已备份到 ${KEY}.bak-${ts}"
fi
psql "INSERT INTO bq_setting(key,value,updated_at) VALUES('${KEY}','${NEW_VALUE}',now()) ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=now()" >/dev/null
echo "── 已写入 ${KEY}：${NEW_VALUE}"
echo "── ⚠ 需触发热更方对运行中会话生效（设置页保存或滚动重启）"
echo "── 回滚：scripts/set-pricing-215.sh --rollback"
