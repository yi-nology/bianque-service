# 金标准基线 2026-09-24（意图驱动创建 + 概念守卫 + SlotProbe 落地后首轮）

- 终态：19/20 succeeded，1 pending-timeout（docker-restart，执行超时非路由错）
- 路由维度：**38/40（95%）**——18 条精确/合理命中（含 4 条 oo-devops 员工路由：
  redis/mysql-dba/kafka/es）、2 条部分分：
  - cert-expiry → fault-diagnosis（hint 安全域证书：可接受，链内含安全专项；改进线=
    证书过期关键词入 security 域词表）
  - capacity-estimation → imports/sre-employee（hint 概念类 P5 降级：SRE 员工对口
    容量规划，答案质量可能更优但偏离降级语义；改进线=「怎么估算/方法论」类构式
    是否入概念守卫待产品拍板）
- 配置注记：本地沙盘 auth.anon_quota 放大至 9999（评测 20 工单会打满缺省 5/天）；
  conf yaml 键为 daily_questions（写 daily 静默无效，实弹踩坑）
- 评测实例：mimo-v2.5-pro（真实 LLM），902 秒全轮
