package bianque

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	knowledge "git.enjoye.top/enjoydream/bianque/biz/model/knowledge"
	kbsvc "git.enjoye.top/enjoydream/bianque/internal/service/knowledge"
	"github.com/cloudwego/hertz/pkg/app"
	"github.com/oagentkit/rag"
	"github.com/oagentkit/rag/milvus"
	"github.com/oagentkit/textx/textutil"
	mw "github.com/oekit/middleware"
	ekiterrors "github.com/oekit/pkg/errors"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/kbgroup"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service/packknowledge"
)

// knowledge 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type knowledgeHandlers struct{}

// kbFaceLabel 装配形态→检索路名（mode_used 回显用）。
func kbFaceLabel(kb rag.KnowledgeService) string {
	switch kb.(type) {
	case *rag.Hybrid:
		return "hybrid"
	case *milvus.Store:
		return "vector"
	case *rag.Local:
		return "keyword"
	default:
		return "custom"
	}
}

// selectKBFace 检索路选择（批三百一十五 R10 对拍面）：mode=hybrid（缺省，装配形态）
// | vector（Milvus 向量面）| keyword（TF-IDF 词料面）——KBMeta 三路同持纯路由选择；
// 请求路不可用=回落实有路，**降级不冒充**（mode_used 回显实际路——对拍数据可信性
// 靠诚实标注）。非法 mode 值报错不猜（对拍面静默错路=数据不可信）。
func selectKBFace(def rag.KnowledgeService, plane *KBMeta, mode string) (rag.KnowledgeService, string, error) {
	m := strings.ToLower(strings.TrimSpace(mode))
	base := def
	label := kbFaceLabel(def)
	if label == "custom" && plane != nil && plane.Backend != "" {
		// 包装层（团队分片/去重）命中 custom 时以装配状态名为准——状态显形字段
		//（local|hybrid|milvus）是运维口径真值，不冒充不虚构。
		label = plane.Backend
	}
	switch m {
	case "", "hybrid":
		return base, label, nil
	case "vector":
		if plane != nil && plane.Milvus != nil {
			return plane.Milvus, "vector", nil
		}
		return base, label, nil // 向量面缺席：回落实有路如实回显
	case "keyword":
		if plane != nil && plane.Local != nil {
			return plane.Local, "keyword", nil
		}
		return base, label, nil
	default:
		return nil, "", fmt.Errorf("非法 mode %q（可选 hybrid|vector|keyword）", mode)
	}
}

func (knowledgeHandlers) SearchKnowledge(ctx context.Context, c *app.RequestContext) {
	var req knowledge.KnowledgeSearchReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	// 分享 token 不配检索知识库（批次一百六十）。
	if blockedShareReader(ctx, c) {
		return
	}
	modeReq := ""
	if req.Mode != nil {
		modeReq = *req.Mode
	}
	kb, modeUsed, ferr := selectKBFace(deps.KB, deps.KBPlane, modeReq)
	if ferr != nil {
		failCoded(ctx, c, ferr)
		return
	}

	resp := knowledge.NewKnowledgeSearchView()
	resp.Enabled = kb != nil
	if mu := modeUsed; mu != "" {
		resp.ModeUsed = &mu
	}
	if !resp.Enabled {
		resp.Hits = []*knowledge.KnowledgeHitView{}
		mw.SuccessResp(c, resp)
		return
	}
	resp.TotalDocs = countKnowledgeDocs(deps.KBDir)
	topK := int(req.TopK)
	if topK <= 0 || topK > 50 {
		topK = 8
	}
	resp.Hits = []*knowledge.KnowledgeHitView{}
	if strings.TrimSpace(req.Q) != "" {
		chunks, rerr := kb.Retrieve(ctx, req.Q, topK, nil)
		if rerr != nil {
			failCoded(ctx, c, rerr)
			return
		}
		// 团队分片（批次二百三十九）：控制台 ctx 无会话身份，检索包装层直通——
		// 本 handler 按操作者收口：admin 全量；非 admin=global∪本队（与工具侧
		// 会话作用域同构）。
		unfiltered := entryViewerOf(c).Admin()
		var mine map[string]bool
		if !unfiltered && deps.Teams != nil {
			mine = map[string]bool{}
			for _, s := range deps.Teams.SlugsOf(ctx, operatorOf(c)) {
				mine[s] = true
			}
		}
		// 包作用域（批 680）：被本人关闭的包，其语料不得出现在控制台检索结果里
		// （工具侧的同一过滤在 packScopeKB 包装层；此处覆盖 vector/hybrid 直选面）。
		// admin 不裁剪（管理面要看全量，与团队分片的 unfiltered 同口径）。
		var packOff map[string]bool
		if !unfiltered && deps.AssetScopes != nil {
			if sc, serr := deps.AssetScopes.Resolve(ctx, operatorOf(c)); serr == nil && sc != nil {
				packOff = sc.Packs
			}
		}
		for _, ch := range chunks {
			// 出处键兼容：Local 填 path（相对 knowledge 根），MilvusStore 填 file——
			// 后端可插拔后两形并存，依次取第一个非空（此前只认 path，milvus 命中出处全空）。
			doc := ch.ID
			for _, k := range []string{"file", "path"} {
				if doc == "" {
					if v, ok := ch.Metadata[k]; ok {
						doc = v
					}
				}
			}
			if knowledgePackBlocked(doc, packOff) {
				continue
			}
			if !unfiltered && kbgroup.TeamSlugOf(doc) != "" && !mine[kbgroup.TeamSlugOf(doc)] {
				continue
			}
			resp.Hits = append(resp.Hits, &knowledge.KnowledgeHitView{
				Doc:     doc,
				Snippet: textutil.TruncEllipsis(strings.TrimSpace(ch.Content), 200),
				Score:   ch.Score,
				Heading: ch.Metadata["heading"],
				Pack:    packOfKnowledgeDoc(doc),
			})
		}
	}
	mw.SuccessResp(c, resp)
}

