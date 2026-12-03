// accesslog.thrift — 访问行为日志域契约：admin 查询面
//（spec 2026-09-21-identity-isolation-accesslog；包名=文件名，见 bianque.thrift 头注）。

struct ListAccessLogsReq {
    1: string identity    (api.query="identity")
    2: string ip          (api.query="ip")
    3: string path_prefix (api.query="path_prefix")
    4: i32 limit          (api.query="limit")
    5: i32 offset         (api.query="offset")
    6: string from        (api.query="from")   // RFC3339；空=不限
    7: string to          (api.query="to")     // RFC3339；空=不限
}

struct AccessLogItemView {
    1: i64 id          (api.json="id")
    2: string ts       (api.json="ts")
    3: string ip       (api.json="ip")
    4: string remote_ip (api.json="remote_ip")
    5: string identity (api.json="identity")
    6: string role     (api.json="role")
    7: string method   (api.json="method")
    8: string path     (api.json="path")
    9: string session_id (api.json="session_id")
    10: i32 status     (api.json="status")
    11: i64 latency_ms (api.json="latency_ms")
    12: string user_agent (api.json="user_agent")
}

struct AccessLogListView {
    1: list<AccessLogItemView> items (api.json="items")
}
