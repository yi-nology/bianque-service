# witty_log_detection 重构设计（分阶段 Go 化）

日期：2026-09-14。状态：设计定稿，实施分期（Stage 1 待启动）。
Python 真相源：Python 基线仓（同级 `aiops-tools`，`legacypath` 解析）的 `witty_log_detection/`（保留运行与对照）。。

## 0. 现状与结论

witty_log_detection 是异步日志异常检测微服务：MCP 4 工具（create_log_parse_task /
get_task_message / stop_task / get_task_result，uuid 任务制）+ SQLite 任务存储 +
worker 池 + 5 类检测引擎（base / keywords / clustering / embedding / llm）+
OCR/vmcore 辅助解析。**从未被 bianque 引用**，独立 systemd 部署。

可移植性盘点（逐组件）：

| 组件 | Python | Go 化判定 |
|---|---|---|
| 任务编排（task/process/sqlite） | asyncio + sqlite | ✅ goroutine + worker 池 + `modernc.org/sqlite`（纯 Go，保 CGO=0） |
| base/keywords worker | 纯逻辑 | ✅ 直接移植 |
| embedding worker | **HTTP API**（EMBEDDING_API_KEY/END_POINT/MODEL_NAME）+ sqlite 缓存 | ✅ HTTP 客户端 + 缓存表 |
| llm worker | OpenAI 兼容 API | ✅ HTTP 客户端 |
| clustering worker | DBSCAN/KMeans（sklearn）+ FAISS topK | ⚠️ 算法可移植（DBSCAN/KMeans 自实现 ~200 行；topK 用堆）；聚类质量需与 Python 对拍样本比对 |
| jieba 中文分词 | 本地库 | ⚠️ 用 Go 分词替代（如 gojieba 需 cgo——**排除**；采用词典+空格混合分词），聚类前处理保真度打折，标注为既知差异 |
| parser（555 行） | 文本日志 + vmcore(crash 子进程) + OCR 图像 | ✅ 文本路径移植；vmcore/OCR 路径**不移植**（见下） |
| remote（253 行） | paramiko SSH 拉日志 + WITTY_SSH_* env | ✅ **删除**——复用 `sshx`（同一套凭证契约/跳板/known_hosts） |
| OCR（PaddleOCR 本地模型）+ instruct_scan | OpenCV/Paddle | ❌ **不移植**：模型栈无法 Go 化；OCR 任务类型返回明确「unsupported in Go build」错误 |

## 1. 重构决策

1. **新 server = `servers/wittylogs`**，catalog 登记 Name=`witty_log_detection`
   （保持与 Python 版一致的任务契约与配置面），InfoName 同名。
2. **SSH 拉日志统一 sshx**：废除 WITTY_SSH_* 环境变量族，改用 AIOPS_SSH_*/凭证
   staging 契约（与 ask-ops 一致，bianque 凭证平面可直供）。
3. **任务存储**：`modernc.org/sqlite`（纯 Go）；表结构与 Python 版兼容（同 schema
   建表语句），允许同一任务库被两侧进程先后使用（迁移期共存）。
4. **引擎分期**：
   - Stage 1（首期）：base + keywords 引擎 + 任务编排 + 文本 parser + sshx 拉取 +
     4 工具契约；clustering/embedding/llm 任务类型返回
     `{"status":"failed","error":"engine not available in Go build (stage 2)"}`。
   - Stage 2：embedding（HTTP API）+ llm（OpenAI 兼容）+ clustering（自实现
     DBSCAN/KMeans + 堆 topK），对拍样本集与 Python 输出比对。
   - OCR/vmcore：永久留在 Python 版（模型/工具栈），Go 版错误信息指引使用 Python 服务。
5. **对外契约冻结**：4 工具名、参数、任务状态机、JSON 返回形状逐字保留；描述文本
   逐字搬运（tripwire 测试对照 server.py）。

## 2. 验收

- golden：任务创建/查询/停止/结果全链；每引擎至少 1 条 fixture 日志的检测输出。
- 对拍：Stage 1 范围（base/keywords）与 Python 同输入 diff；Stage 2 引擎按样本集比对。
- bianque 侧：catalog 登记后 `manifest witty_log_detection` 与 `selfcheck` 自动生效；
  bianque e2e 不受影响（未配置该 server）。

## 3. 规模估算与排期

Stage 1 ≈ 1.5k 行 Go + 测试（单批次可完成）；Stage 2 ≈ 1k 行（依赖 API 配置与样本集准备）。
