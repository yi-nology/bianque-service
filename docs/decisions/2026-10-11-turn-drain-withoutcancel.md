# 轮次排水：WithoutCancel 脱钩 + closer 收刀序

- 日期：2026-10-11（批次二百九十四）
- 状态：已实施
- 对标：deepseek-harness「turn 括号+崩溃=可检测孤儿」的计划内停机面

## 背景

SIGTERM→ekit bootstrap 立即取消根 ctx+逆序关资源——在途轮瞬时被杀。deploy-215.sh
外置排水只保护 rsync 发版一条路；docker stop/k8s 滚动 SIGTERM→10s→SIGKILL 直杀，
正是 sess-1010 事故形态在计划内重启路径的复现（boot reconcile 能兜底，但轮产物丢了）。

## 选项

1. **ekit 加 drain hook**（信号→排水→关资源）：最正统，但要动 ekit 依赖仓+版本节奏。
2. **排水窗口塞进关闭前**（信号处理抢在 bootstrap 前）：Go signal.Notify 广播给所有
   注册者，bootstrap 的 sigCh 同时收到——抢不赢，否。
3. **turn ctx 脱钩+closer 收刀（选定）**：turn ctx 用 context.WithoutCancel 与根 ctx
   取消切断（值保留）；根 ctx 死后 dispatcher 停认领（天然闸），在途轮继续跑；
   turn-drain closer 注册在资源链**最后**（ekit 逆序关停=最先收刀），等 registry
   清空至预算，遗留轮 ErrDrainDeadline 强制取消（收尾走既有「进程停机」分支留启动
   对账——排水超时=体验退化为存量语义，不更坏）。

## 决定

选 3。conf scheduler.drain_timeout（0=缺省 60s，负=关闭=存量语义）；
bootstrap ShutdownTimeout=排水+15s（closer 单任务预算，默认 10s 不够单轮）。

## 理由

选 1 需要跨仓协调（ekit 版本节奏），而 3 是纯本仓改动且语义更强：收刀点在
资源链序里天然保证「轮跑完时 MCP 池/HTTP/DB 全程在供」（工具调用/事件落库/
用户可见收尾不断供），这比 ekit hook 的自由时序更可推导。部署前提=stop grace
≥ 排水+启动对账余量（compose 核对项）。

## 后果与拆除条件

- 双进程重叠部署下 detached 轮会拖长关机（drain 预算封顶）；真出现滚动重叠形态时
  把 drain_timeout 调短或负值关闭。
- 若 ekit 后续原生支持 drain hook，本面可拆（拆除点=detachTurnCtx 与 turn-drain
  closer 两处，收刀语义平移即可）。