// countKnowledgeDocs 索引文档计数（.md/.markdown；目录缺失=0）。知识文档量级小，现算即可。
func countKnowledgeDocs(dir string) int64 {
	var n int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		switch strings.ToLower(filepath.Ext(d.Name())) {
		case ".md", ".markdown":
			n++
		}
		return nil
	})
	return n
}

func (knowledgeHandlers) KnowledgeStatus(ctx context.Context, c *app.RequestContext) {
	if blockedShareReader(ctx, c) {
		return
	}
	resp := knowledge.NewKnowledgeStatusView()
	resp.Enabled = deps.KB != nil
	resp.Backend = "disabled"
	if deps.KB != nil {
		resp.Backend = "local" // 旧形态缺省（deps 未透 KBPlane=历史装配）
		if deps.KBPlane != nil && deps.KBPlane.Backend != "" {
			resp.Backend = deps.KBPlane.Backend
		}
	}
	if deps.KBPlane != nil {
		resp.EmbeddingModel = deps.KBPlane.EmbedModel
		resp.EmbeddingDim = int32(deps.KBPlane.EmbedDim)
		resp.FlywheelCap = int32(deps.KBPlane.FlywheelCap)
	}
	resp.Dir = deps.KBDir
	groups := map[string]bool{}
	listing := listKnowledgeDocs(deps.KBDir)
	resp.TotalDocs = int64(len(listing))
	for _, d := range listing {
		switch d.Source {
		case "cases":
			resp.CasesDocs++
			if d.Group != "" {
				groups[d.Group] = true
			}
		case "pack":
			resp.PackDocs++
		default:
			resp.ManualDocs++
		}
	}
	resp.GroupCount = int64(len(groups))
	mw.SuccessResp(c, resp)
}

func (knowledgeHandlers) ListKnowledgeDocs(ctx context.Context, c *app.RequestContext) {
	if blockedShareReader(ctx, c) {
		return
	}
	var req knowledge.KnowledgeDocListReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	listing := listKnowledgeDocs(deps.KBDir)
	if !entryViewerOf(c).Admin() {
		mine := map[string]bool{}
		if deps.Teams != nil {
			for _, s := range deps.Teams.SlugsOf(ctx, operatorOf(c)) {
				mine[s] = true
			}
		}
		visible := make([]*knowledge.KnowledgeDocView, 0, len(listing))
		for _, d := range listing {
			if d.TeamSlug == "" || mine[d.TeamSlug] {
				visible = append(visible, d)
			}
		}
		listing = visible
	}
	listing = filterKnowledgeDocs(listing, req.Filter, req.TeamSlug)
	resp := knowledge.NewKnowledgeDocListView()
	resp.Total = int64(len(listing))
	page, pageSize := int(req.Page), int(req.PageSize)
	if page <= 0 || pageSize <= 0 {
		// 不分页：全量直返（旧调用方语义）。
		resp.Docs = append(resp.Docs, listing...)
		mw.SuccessResp(c, resp)
		return
	}
	resp.Docs = append(resp.Docs, pageKnowledgeDocs(listing, page, pageSize)...)
	mw.SuccessResp(c, resp)
}

// filterKnowledgeDocs 服务端过滤（名称/标题/组键 + 团队档），纯函数。
//
// 为什么放服务端：生产 5998 篇时前端本地过滤要先下载 1.4MB 全量（实测 5.5s）
// ⇒ 文档管理页实际不可用。口径与既有前端本地过滤一致（大小写不敏感）。
//
// teamSlug 非空 ⇒ 只回该团队档的文档（global 档**不含**——调用方要的是「本队资产」）。
func filterKnowledgeDocs(listing []*knowledge.KnowledgeDocView, filter, teamSlug string) []*knowledge.KnowledgeDocView {
	kw := strings.ToLower(strings.TrimSpace(filter))
	ts := strings.TrimSpace(teamSlug)
	if kw == "" && ts == "" {
		return listing
	}
	out := make([]*knowledge.KnowledgeDocView, 0, len(listing))
	for _, d := range listing {
		if ts != "" && d.TeamSlug != ts {
			continue
		}
		if kw != "" &&
			!strings.Contains(strings.ToLower(d.Name), kw) &&
			!strings.Contains(strings.ToLower(d.Title), kw) &&
			!strings.Contains(strings.ToLower(d.Group), kw) {
			continue
		}
		out = append(out, d)
	}
	return out
}

