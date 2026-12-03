// asset.thrift — 一句话创建资产域契约（批次四百六十三）：自然语言草稿 + 包创建
// （拆分自 bianque.thrift；包名=文件名，见 bianque.thrift 头注）。
//
// 设计要点：草稿与落盘**分离**——draft 口只产草稿（不落盘、不入库），落盘走各类型
// 自己的创建接口（skills/experts/packs/chains）。这样"生成"与"落地"两件事各有
// 独立的权限面与审计面，中间那道人工确认不会被绕过。

struct AssetNlDraftReq {
    1: string text (api.json="text") // 用户那句自然语言（≤1000 字）
    2: string type (api.json="type") // skill|expert|pack|chain
    3: string pack (api.json="pack") // 归属包（skill/expert 可选；缺省由模型按名册选）
}

struct AssetNlDraftView {
    1: bool ok (api.json="ok")
    2: string type (api.json="type")          // skill|expert|pack|chain
    3: string name (api.json="name")          // slug / 包名（chain 为工作流 slug）
    4: string pack (api.json="pack")          // 归属包
    5: string content (api.json="content")    // skill=SKILL.md；expert=agent.yaml；pack=pack.yaml
    6: string prompt (api.json="prompt")      // expert=prompt.md（其余类型空）
    7: string spec_yaml (api.json="spec_yaml") // chain=v3 spec YAML（其余类型空）
    8: list<string> issues (api.json="issues") // 校验问题清单（空=通过）
    9: string message (api.json="message")      // 人读提示（ok=false 时说明怎么办）
}

struct CreatePackReq {
    1: string name (api.json="name")      // 包名（kebab-case，与目录同名）
    2: string content (api.json="content") // pack.yaml 全文（name 以入参为准）
}

struct CreatePackView {
    1: string name (api.json="name")
    2: string path (api.json="path") // 相对 experts 根的落盘路径
}
