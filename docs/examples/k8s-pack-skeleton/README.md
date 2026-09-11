# k8s 领域包骨架（完整版规划 Phase F：作者起跑模板）

拷贝本目录到 `experts/` 下（目录名=包名，建议 `k8s`），按注释逐个填充后运行
`make pack-lint` 校验，再在控制台「重载专家包」热生效。零平台代码改动。

## 迭代顺序（Playbook 摘要，详见 PACK_GUIDE §8）

MCP 授予 → 技能方法论 → 专家 agent.yaml → pack.yaml 前提 → reload。