// pageKnowledgeDocs 取当页子集（纯函数；page_size 上限 200，超范围页返回空）。
func pageKnowledgeDocs(listing []*knowledge.KnowledgeDocView, page, pageSize int) []*knowledge.KnowledgeDocView {
	if pageSize > 200 {
		pageSize = 200
	}
	if pageSize <= 0 || page <= 0 {
		return listing
	}
	start := (page - 1) * pageSize
	if start >= len(listing) {
		return nil
	}
	end := start + pageSize
	if end > len(listing) {
		end = len(listing)
	}
	return listing[start:end]
}

func (knowledgeHandlers) GetKnowledgeDoc(ctx context.Context, c *app.RequestContext) {
	if blockedShareReader(ctx, c) {
		return
	}
	var req knowledge.KnowledgeDocQueryReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if slug := kbgroup.TeamSlugOf(req.Path); slug != "" && !entryViewerOf(c).Admin() {
		ok := deps.Teams != nil &&
			(deps.Teams.IsMember(ctx, slug, operatorOf(c)) || deps.Teams.IsOwner(ctx, slug, operatorOf(c)))
		if !ok {
			codedRespOfStatus(c, 403, "无权访问该团队知识文档")
			return
		}
	}
	full, err := safeKnowledgeDocPath(deps.KBDir, req.Path)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	view, err := knowledgeDocContentView(deps.KBDir, req.Path, full)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, view)
}

func (knowledgeHandlers) CreateKnowledgeDoc(ctx context.Context, c *app.RequestContext) {
	if blockedShareReader(ctx, c) {
		return
	}
	if !knowledgeWriteGuard(ctx, c) {
		return
	}
	var req knowledge.KnowledgeDocCreateReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	teamSlug := strings.TrimSpace(req.TeamSlug)
	if teamSlug != "" {
		// slug 形态借 TeamSlugOf 单源自校验（含 "/" 等路径字符会被判非团队档拒掉）。
		if kbgroup.TeamSlugOf("teams/"+teamSlug+"/x.md") != teamSlug {
			codedRespOfStatus(c, 400, "team_slug 非法")
			return
		}
		if deps.Teams == nil {
			codedRespOfStatus(c, 503, "团队域未装配")
			return
		}
		if _, err := deps.Teams.Get(ctx, teamSlug); err != nil {
			codedRespOfStatus(c, 400, "团队不存在: "+teamSlug)
			return
		}
	}
	if !kbTeamWriteAllowed(ctx, c, teamSlug) {
		codedRespOfStatus(c, 403, "无权写该作用域知识文档（全局档 admin 限定；团队档 admin 或本队团队长）")
		return
	}
	name := sanitizeKnowledgeDocName(req.Name)
	if name == "" {
		codedRespOfStatus(c, 400, "文档名非法（禁止路径分隔符）")
		return
	}
	if strings.TrimSpace(req.Content) == "" {
		codedRespOfStatus(c, 400, "内容为空")
		return
	}
	rel := name
	if teamSlug != "" {
		rel = "teams/" + teamSlug + "/" + name
	}
	full := filepath.Join(deps.KBDir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		failCoded(ctx, c, err)
		return
	}
	if _, err := os.Stat(full); err == nil {
		codedRespOfStatus(c, 409, "同名文档已存在: "+rel)
		return
	}
	if err := os.WriteFile(full, []byte(req.Content), 0o644); err != nil {
		failCoded(ctx, c, err)
		return
	}
	indexKnowledgeDoc(rel)
	view, err := knowledgeDocContentView(deps.KBDir, rel, full)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, view)
}

