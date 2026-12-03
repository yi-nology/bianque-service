# 公开仓 bootstrap 程序（内部文档，不入公开仓）

> 批次五百五十一。公开仓创建与首次 push = 用户显式外向动作（spec §9）。

## 步骤

1. GitHub 上 tuxbuddy org 下创建仓 `bianque`（license=Apache-2.0，默认分支 master，**空仓不带 README**）。
2. 本地：`git clone git@github.com:tuxbuddy/bianque.git /tmp/oss-pub`（或复用本机已有 worktree）。
3. 复制公开侧自有件到位（deploy/oss/ → 仓根）：
   ```bash
   cd deploy/oss && cp LICENSE README.md CHANGELOG.md CONTRIBUTING.md SECURITY.md CODE_OF_CONDUCT.md <pub>/
   cp -r .github <pub>/
   cp -r quickstart <pub>/
   cd - && (cd <pub> && git add -A && git commit -m "initial public repo files" && git push origin master)
   ```
4. 首次同步：`make oss-sync OSS_REPO_DIR=<pub>`（构建门过才 commit；只 commit 不 push）。
5. bootstrap 自检（公开仓内）：
   - `/tmp/ossync-bin --verify-only` 绿（同一 policy 复验）
   - `git log --format=%s | grep -E 'enjoye|kylin|jihulab|\\brd1\\b|\\brd2\\b'` → 零命中
   - go build 绿
6. **push 前停下**：把 `git log --oneline` 与自检结果给用户，**push=用户显式确认**。
