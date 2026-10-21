#!/usr/bin/env bash
# deploy-context.sh — 镜像模式的**产物装配面**（可被 deploy-215.sh 与测试共同 source）。
#
# 与 deploy-gate.sh 的分工（刻意分文件，勿合并）：
#   - deploy-gate.sh    = 判定面（什么算通过；只吃入参、只吐结论与退出码）
#   - deploy-context.sh = 装配面（把构建产物拼成镜像上下文；只做拷贝与渲染）
# 两者都必须是**纯函数**（无 ssh/无网络/无副作用），才能被单测打到。
#
# 存在理由（批次三百八十六实弹）：`--image` 模式此前**从未跑通过**——
# ① 装配面把工具产物路径写成 `bin/release/bianque-tools-linux-amd64`，
#    而它实际在 `tools/dist/`（rsync 模式写的是对的）⇒ 两模式各写一份字面量 ⇒ 分叉；
# ② 装配面第一段用 compose Dockerfile（alpine:latest + curl）建了个镜像，
#    紧接着第二段又按 Dockerfile.runtime（无 curl）覆盖同一个 tag ⇒ 最终镜像**丢了 curl**；
# ③ 基镜像兜底 `sed -i` 打的模式是某个钉版号，而仓内文件早已是
#    daocloud 源 ⇒ 兜底是**空操作**，失败时只会再失败一次。
#
# 修法要点：**两模式共用同一份产物路径变量**（从结构上杜绝再分叉）+
# **基镜像候选逐个尝试且不碰受版本控制的文件**（渲染到上下文目录里）。
#
# 批次三百八十七补：基镜像**版本本身也要单源**。此前候选表把某个钉版号写死在
# 本文件里、Dockerfile 里另写一份（3.20 / latest 各一份）⇒ 三处字面量各说各话，
# 实测两条发版路径的 userland 差 4 个 minor。现在版本**只从 Dockerfile 派生**
# （deploy_context_base_version）⇒ 候选表与 Dockerfile 不可能再分叉；
# 版本号不再出现在本文件的任何字面量里。

# deploy_context_assemble <ctx_dir> <主二进制> <工具二进制> <证书> <zoneinfo>
# 把四件构建产物铺进镜像上下文；缺件即非零退出并点名缺哪个（fail fast，不留
# 「cryptic 的 cp 报错」）。返回 0=齐备。
deploy_context_assemble() {
  local ctx="$1" main="$2" tools="$3" cert="$4" zone="$5"
  local missing=0 f
  for f in "$main" "$tools" "$cert" "$zone"; do
    if [ ! -f "$f" ]; then
      echo "deploy-context: 缺少构建产物：$f" >&2
      missing=1
    fi
  done
  [ "$missing" = "0" ] || return 1
  mkdir -p "$ctx" || return 1
  cp "$main" "$ctx/bianque-linux-amd64" || return 1
  cp "$tools" "$ctx/bianque-tools-linux-amd64" || return 1
  cp "$cert" "$ctx/ca-certificates.crt" || return 1
  cp "$zone" "$ctx/zoneinfo.zip" || return 1
  return 0
}

# deploy_context_base_version <Dockerfile>
# 从 Dockerfile 的 FROM 行取出**基镜像版本**（如 `3.24.2`）——运行时定义的**唯一来源**。
# 纯读取 + 纯输出；找不到可识别的 alpine FROM ⇒ 打印空行并返回 1（不猜、不兜底）。
deploy_context_base_version() {
  local src="$1" v
  [ -f "$src" ] || { echo ""; return 1; }
  v="$(sed -nE 's|^FROM[[:space:]]+[^[:space:]]*alpine:([^[:space:]]+).*|\1|p' "$src" | head -n1)"
  if [ -z "$v" ]; then
    echo "" >&2
    echo "deploy-context: $src 里没有可识别的 alpine FROM 行" >&2
    return 1
  fi
  printf '%s\n' "$v"
  return 0
}

# deploy_context_base_candidates <版本>
# 基镜像候选顺序：Docker Hub 直连 → 内网镜像源代理。**版本由入参给定**（调用方从
# Dockerfile 派生）⇒ 本文件不持有任何版本字面量（第三处字面量的根，本次拔掉）。
# 候选之间只有**镜像源路径**不同、版本相同 ⇒ 换源不换底座。
deploy_context_base_candidates() {
  local v="$1"
  [ -n "$v" ] || return 1
  printf '%s\n' \
    "alpine:${v}" \
    "docker.m.daocloud.io/library/alpine:${v}"
  return 0
}

# deploy_context_render_dockerfile <源 Dockerfile> <输出路径> <基镜像>
# 把源 Dockerfile 的 FROM 行与基镜像指纹 LABEL 换成给定基镜像，**渲染到输出路径**
# （不动源文件）——旧实现用 `sed -i` 改受版本控制的文件再改回来，中途失败会把仓留在脏状态。
# 匹配**与版本无关**（`^FROM …alpine:`）⇒ 换版本不必改本函数（此前这里写死 3.20，
# 与仓内文件永不匹配 ⇒ 渲染静默空操作）。源文件没有可识别的 FROM ⇒ 非零退出并点名
# （不静默复制一份原样出去让构建器报错——那是把失败推到更远的地方）。
deploy_context_render_dockerfile() {
  local src="$1" out="$2" base="$3"
  if [ ! -f "$src" ]; then
    echo "deploy-context: 找不到源 Dockerfile：$src" >&2
    return 1
  fi
  if ! grep -qE '^FROM[[:space:]]+[^[:space:]]*alpine:' "$src"; then
    echo "deploy-context: $src 里没有可识别的 alpine FROM 行（不静默复制原样）" >&2
    return 1
  fi
  sed -E \
    -e "s|^FROM[[:space:]]+[^[:space:]]*alpine:.*|FROM ${base}|" \
    -e "s|^LABEL[[:space:]]+bq\.runtime\.base=.*|LABEL bq.runtime.base=\"${base}\"|" \
    "$src" > "$out" || return 1
  return 0
}