// UpdateKnowledgeDoc 编辑已有文档（LoopForge 知识页对齐）：路径不变、正文全量替换；
// 写盘 → milvus 定点删旧矢量 → 单文件增量重建（IndexFiles 内含词料路重建）/纯 local 全量
// Rescan。权限沿删除面（全局档 admin；团队档 admin 或本队团队长），寻址键安全校验单源。
func (knowledgeHandlers) UpdateKnowledgeDoc(ctx context.Context, c *app.RequestContext) {
	if blockedShareReader(ctx, c) {
		return
	}
	if !knowledgeWriteGuard(ctx, c) {
		return
	}
	var req knowledge.KnowledgeDocUpdateReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if strings.TrimSpace(req.Content) == "" {
		codedRespOfStatus(c, 400, "内容为空")
		return
	}
	if !kbTeamWriteAllowed(ctx, c, kbgroup.TeamSlugOf(req.Path)) {
		codedRespOfStatus(c, 403, "无权编辑该作用域知识文档（全局档 admin 限定；团队档 admin 或本队团队长）")
		return
	}
	full, err := safeKnowledgeDocPath(deps.KBDir, req.Path)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	if err := writeKnowledgeDocFile(full, req.Content); err != nil {
		switch {
		case errors.Is(err, os.ErrNotExist):
			codedRespOfStatus(c, 404, "文档不存在: "+req.Path)
		case errors.Is(err, errKnowledgeDocIsDir):
			codedRespOfStatus(c, 400, "路径不是文档")
		default:
			failCoded(ctx, c, err)
		}
		return
	}
	// 旧矢量先删：IndexFiles 是增量收录，同路径保留旧块会重复召回。
	if deps.KBPlane != nil && deps.KBPlane.Milvus != nil {
		_ = deps.KBPlane.Milvus.DeleteFile(ctx, req.Path)
	}
	indexKnowledgeDoc(req.Path)
	view, err := knowledgeDocContentView(deps.KBDir, req.Path, full)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, view)
}

func (knowledgeHandlers) DeleteKnowledgeDoc(ctx context.Context, c *app.RequestContext) {
	if blockedShareReader(ctx, c) {
		return
	}
	if !knowledgeWriteGuard(ctx, c) {
		return
	}
	var req knowledge.KnowledgeDocDeleteReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if !kbTeamWriteAllowed(ctx, c, kbgroup.TeamSlugOf(req.Path)) {
		codedRespOfStatus(c, 403, "无权删除该作用域知识文档（全局档 admin 限定；团队档 admin 或本队团队长）")
		return
	}
	full, err := safeKnowledgeDocPath(deps.KBDir, req.Path)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	if err := os.Remove(full); err != nil {
		failCoded(ctx, c, err)
		return
	}
	vectorRemoved := false
	if deps.KBPlane != nil && deps.KBPlane.Milvus != nil {
		vectorRemoved = deps.KBPlane.Milvus.DeleteFile(ctx, req.Path) == nil
	}
	if deps.KBPlane != nil && deps.KBPlane.LocalRescan != nil {
		deps.KBPlane.LocalRescan()
	} else if deps.KBPlane != nil && deps.KBPlane.Rescan != nil && deps.KBPlane.Milvus == nil {
		deps.KBPlane.Rescan() // 纯 local 形态：全量重扫=词料路重建（毫秒级）
	}
	mw.SuccessResp(c, &knowledge.KnowledgeDocDeleteView{Path: req.Path, VectorRemoved: vectorRemoved})
}

// knowledgeWriteGuard 文档写面装配守卫：KBPlane 未透（历史装配/测试直构）或 KBDir 空
// 时 503 明示，不静默。
func knowledgeWriteGuard(_ context.Context, c *app.RequestContext) bool {
	if deps.KBDir == "" || deps.KBPlane == nil {
		codedRespOfStatus(c, 503, "知识文档管理面未装配（knowledge.dir 未配置）")
		return false
	}
	return true
}

// sanitizeKnowledgeDocName 文件名消毒：仅取 base、去路径分隔符与空白，缺省补 .md。
// 返回空=非法（穿越/空名）。
func sanitizeKnowledgeDocName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	if name == "." || name == ".." || name == "/" || name == "" {
		return ""
	}
	if !strings.HasSuffix(strings.ToLower(name), ".md") && !strings.HasSuffix(strings.ToLower(name), ".markdown") {
		name += ".md"
	}
	return name
}

// errKnowledgeDocIsDir 编辑面路径指向目录（handler 映射 400；与 404 区分）。
var errKnowledgeDocIsDir = errors.New("knowledge doc path is a directory")

// writeKnowledgeDocFile 编辑写盘单源：存在性/目录检查 + 全量替换。找不到返回
// os.ErrNotExist（handler 映射 404，防枚举语义与其它 by-ID 面一致）。
func writeKnowledgeDocFile(full, content string) error {
	st, err := os.Stat(full)
	if err != nil {
		return err
	}
	if st.IsDir() {
		return errKnowledgeDocIsDir
	}
	return os.WriteFile(full, []byte(content), 0o644)
}

