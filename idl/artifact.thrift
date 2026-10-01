// artifact.thrift — 会话产物面（批次八十六，spec docs/COMPETENCE_UPLIFT_SPEC §5）：
// 版本化交付物（报告导出/脚本/数据件/显式登记的工具产物）。同 (session, kind,
// title) 同产物，重复登记追加版本；内容文本内联（256KB 上限）。下载为体直写例外
//（裸流+Content-Disposition，归属随会话 CanView）。

struct RegisterArtifactReq {
    1: required string session_id  (api.path="session_id")
    2: required string kind        (api.json="kind")        // script|report|data|file
    3: required string title       (api.json="title")
    4: required string content     (api.json="content")     // 文本内联
    5: string mime_type            (api.json="mime_type")   // 空=按种类缺省
    6: string reason               (api.json="reason")      // export|manual|tool|自定义（≤32 字）
}

struct RegisterArtifactView {
    1: string artifact_id          (api.json="artifact_id")
    2: i32 seq                     (api.json="seq")
    3: bool created                (api.json="created")     // true=新建产物头
}

struct ArtifactVersionView {
    1: i32 seq                     (api.json="seq")
    2: string mime_type            (api.json="mime_type")
    3: i32 size                    (api.json="size")
    4: string reason               (api.json="reason")
    5: string created_at           (api.json="created_at")
}

struct ArtifactItemView {
    1: string artifact_id          (api.json="artifact_id")
    2: string kind                 (api.json="kind")
    3: string title                (api.json="title")
    4: i32 latest_seq              (api.json="latest_seq")
    5: string created_by           (api.json="created_by")
    6: string created_at           (api.json="created_at")
    7: list<ArtifactVersionView> versions (api.json="versions")
}

struct ArtifactListView {
    1: list<ArtifactItemView> items (api.json="items")
}

struct ListSessionArtifactsReq {
    1: required string session_id  (api.path="session_id")
}

struct DownloadArtifactReq {
    1: required string artifact_id (api.path="artifact_id")
    2: optional i32 version        (api.query="version")    // 0/缺省=最新
}
