#!/bin/sh
# laya 容器启动脚本：确保三个 checkpoint 在模型卷内，然后拉起 laya-serve。
#
# 为什么要这一步（而不是 build 期烘进镜像）：
#   模型是**数据**不是镜像的一部分。烘进镜像的后果是「改任一 pip 依赖 ⇒
#   模型层缓存失效 ⇒ 重下 3.7G」（215 实测 ~30 分钟）。放独立卷后，
#   依赖层随便重建，模型卷跨镜像版本存活。
#
# 离线/在线的判定：**按卷内目录是否已存在**，不按网络探测 ⇒
#   模型齐 ⇒ 纯离线启动（不联网、不等待）；
#   缺 ⇒ 先拉齐（215 上 HF 官方不通，走 HF_ENDPOINT=hf-mirror）。
#
# ⚠️ 拉取失败必须**响亮失败**（非零退出）：若这里「失败也照样起服务」，
#   现象是「容器 healthy 但每个请求 500」——本仓反复治理的「静默假生效」形态。
set -eu

REPOS="convaiinnovations/laya convaiinnovations/laya-multilingual convaiinnovations/laya-typed-decisions"
HUB_DIR="${HF_HOME:-/models/hf}/hub"

# 三个 checkpoint 各自的仓库目录名（HF 约定：models--<org>--<name>）
missing=0
for repo in $REPOS; do
    dir="models--$(echo "$repo" | tr '/' '-')"
    if [ ! -d "${HUB_DIR}/${dir}/snapshots" ]; then
        echo "── 缺 checkpoint: ${repo}（将下载）"
        missing=1
    fi
done

if [ "$missing" = "0" ]; then
    echo "── 模型齐备（${HUB_DIR}）⇒ 离线启动"
    export HF_HUB_OFFLINE=1
else
    echo "── 模型缺失 ⇒ 从 ${HF_ENDPOINT:-https://hf-mirror.com} 拉取（首次约 3.7G）"
    export HF_HUB_OFFLINE=0
    python - <<'PY' || { echo "❌ 模型拉取失败——不启动服务（避免『起来但每请求 500』）" >&2; exit 1; }
import sys
from huggingface_hub import snapshot_download
repos = ("convaiinnovations/laya",
         "convaiinnovations/laya-multilingual",
         "convaiinnovations/laya-typed-decisions")
for repo in repos:
    path = snapshot_download(repo_id=repo)
    print("downloaded", repo, "->", path, flush=True)
PY
    export HF_HUB_OFFLINE=1
    echo "── 模型拉取完成 ⇒ 离线启动"
fi

exec laya-serve