// safeKnowledgeDocPath 寻址键校验单源：slash 相对路径 → KBDir 内绝对路径；拒绝对
// 路径与任何 .. 段（先于 Clean 判——Clean 会把 ../x.md 折叠成根内 x.md，不逃逸但
// 静默换位，删除面拒绝静默换位）与非 markdown 后缀。返回错误带用户可读文案（mw.Fail 直出）。
func safeKnowledgeDocPath(root, rel string) (string, error) {
	rel = strings.TrimSpace(rel)
	if root == "" {
		return "", ekiterrors.NewForbiddenError("知识库未配置")
	}
	if rel == "" {
		return "", ekiterrors.NewBadRequestError("path 为空")
	}
	norm := strings.ReplaceAll(rel, "\\", "/")
	if strings.HasPrefix(norm, "/") {
		return "", ekiterrors.NewForbiddenError("非法路径")
	}
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return "", ekiterrors.NewForbiddenError("非法路径")
		}
	}
	cleaned := path.Clean("/" + norm)
	cleaned = strings.TrimPrefix(cleaned, "/")
	if cleaned == "" {
		return "", ekiterrors.NewForbiddenError("非法路径")
	}
	if ext := strings.ToLower(filepath.Ext(cleaned)); ext != ".md" && ext != ".markdown" {
		return "", ekiterrors.NewBadRequestError("仅支持 markdown 文档（.md/.markdown）")
	}
	full := filepath.Join(root, filepath.FromSlash(cleaned))
	if rootAbs, err := filepath.Abs(root); err == nil {
		if fullAbs, ferr := filepath.Abs(full); ferr == nil && !strings.HasPrefix(fullAbs, rootAbs+string(filepath.Separator)) {
			return "", ekiterrors.NewForbiddenError("非法路径")
		}
	}
	return full, nil
}

// knowledgeDocContentView 文档视图构造（读盘+切块预览；256KB 截断标注；切块每块截 300 字）。
func knowledgeDocContentView(root, rel, full string) (*knowledge.KnowledgeDocContentView, error) {
	data, err := os.ReadFile(full)
	if err != nil {
		// 删除后的旧链接/不存在的文档=404（此前裸 os 错误落 failCoded 兜底 500，
		// 43 实弹抓红：GET /knowledge/doc?path=<已删> 回 internal server error）。
		if errors.Is(err, fs.ErrNotExist) {
			return nil, ekiterrors.NewNotFoundError("知识文档不存在: " + rel)
		}
		return nil, err
	}
	content := string(data)
	if len(data) > 256*1024 {
		content = string(data[:256*1024]) + "\n\n> （文档超 256KB，预览已截断）"
	}
	view := knowledge.NewKnowledgeDocContentView()
	view.Name = path.Base(rel)
	view.Path = rel
	view.Content = content
	for _, ch := range rag.ChunkPreview(content) {
		body := strings.TrimSpace(ch.Content)
		if h := ch.Metadata["heading"]; h != "" {
			body = "【" + h + "】\n" + body
		}
		view.Chunks = append(view.Chunks, textutil.TruncEllipsis(body, 300))
	}
	view.ChunkCount = int32(len(view.Chunks))
	return view, nil
}

// indexKnowledgeDoc 新建后的索引面（milvus 形态=增量单文件+词料路重建；纯 local=全量重扫）。
func indexKnowledgeDoc(rel string) {
	if deps.KBPlane == nil {
		return
	}
	switch {
	case deps.KBPlane.IndexFiles != nil:
		deps.KBPlane.IndexFiles([]string{rel})
	case deps.KBPlane.Rescan != nil:
		deps.KBPlane.Rescan()
	}
}

// kbTeamWriteAllowed 知识文档写面作用域判定（批次二百三十九）：全局档恒 admin；
// 团队档 admin 或本队 owner（IsOwner 含建团者兜底——「团队自己的知识库」管理权
// 下放团队长，成员读写走检索工具与读端点，写面留管理档）。
func kbTeamWriteAllowed(ctx context.Context, c *app.RequestContext, teamSlug string) bool {
	if entryViewerOf(c).Admin() {
		return true
	}
	if teamSlug == "" || deps.Teams == nil {
		return false
	}
	return deps.Teams.IsOwner(ctx, teamSlug, operatorOf(c))
}

// listKnowledgeDocs 文档清单（.md/.markdown，updated_at 降序；目录缺失=空）。来源判据：
// cases/ 前缀=飞轮归档（含 teams/<slug>/cases/ 团队归档），其余=manual。组键单源
// internal/kbgroup（仅案例格式有键）；团队归属派生自 teams/<slug>/ 路径（批次二百三十九）。
func listKnowledgeDocs(dir string) []*knowledge.KnowledgeDocView {
	out := []*knowledge.KnowledgeDocView{}
	// 缓存版：语料扫描（5998 篇 = 5998 次文件读）不该每次请求重做
	// （实测全量 5.5s ⇒ 浏览器渲染直接崩页）。
	for _, d := range kbsvc.ListDocsCached(dir) {
		view := knowledge.NewKnowledgeDocView()
		view.Name = d.Name
		view.Path = d.Path
		view.Source = d.Source
		view.TeamSlug = d.TeamSlug
		view.Group = d.Group
		view.Pack = d.Pack
		view.SizeBytes = d.SizeBytes
		view.UpdatedAt = d.UpdatedAt
		view.Title = d.Title
		out = append(out, view)
	}
	return out
}

