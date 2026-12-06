// access.thrift — 个人访问密钥（0.14.0，对齐 LoopForge「访问密钥」）：
// 登录用户自助创建/查看/撤销，明文只在创建响应出现一次；外部脚本以
// `Authorization: Bearer bqpat_…` 调平台 API，权限按持有人当前角色解析。

struct AccessTokenView {
    1: i64 id                        (api.json="id")
    2: string name                   (api.json="name")
    3: string prefix                 (api.json="prefix")      // bqpat_ + 6 位（展示用）
    4: string username               (api.json="username")
    5: string expires_at             (api.json="expires_at")
    6: optional string last_used_at  (api.json="last_used_at")
    7: optional string revoked_at    (api.json="revoked_at")
    8: string created_at             (api.json="created_at")
}

struct AccessTokenList {
    1: list<AccessTokenView> items   (api.json="items")
}

struct CreateAccessTokenReq {
    1: string name                   (api.json="name")        // ≤64 字符
    2: optional i32 expires_in_days  (api.json="expires_in_days") // 1–365；缺省 30
}

struct CreateAccessTokenView {
    1: AccessTokenView token         (api.json="token")
    2: string secret                 (api.json="secret")      // 明文，仅本次响应出现
}

struct ListAccessTokensReq {
    1: optional i32 limit            (api.query="limit")      // 缺省 50，上限 200
}

struct RevokeAccessTokenReq {
    1: i64 id                        (api.path="id")
}

struct RevokeAccessTokenView {
    1: bool revoked                  (api.json="revoked")
}
