// team.thrift — 团队域契约（批次九十四，G2b）：admin CRUD + 成员管理；资源 team 侧
// 引用键=slug（改名不改 slug）。团队非空资源仅成员+admin 可见（会话驾驶面同队可共驾，破坏面仍限属主/admin）。
// 全部管理端点 requireAdmin；mine 供登录用户取自身所属（前端资源过滤用）。

struct TeamView {
    1: string slug          (api.json="slug")
    2: string name          (api.json="name")
    3: string created_by    (api.json="created_by")
    4: string created_at    (api.json="created_at")
    5: list<string> members (api.json="members")
    6: list<string> owners  (api.json="owners")   // 团队长（批次一百一十四：owner 角色行 ∪ 建团者）
    7: optional string instruction (api.json="instruction") // 团队人设（批次二百四十三：注入本队会话每个 LLM 环节，会话级覆盖；空=未设置）
    8: list<TeamMemberRowView> member_rows (api.json="member_rows") // 逐人角色行（批次二百四十五角色透出；与 members 平铺同序）
}

// TeamMemberRowView 逐人角色行（批次二百四十五 admin 档：owner|admin|member）。
struct TeamMemberRowView {
    1: string username (api.json="username")
    2: string role     (api.json="role")
}

struct TeamList {
    1: list<TeamView> items (api.json="items")
}

struct CreateTeamReq {
    1: required string slug (api.json="slug")   // ^[a-z0-9][a-z0-9-]{1,31}$（资源引用键，不可改）
    2: string name          (api.json="name")   // 空=slug
}

struct UpdateTeamReq {
    1: required string slug (api.path="slug")
    2: optional string name        (api.json="name")         // 空=保留现名（批次二百四十三起支持人设单独更新）
    3: optional string instruction (api.json="instruction")  // 团队人设（nil=不变更，空串=清除）
}

struct TeamSlugReq {
    1: required string slug (api.path="slug")
}

struct TeamMemberReq {
    1: required string slug     (api.path="slug")
    2: required string username (api.json="username")
    3: optional string role     (api.json="role")  // 入队即定档（批次二百四十九）：member 缺省|admin=团队管理员（提拔守卫走 owner 档）；owner 词表拒（唯一通道=所有权转让）
}

struct MyTeamsView {
    1: list<string> slugs (api.json="slugs")
}

// GetTeam 单团队详情（批次一百一十四：登录成员可查本队——owner 自治视图数据源；
// admin 恒可。团队名册 List 仍 admin 专属）。
struct TeamSlugReq2 {
    1: required string slug (api.path="slug")
}

// ChangeTeamMemberRoleReq 成员角色变更（批次二百四十五角色细化）：admin 档=团队
// 管理员（可管本队成员）；owner 行拒改（所有权走转让通道）。守卫=全局 admin 或本队团队长。
struct ChangeTeamMemberRoleReq {
    1: required string slug     (api.path="slug")
    2: required string username (api.path="username")
    3: required string role     (api.json="role")  // admin|member
}

struct ChangeTeamMemberRoleView {
    1: string username (api.json="username")
    2: string role     (api.json="role")  // 落库后回读值
}

// TransferOwnershipReq 所有权转让（批次一百一十九）：新主人须既有成员。
struct TransferOwnershipReq {
    1: required string slug     (api.path="slug")
    2: required string username (api.json="username")
}