func (knowledgeHandlers) KnowledgeInsights(ctx context.Context, c *app.RequestContext) {
	if blockedShareReader(ctx, c) {
		return
	}
	var req knowledge.KnowledgeInsightsReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if deps.DB == nil {
		codedRespOfStatus(c, 503, "检索观测面未装配（数据库未就绪）")
		return
	}
	creator := ""
	if !entryViewerOf(c).Admin() {
		creator = operatorOf(c)
	}
	ins, err := kbsvc.InsightsOf(ctx, deps.DB, kbsvc.InsightsQuery{Days: int(req.Days), Creator: creator})
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	resp := knowledge.NewKnowledgeInsightsView()
	resp.TotalCalls = ins.TotalCalls
	resp.ZeroHitCalls = ins.ZeroHitCalls
	resp.WindowDays = int32(ins.WindowDays)
	resp.Unpaired = ins.Unpaired
	for _, d := range ins.DocHeat {
		resp.DocHeat = append(resp.DocHeat, &knowledge.KnowledgeDocHeatView{
			Doc: d.Doc, Hits: d.Hits, LastAt: d.LastAt,
		})
	}
	for _, z := range ins.ZeroHitQueries {
		resp.ZeroHitQueries = append(resp.ZeroHitQueries, &knowledge.KnowledgeZeroHitView{
			Query: z.Query, Count: z.Count, LastAt: z.LastAt,
		})
	}
	for _, t := range ins.Trend {
		resp.Trend = append(resp.Trend, &knowledge.KnowledgeTrendView{
			Week: t.Week, Calls: t.Calls, ZeroHits: t.ZeroHits,
		})
	}
	mw.SuccessResp(c, resp)
}

func (knowledgeHandlers) KnowledgeGroups(ctx context.Context, c *app.RequestContext) {
	if blockedShareReader(ctx, c) {
		return
	}
	if deps.KBDir == "" {
		codedRespOfStatus(c, 503, "知识库未配置（knowledge.dir 空）")
		return
	}
	cap := 0
	if deps.KBPlane != nil {
		cap = deps.KBPlane.FlywheelCap
	}
	view := kbsvc.GroupsOfCached(deps.KBDir, cap)
	// 非 admin：过滤掉他队案例（组内混队时按文档逐条过滤后重算组）。
	if !entryViewerOf(c).Admin() {
		mine := map[string]bool{}
		if deps.Teams != nil {
			for _, s := range deps.Teams.SlugsOf(ctx, operatorOf(c)) {
				mine[s] = true
			}
		}
		view = filterGroupsByTeam(view, mine)
	}
	resp := knowledge.NewKnowledgeGroupListView()
	resp.Cap = int32(view.Cap)
	resp.TotalGroups = int32(view.TotalGroups)
	resp.TotalCases = int32(view.TotalCases)
	for _, g := range view.Groups {
		gv := &knowledge.KnowledgeGroupView{
			Key: g.Key, Title: g.Title, Cases: int32(g.Cases), Cap: int32(g.Cap),
			Saturated: g.Saturated, Redundant: int32(g.Redundant), LastAt: g.LastAt,
		}
		for _, d := range g.Docs {
			gv.Docs = append(gv.Docs, &knowledge.KnowledgeGroupDocView{
				Path: d.Path, Name: d.Name, Title: d.Title,
				UpdatedAt: d.UpdatedAt, TeamSlug: d.TeamSlug,
			})
		}
		resp.Groups = append(resp.Groups, gv)
	}
	mw.SuccessResp(c, resp)
}

