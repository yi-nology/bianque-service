#!/usr/bin/env bash
# check-session-url-single-source.sh —— 会话 URL 写点单源门禁（D1 结构防线，2026-11-13）。
#
# 背景（D1 病根形态）：`#/sessions/<id>` 的写点曾散落——唯一显式写在 assetNavStore.openSession，
# 而裸调 selectSession 的六七个入口全漏写 ⇒ 详情在渲染、URL 停旧，刷新回旧会话、分享指错
# 对象（批次二百修列表入口时收敛不彻底的第二次发作）。D1 修复把写收进 selectSession 单源，
# 本门禁钉住**结构**：单源不得被删、任何第二写点出现即红——行为面已由
# web/src/store/sessionStore.url.test.ts 钉住，本门禁管「新代码绕过单源自己写」这条
# 测试覆盖不到的路径（判据面分工：测试=行为，门禁=结构）。
#
# 判据：
#   ① web/src 下**非单源本体、非测试**的文件里，任何「写动作行」（replaceState /
#      location.hash 赋值）带 `#/sessions` 字面量 ⇒ 红（第二写点=漂移起点）。
#      从 URL 解析回写的规范化（行内只有变量、无会话字面量）不算。
#   ② 单源本体必须存在（sessionStore.ts 同时含 `#/sessions/<id>` 字面量与 replaceState）
#      ——防「删掉单源」后判据①假绿（0 处写点时唯一性检查天然失明）。
#
# 退出码：0=通过；1=有判据被违反。
set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SRC="${ROOT}/web/src"
STORE="${SRC}/store/sessionStore.ts"
PASS=0
FAIL=0

[ -f "${STORE}" ] || { echo "check-session-url-single-source: 找不到 ${STORE}" >&2; exit 1; }

echo "── 单源本体存在性 ──"
src_text="$(cat "${STORE}")"
if printf '%s' "${src_text}" | grep -qF '#/sessions/${id}' && \
   printf '%s' "${src_text}" | grep -qF "replaceState"; then
  PASS=$((PASS + 1))
  echo "  ✅ selectSession 单源在位（字面量 + replaceState 齐备）"
else
  FAIL=$((FAIL + 1))
  echo "  ❌ 单源缺失：sessionStore.ts 不再同时含 #/sessions/<id> 字面量与 replaceState（删单源=判据①失明）" >&2
fi

echo "── 第二写点扫描（非单源、非测试）──"
hits=0
while IFS= read -r f; do
  case "${f}" in
    */store/sessionStore.ts) continue ;;
    *.test.ts|*.test.tsx|*.spec.ts|*.spec.tsx) continue ;;
  esac
  # 写动作行 + **会话详情** URL 字面量同现（正则写法：replaceState 或 location.hash 赋值）。
  # ⚠️ 判据面边界（2026-11-20 批626 收口）：只认 `#/sessions/<…>`（带 id 的详情写点）；
  # 裸 `#/sessions`（欢迎态）不算——它与 selectSession(null) 的写**同值幂等**，
  # openWelcome 的显式抹除是已裁决保留的第二写点（assetNavStore.test 钉住；
  # 见 assetNavStore.openWelcome 注释）。真正的漂移形态是「详情在渲染、URL 指着
  # 另一个会话 id」，裸欢迎态写不出错会话。退休条件：若 openWelcome 改为只经
  # selectSession(null) 写 URL 且测试不再钉显式写，可把判据面收回 `#/sessions`。
  while IFS= read -r line; do
    [ -n "${line}" ] || continue
    hits=$((hits + 1))
    echo "  ❌ ${f#"${ROOT}"/}: ${line}" >&2
  done < <(grep -nE "(replaceState|location\.hash[[:space:]]*=).*#/sessions/" "${f}" 2>/dev/null)
done < <(grep -rlE "replaceState|location\.hash[[:space:]]*=" "${SRC}" 2>/dev/null)
if [ "${hits}" -eq 0 ]; then
  PASS=$((PASS + 1))
  echo "  ✅ 无第二写点（会话 URL 的写只在 selectSession 单源）"
else
  FAIL=$((FAIL + 1))
fi

echo
if [ "${FAIL}" -eq 0 ]; then
  echo "check-session-url-single-source: 通过（${PASS} 项）"
  exit 0
fi
echo "check-session-url-single-source: 失败（通过 ${PASS}，失败 ${FAIL}）" >&2
exit 1
