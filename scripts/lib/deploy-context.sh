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
#    紧接着第二段又用 Dockerfile.runtime（无 curl）覆盖同一个 tag ⇒ 最终镜像**丢了 curl**；
# ③ 基镜像兜底 `sed -i` 打的模式是 `^FROM alpine:3.20$`，而仓内文件早已是
#    daocloud 源 ⇒ 兜底是**空操作**，失败时只会再失败一次。
#
# 修法要点：**两模式共用同一份产物路径变量**（从结构上杜绝再分叉）+
# **基镜像候选逐个尝试且不碰受版本控制的文件**（渲染到上下文目录里）。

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

# deploy_context_render_dockerfile <源 Dockerfile> <输出路径> <基镜像>
# 把源 Dockerfile 的 FROM 行换成给定基镜像，**渲染到输出路径**（不动源文件）——
# 旧实现用 `sed -i` 改受版本控制的文件再改回来，中途失败会把仓留在脏状态。
# 源文件里若没有可识别的 alpine:3.20 FROM 行 ⇒ 原样复制（由构建器报错，不静默）。
deploy_context_render_dockerfile() {
  local src="$1" out="$2" base="$3"
  if grep -qE '^FROM .*alpine:3\.20' "$src"; then
    sed -E "s|^FROM .*alpine:3\.20.*|FROM ${base}|" "$src" > "$out"
  else
    cp "$src" "$out"
  fi
  return 0
}

# deploy_context_base_candidates：基镜像候选顺序（先内网镜像源已缓存的钉版，
# 再 Docker Hub 直连）。写成函数而不是散落在脚本里的两处字面量——同源纪律。
deploy_context_base_candidates() {
  printf '%s\n' \
    "docker.m.daocloud.io/library/alpine:3.20" \
    "alpine:3.20"
}
