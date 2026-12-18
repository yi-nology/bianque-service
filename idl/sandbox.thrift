// sandbox.thrift -- 沙箱管理面 wire 契约（LoopForge「沙箱管理」对齐）。
//
// 四端点均 admin-only（PermSandboxManage）：配置来自服务端 conf sandbox 节（只读呈现，
// 禁用态也返回归一缺省）；活跃会话来自进程内 Svc 生命周期登记（runKey=会话幂等键）；
// 自检起一次性会话执行 echo 探针并销毁（不残留）；回收=ReapIdle；销毁=按 runKey。

struct SandboxSessionView {
    1: string run_key         (api.json="run_key")          // 会话幂等键（runKey）
    2: string session_id      (api.json="session_id")       // 后端会话 ID
    3: string created_at      (api.json="created_at")       // RFC3339
    4: string last_used_at    (api.json="last_used_at")     // RFC3339（最近使用刷新 TTL）
    5: i64 idle_seconds       (api.json="idle_seconds")     // 距最近使用的闲置秒数
    6: bool expired           (api.json="expired")          // 闲置超 TTL（下次回收目标）
}

struct SandboxStatusView {
    1: bool enabled                 (api.json="enabled")
    2: string backend               (api.json="backend")               // docker|k8s-job
    3: string image                 (api.json="image")
    4: string work_dir              (api.json="work_dir")
    5: i64 ttl_seconds              (api.json="ttl_seconds")
    6: string docker_endpoint       (api.json="docker_endpoint")
    7: string k8s_namespace         (api.json="k8s_namespace")
    8: string k8s_service_account   (api.json="k8s_service_account")
    9: list<SandboxSessionView> sessions (api.json="sessions")
}

struct SandboxProbeView {
    1: bool ok                  (api.json="ok")
    2: string output            (api.json="output")
    3: i64 latency_ms           (api.json="latency_ms")
    4: string error             (api.json="error")
}

struct SandboxReapView {
    1: i32 reaped               (api.json="reaped")
}

struct DestroySandboxSessionReq {
    1: required string run_key  (api.json="run_key")
}
