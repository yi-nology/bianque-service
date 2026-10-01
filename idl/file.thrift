// file.thrift — 会话附件面（批次八十三，spec docs/COMPETENCE_UPLIFT_SPEC.md §2）：
// 先传后绑——上传落盘落库（未绑定行 24h 清扫），创建/注入请求以 file_ids 绑定。
// 上传走 multipart（binary + api.body），下载是体直写例外（裸流+Content-Disposition，
// 不经 JSON 信封——同 SSE/报告直出先例）。

struct UploadFileReq {
    1: required binary file       (api.body="file")     // multipart 文件字段
    2: string filename            (api.form="filename") // 客户端原始文件名（可空则从 file 取）
}

struct UploadFileView {
    1: string file_id             (api.json="file_id")
    2: string filename            (api.json="filename")
    3: i64 size                   (api.json="size")
    4: string mime_type           (api.json="mime_type")
    5: string kind                (api.json="kind")     // text|image|binary
}

struct DownloadFileReq {
    1: required string file_id    (api.path="file_id")
}
