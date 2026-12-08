// project.thrift — 项目空间契约（0.23 LoopForge Project 对齐 MVP）：
// 会话归属的项目维度（工作台切换器 + 会话列表切片）。删除项目只解绑会话。

struct ProjectView {
    1: string id          (api.json="id")          // proj-xxxxxxxxxx
    2: string name        (api.json="name")
    3: string description (api.json="description")
    4: string color       (api.json="color")       // #RRGGBB（空=前端缺省色）
    5: string team_id     (api.json="team_id")     // 空=个人项目；非空=团队共享
    6: string creator     (api.json="creator")
    7: string created_at  (api.json="created_at")  // RFC3339
    8: string updated_at  (api.json="updated_at")
}

struct ProjectListView {
    1: list<ProjectView> items (api.json="items")
}

struct CreateProjectReq {
    1: required string name (api.json="name")
    2: string description   (api.json="description")
    3: string color         (api.json="color")
    4: string team_slug     (api.json="team_slug")  // 空=个人项目
}

struct UpdateProjectReq {
    1: required string id (api.path="id")
    2: required string name (api.json="name")
    3: string description   (api.json="description")
    4: string color         (api.json="color")
}

struct DeleteProjectReq {
    1: required string id (api.path="id")
}

struct DeleteProjectView {
    1: string id                 (api.json="id")
    2: i64 unassigned_sessions   (api.json="unassigned_sessions") // 删除时解绑的会话数
}