func (knowledgeHandlers) CollapseKnowledgeGroup(ctx context.Context, c *app.RequestContext) {
	if blockedShareReader(ctx, c) {
		return
	}
	if !knowledgeWriteGuard(ctx, c) {
		return
	}
	var req knowledge.KnowledgeGroupCollapseReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	groupKey := strings.TrimSpace(req.GroupKey)
	if groupKey == "" {
		codedRespOfStatus(c, 400, "group_key 为空")
		return
	}
	cap := 0
	if deps.KBPlane != nil {
		cap = deps.KBPlane.FlywheelCap
	}
	view := kbsvc.GroupsOfCached(deps.KBDir, cap)
	var target *kbsvc.Group
	for i := range view.Groups {
		if view.Groups[i].Key == groupKey {
			target = &view.Groups[i]
			break
		}
	}
	if target == nil {
		codedRespOfStatus(c, 404, "知识组不存在: "+groupKey)
		return
	}
	// 权限：组内含他队案例时，整组需 admin（不能只凭本队一条就折叠掉别队的）。
	for _, d := range target.Docs {
		if d.TeamSlug != "" && !kbTeamWriteAllowed(ctx, c, d.TeamSlug) {
			codedRespOfStatus(c, 403, "无权折叠含他队文档的知识组")
			return
		}
	}
	keep := int(req.Keep)
	_, removed := kbsvc.CollapsePlan(*target, keep)
	if len(removed) == 0 {
		mw.SuccessResp(c, &knowledge.KnowledgeGroupCollapseView{
			GroupKey: groupKey, Kept: int32(len(target.Docs)), Removed: 0,
		})
		return
	}
	removedPaths := []string{}
	vectorRemoved := false
	for _, d := range removed {
		full, err := safeKnowledgeDocPath(deps.KBDir, d.Path)
		if err != nil {
			continue // 路径失效（已被并发删除）⇒ 跳过，不阻断整组
		}
		if err := os.Remove(full); err != nil {
			continue
		}
		if deps.KBPlane != nil && deps.KBPlane.Milvus != nil {
			if deps.KBPlane.Milvus.DeleteFile(ctx, d.Path) == nil {
				vectorRemoved = true
			}
		}
		removedPaths = append(removedPaths, d.Path)
	}
	// 词料路重建：批量删完后一次性重扫（逐条重建=毫秒级×N 的浪费）。
	if deps.KBPlane != nil && deps.KBPlane.LocalRescan != nil {
		deps.KBPlane.LocalRescan()
	} else if deps.KBPlane != nil && deps.KBPlane.Rescan != nil && deps.KBPlane.Milvus == nil {
		deps.KBPlane.Rescan()
	}
	// 语料已变 ⇒ 组视图缓存立即失效（不让用户「折叠完立刻看到旧数据」）。
	kbsvc.InvalidateGroups(deps.KBDir)
	mw.SuccessResp(c, &knowledge.KnowledgeGroupCollapseView{
		GroupKey: groupKey, Kept: int32(len(target.Docs) - len(removedPaths)),
		Removed: int32(len(removedPaths)), RemovedPaths: removedPaths,
		VectorRemoved: vectorRemoved,
	})
}

func (knowledgeHandlers) PromoteKnowledgeDoc(ctx context.Context, c *app.RequestContext) {
	if blockedShareReader(ctx, c) {
		return
	}
	if !knowledgeWriteGuard(ctx, c) {
		return
	}
	var req knowledge.KnowledgeDocPromoteReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	// 源案例作用域判定：团队档需 admin 或本队团队长；全局档 admin。
	docs := kbsvc.ListDocs(deps.KBDir)
	var src *kbsvc.DocEntry
	for i := range docs {
		if docs[i].Path == req.Path {
			src = &docs[i]
			break
		}
	}
	if src == nil {
		codedRespOfStatus(c, 404, "源文档不存在: "+req.Path)
		return
	}
	if !kbTeamWriteAllowed(ctx, c, src.TeamSlug) {
		codedRespOfStatus(c, 403, "无权提升该作用域文档（全局档 admin 限定；团队档 admin 或本队团队长）")
		return
	}
	res, err := kbsvc.PromoteCase(deps.KBDir, req.Path, req.Name, req.Content)
	if err != nil {
		codedRespOfStatus(c, 400, err.Error())
		return
	}
	// 新手册进索引（增量；local 形态走全量重扫）。
	indexKnowledgeDoc(res.Path)
	// 可选删除源案例（复用删除通道：向量面定点删除 + 词料路重建）。
	sourceDeleted := false
	if req.DeleteSource {
		full, ferr := safeKnowledgeDocPath(deps.KBDir, req.Path)
		if ferr == nil && os.Remove(full) == nil {
			sourceDeleted = true
			if deps.KBPlane != nil && deps.KBPlane.Milvus != nil {
				deps.KBPlane.Milvus.DeleteFile(ctx, req.Path)
			}
			if deps.KBPlane != nil && deps.KBPlane.LocalRescan != nil {
				deps.KBPlane.LocalRescan()
			}
		}
	}
	// 语料已变（新增手册/删源案例）⇒ 组视图缓存立即失效。
	kbsvc.InvalidateGroups(deps.KBDir)
	mw.SuccessResp(c, &knowledge.KnowledgeDocPromoteView{
		Path: res.Path, Source: res.Source, Bytes: int32(res.Bytes), SourceDeleted: sourceDeleted,
	})
}

// filterGroupsByTeam 按可见团队过滤组（他队案例剔除后重算案例数/可折叠数）。
//
// 为什么不能只按组键过滤：同一组键可能同时含 global 与多队案例（用户输入相同
// 时各队各诊断一次）——组是跨作用域的概念，可见性必须落到**文档**粒度。
func filterGroupsByTeam(view *kbsvc.GroupView, mine map[string]bool) *kbsvc.GroupView {
	out := &kbsvc.GroupView{Groups: []kbsvc.Group{}, Cap: view.Cap, TotalCases: view.TotalCases}
	for _, g := range view.Groups {
		docs := make([]kbsvc.GroupDoc, 0, len(g.Docs))
		for _, d := range g.Docs {
			if d.TeamSlug == "" || mine[d.TeamSlug] {
				docs = append(docs, d)
			}
		}
		if len(docs) == 0 {
			continue
		}
		ng := g
		ng.Docs = docs
		ng.Cases = len(docs)
		ng.Redundant = len(docs) - 1
		if ng.Redundant < 0 {
			ng.Redundant = 0
		}
		ng.Saturated = g.Cap > 0 && ng.Cases >= g.Cap
		out.Groups = append(out.Groups, ng)
	}
	out.TotalGroups = len(out.Groups)
	return out
}

