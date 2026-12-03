// runner.thrift -- 执行机器登记面 wire 契约（M3-A，spec §5.1/§5A.6）。
//
// 机器三态：platform 平台托管 / personal 个人绑定 / project 项目共享。
// 管理面（list/create/update/delete）仅 admin；心跳面（POST /runner/heartbeat）是
// 机器认证通道：Bearer <一次性明文令牌>，服务端只存 sha256，明文仅创建响应出现一次。
// 在线态=服务端按 last_seen_at 派生（90s 心跳超时），不落库。

struct RunnerView {
    1: i64 runner_id                  (api.json="runner_id")
    2: string name                    (api.json="name")
    3: string kind                    (api.json="kind")                 // platform|personal|project
    4: optional string owner          (api.json="owner")                // personal 属主
    5: optional string team_id        (api.json="team_id")              // project 归属团队
    6: bool online                    (api.json="online")               // 服务端派生（心跳超时=离线）
    7: i32 load_running               (api.json="load_running")         // 最近心跳上报的在跑数
    8: i32 concurrency_limit          (api.json="concurrency_limit")    // 0=不设限
    9: bool auto_assign               (api.json="auto_assign")          // 参与自动分配
    10: bool enabled                  (api.json="enabled")
    11: optional string last_seen_at  (api.json="last_seen_at")         // RFC3339；空=从未上线
    12: string created_at             (api.json="created_at")
    13: string updated_at             (api.json="updated_at")
}

struct RunnerList {
    1: list<RunnerView> items (api.json="items")
}

struct CreateRunnerReq {
    1: string name                    (api.json="name")
    2: optional string kind           (api.json="kind")                 // 缺省 platform
    3: optional string owner          (api.json="owner")                // personal 缺省=创建者
    4: optional string team_id        (api.json="team_id")              // project 必填
    5: optional i32 concurrency_limit (api.json="concurrency_limit")
    6: optional bool auto_assign      (api.json="auto_assign")
}

struct CreateRunnerResp {
    1: RunnerView runner              (api.json="runner")
    // 明文令牌仅本响应出现一次；丢失需重建机器。
    2: string token                   (api.json="token")
}

struct UpdateRunnerReq {
    1: i64 runner_id                  (api.path="runner_id")
    2: optional string name           (api.json="name")
    3: optional i32 concurrency_limit (api.json="concurrency_limit")
    4: optional bool auto_assign      (api.json="auto_assign")
    5: optional bool enabled          (api.json="enabled")
}

struct DeleteRunnerReq {
    1: i64 runner_id                  (api.path="runner_id")
}

struct RunnerHeartbeatReq {
    1: optional i32 load_running      (api.json="load_running")
}

struct RunnerHeartbeatResp {
    1: RunnerView runner              (api.json="runner")
}