// packOfKnowledgeDoc 包知识来源派生：knowledge/packs/<pack>/... → <pack>。
// 解析单源在 packknowledge（与检索包装层同键，避免两套路径判据漂移）。
func packOfKnowledgeDoc(doc string) string { return packknowledge.PackOfDoc(doc) }

// knowledgePackBlocked 检索命中是否来自「本人已关闭的包」（批 680）。
// 控制台检索面不走轮次 ctx，故由 handler 解析操作者作用域后按此判定过滤。
func knowledgePackBlocked(doc string, disabledPacks map[string]bool) bool {
	if len(disabledPacks) == 0 {
		return false
	}
	pack := packOfKnowledgeDoc(doc)
	return pack != "" && disabledPacks[pack]
}

func (knowledgeHandlers) SubmitKnowledgeReview(ctx context.Context, c *app.RequestContext) {
	if blockedShareReader(ctx, c) {
		return
	}
	if !knowledgeReviewGuard(ctx, c) {
		return
	}
	var req knowledge.KnowledgeReviewSubmitReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	row, _, err := deps.KnowledgeReviews.Submit(ctx, req.DocPath, req.Title, req.Content, operatorOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, knowledgeReviewWire(row))
}

func (knowledgeHandlers) ListKnowledgeReviews(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermKnowledgeManage) {
		return
	}
	if !knowledgeReviewGuard(ctx, c) {
		return
	}
	var req knowledge.KnowledgeReviewListReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	rows, err := deps.KnowledgeReviews.List(ctx, req.Status, int(req.Limit))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	resp := knowledge.NewKnowledgeReviewListView()
	resp.Items = make([]*knowledge.KnowledgeReviewView, 0, len(rows))
	for i := range rows {
		resp.Items = append(resp.Items, knowledgeReviewWire(&rows[i]))
	}
	resp.Total = int32(len(resp.Items))
	mw.SuccessResp(c, resp)
}

func (knowledgeHandlers) GetKnowledgeReview(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermKnowledgeManage) {
		return
	}
	if !knowledgeReviewGuard(ctx, c) {
		return
	}
	var req knowledge.KnowledgeReviewQueryReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if req.ID <= 0 {
		codedRespOfStatus(c, 400, "id 非法")
		return
	}
	row, err := deps.KnowledgeReviews.Get(ctx, uint64(req.ID))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	resp := knowledge.NewKnowledgeReviewDetailView()
	resp.Review = knowledgeReviewWire(row)
	resp.Content = row.Content
	mw.SuccessResp(c, resp)
}

func (knowledgeHandlers) ApproveKnowledgeReview(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermKnowledgeManage) {
		return
	}
	if !knowledgeReviewGuard(ctx, c) {
		return
	}
	var req knowledge.KnowledgeReviewDecisionReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if req.ID <= 0 {
		codedRespOfStatus(c, 400, "id 非法")
		return
	}
	row, err := deps.KnowledgeReviews.Approve(ctx, uint64(req.ID), operatorOf(c), req.Note)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, knowledgeReviewWire(row))
}

func (knowledgeHandlers) RejectKnowledgeReview(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermKnowledgeManage) {
		return
	}
	if !knowledgeReviewGuard(ctx, c) {
		return
	}
	var req knowledge.KnowledgeReviewDecisionReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	if req.ID <= 0 {
		codedRespOfStatus(c, 400, "id 非法")
		return
	}
	row, err := deps.KnowledgeReviews.Reject(ctx, uint64(req.ID), operatorOf(c), req.Note)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, knowledgeReviewWire(row))
}

// knowledgeReviewGuard 审核面装配守卫：ReviewSvc/KBDir 缺省=503 明示（不静默 500）。
func knowledgeReviewGuard(_ context.Context, c *app.RequestContext) bool {
	if deps.KnowledgeReviews == nil || deps.KBDir == "" {
		codedRespOfStatus(c, 503, "知识审核面未装配（knowledge.dir 未配置）")
		return false
	}
	return true
}

// knowledgeReviewWire model → wire（时间戳统一 unix 秒，与知识文档列表同口径）。
func knowledgeReviewWire(row *model.KnowledgeReview) *knowledge.KnowledgeReviewView {
	if row == nil {
		return knowledge.NewKnowledgeReviewView()
	}
	return &knowledge.KnowledgeReviewView{
		ID: int64(row.ID), DocPath: row.DocPath, Title: row.Title, Status: row.Status,
		SubmittedBy: row.SubmittedBy, ReviewedBy: row.ReviewedBy, Note: row.Note,
		CreatedAt: row.CreatedAt.Unix(), UpdatedAt: row.UpdatedAt.Unix(),
	}
}
