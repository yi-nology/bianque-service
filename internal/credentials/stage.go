package credentials

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	slicex "github.com/oekit/pkg/slicex"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// SkipNote 跳过实例与原因（禁用/缺失/解密失败/引用环）——不阻塞其他实例（降级哲学）。
type SkipNote struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// Staged 一次 Stage 的产物（spec §7）。
type Staged struct {
	Staged  []string   `json:"staged"`  // 成功物化的实例名（含 via 递归展开）
	Skipped []SkipNote `json:"skipped"` // 跳过实例与原因
	Files   []string   `json:"files"`   // 相对 serverDir 的落盘路径
	Env     []string   `json:"env"`     // KEY=VALUE（同名多实例按":"拼接去重——KUBECONFIG 多文件语义）
}

// Stager 引用解析 + staging 物化 + env 注入。装配在 main.go：产物 Env 并入
// agentkitmcp.ServerConfig.Env（含 = 条目按字面注入、白名单不外泄——agentkit v0.8.4 语义）。
type Stager struct {
	reg   *Registry
	store *Store
	root  string // 绝对路径 <data>/run/credentials
	inst  string // cfg.Cluster.InstanceID（空="default"）——双副本共享 data 目录互不践踏
	mu    sync.Mutex
	// loadedRefs server→conf 原始引用（RestageBindings 重放用，保留通配符）
	loadedRefs map[string][]string
	// loadedNames server→显式请求面实例名（运行期反查 staged_servers 提示；递归物化的被引用者不登记）
	loadedNames map[string][]string
}

// NewStager 装配；构造时清扫本实例 staging 根（boot 时子进程未起，安全）。
func NewStager(reg *Registry, store *Store, root, instanceID string) *Stager {
	abs, err := filepath.Abs(root)
	if err != nil {
		abs = root
	}
	if instanceID == "" {
		instanceID = "default"
	}
	st := &Stager{reg: reg, store: store, root: abs, inst: instanceID,
		loadedRefs: map[string][]string{}, loadedNames: map[string][]string{}}
	_ = os.RemoveAll(st.instanceRoot())
	return st
}

func (st *Stager) instanceRoot() string           { return filepath.Join(st.root, st.inst) }
func (st *Stager) serverDir(server string) string { return filepath.Join(st.instanceRoot(), server) }

// Stage 为一个 MCP server 物化凭证：解析 refs（"type:*"/"type:name"）→ via 递归展开 →
// 落盘文件 + 组装 env。缺失/禁用/解密失败属运行数据问题：跳过留痕不报错；
// ref 类型未声明属配置错误：报错（conf fail-fast 的运行时兜底）。
func (st *Stager) Stage(ctx context.Context, server string, refs []string) (*Staged, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(refs) == 0 {
		return &Staged{}, nil
	}
	// 写-后-剪（自挖 bug ③）：不清空目录——resync 期间运行中会话的每次建连都在读 staging，
	// 先删后写会有读到空目录的瞬断窗口。改为原子写全部新文件，成功后剪除本次清单之外的陈旧文件。
	dir := st.serverDir(server)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}

	out := &Staged{}
	keep := map[string]bool{} // 本次落盘绝对路径集（写-后-剪的保留清单）
	res := &stageResolver{st: st, ctx: ctx, rows: map[string]stageEntry{}}
	// 1) refs → 显式请求面（root 实例名）
	roots, err := st.resolveRoots(res, refs, out)
	if err != nil {
		return nil, err
	}
	// 2) via（credential_ref 字段）递归展开：被引用者先物化；链上任一环不可用 → 根整体跳过
	order := st.expandVias(res, roots, out)
	// 3) 按依赖序物化
	if err := st.materialize(res, order, dir, out, keep); err != nil {
		return nil, err
	}
	// 4) env 组装：base 条目按绑定类型恒注入，per-instance 条目随实例追加（详见函数注释）
	st.assembleEnv(res, refs, order, dir, out)
	// 5) 剪除本次清单之外的陈旧文件与残留 .tmp（先文件后空目录；目录根保留）
	pruneStale(dir, keep)

	st.loadedRefs[server] = append([]string(nil), refs...)
	st.loadedNames[server] = append([]string(nil), roots...)
	return out, nil
}

// stageResolver 单次 Stage 内的实例解析缓存：同一实例的 Get 与解密在 resolve/via/物化/
// env 四阶段只做一次——此前每阶段独立取库解密，单次 Stage 每实例最多 3 次 AES-GCM+查询，
// RestageBindings 串行重放全部 server 时线性放大。失败结论同样缓存（同一次 Stage 内
// 重复询问结果一致，skip 留痕不再因阶段而异）。
type stageResolver struct {
	st    *Stager
	ctx   context.Context
	rows  map[string]stageEntry
	list  []model.Credential // store.List 单次缓存（"type:*" 通配展开共享）
	listd bool
}

type stageEntry struct {
	row     *model.Credential
	getErr  error
	fields  map[string]string
	decErr  error
	decDone bool
}

// get 取实例行（仅查询不解密；resolveRoots 的类型/启用判断不需要明文）。
func (r *stageResolver) get(name string) (*model.Credential, error) {
	e, ok := r.rows[name]
	if !ok {
		row, err := r.st.store.Get(r.ctx, name)
		e = stageEntry{row: row, getErr: err}
		r.rows[name] = e
	}
	return e.row, e.getErr
}

// isGlobalScope 是否全局档（缺省空串同义——存量行没有 scope 列值）。
func isGlobalScope(scope string) bool {
	return scope == "" || scope == model.CredentialScopeGlobal
}

// resolveFields 取实例行+解密字段（解密结果缓存）。
func (r *stageResolver) resolveFields(name string) (*model.Credential, map[string]string, error) {
	row, err := r.get(name)
	if err != nil {
		return nil, nil, err
	}
	e := r.rows[name]
	if !e.decDone {
		fields, err := r.st.store.DecryptFields(r.ctx, row)
		e.fields, e.decErr, e.decDone = fields, err, true
		r.rows[name] = e
	}
	if e.decErr != nil {
		return row, nil, e.decErr
	}
	return row, e.fields, nil
}

// listAll 全量实例行（通配 ref 展开共享一次 List）。
func (r *stageResolver) listAll() ([]model.Credential, error) {
	if !r.listd {
		rows, err := r.st.store.List(r.ctx)
		if err != nil {
			return nil, err
		}
		r.list, r.listd = rows, true
	}
	return r.list, nil
}

// resolveRoots 阶段①：refs → 显式请求面（root 实例名）。ref 类型未声明属配置错误报错
// （conf fail-fast 的运行时兜底）；"type:*"/无 name → 该类型全部启用实例；实例不存在/
// 已禁用属运行数据问题：跳过留痕不报错；类型不符属引用书写错误：报错。
func (st *Stager) resolveRoots(res *stageResolver, refs []string, out *Staged) ([]string, error) {
	var roots []string
	for _, ref := range refs {
		typ, name, hasName := strings.Cut(ref, ":")
		if _, ok := st.reg.Get(typ); !ok {
			return nil, fmt.Errorf("凭证引用 %q 类型未声明", ref)
		}
		if !hasName || name == "" || name == "*" {
			rows, err := res.listAll()
			if err != nil {
				return nil, err
			}
			for _, row := range rows {
				// type:* 展开**只取全局档**（2026-10-23 安全评测 P1）：物化进平台级
				// MCP server 的配置是**平台面**（该 server 以平台身份出网），把个人档/
				// 团队档实例展开进来 = 让任意用户的凭证变成平台级出网目标
				// （user 档 datasources 实例的 URL 由平台代打，响应体回灌模型）。
				if row.Type == typ && row.Enabled && isGlobalScope(row.Scope) {
					roots = append(roots, row.Name)
				}
			}
			continue
		}
		row, err := res.get(name)
		if err != nil {
			out.Skipped = append(out.Skipped, SkipNote{Name: name, Reason: "实例不存在"})
			continue
		}
		if row.Type != typ {
			return nil, fmt.Errorf("凭证引用 %q 类型不符（实例实际为 %s）", ref, row.Type)
		}
		if !row.Enabled {
			out.Skipped = append(out.Skipped, SkipNote{Name: name, Reason: "已禁用"})
			continue
		}
		roots = append(roots, name)
	}
	return roots, nil
}

// expandVias 阶段②：via（credential_ref 字段）递归展开，产出按依赖序（被引用者在前）
// 的物化清单；链上任一环不可用 → 根整体跳过（skip 留痕），深度 >3 报错防环。
func (st *Stager) expandVias(res *stageResolver, roots []string, out *Staged) []string {
	expanded := map[string]bool{}
	var order []string
	var expand func(name string, depth int) error
	expand = func(name string, depth int) error {
		if expanded[name] {
			return nil
		}
		if depth > 3 {
			return fmt.Errorf("引用深度超限")
		}
		row, fields, err := res.resolveFields(name)
		if err != nil {
			if row == nil {
				return fmt.Errorf("实例不存在")
			}
			return err
		}
		if !row.Enabled {
			return fmt.Errorf("已禁用")
		}
		t, _ := st.reg.Get(row.Type)
		for _, f := range t.Spec.Fields {
			if f.Kind != "credential_ref" {
				continue
			}
			target := fields[f.Name]
			if target == "" {
				continue
			}
			if err := expand(target, depth+1); err != nil {
				return fmt.Errorf("引用链 %s→%s: %w", name, target, err)
			}
		}
		expanded[name] = true
		order = append(order, name)
		return nil
	}
	for _, r := range roots {
		if err := expand(r, 0); err != nil {
			out.Skipped = append(out.Skipped, SkipNote{Name: r, Reason: err.Error()})
		}
	}
	return order
}

// materialize 阶段③：按依赖序落盘文件（ContentFrom 直取 / renderer 渲染， confined 写）。
// 物化时缺失/解密失败 skip 留痕；renderer 未注册/落盘失败属配置或环境故障：fail-fast。
func (st *Stager) materialize(res *stageResolver, order []string, dir string, out *Staged, keep map[string]bool) error {
	for _, name := range order {
		row, fields, err := res.resolveFields(name)
		if err != nil {
			if row == nil {
				out.Skipped = append(out.Skipped, SkipNote{Name: name, Reason: "物化时缺失"})
			} else {
				out.Skipped = append(out.Skipped, SkipNote{Name: name, Reason: err.Error()})
			}
			continue
		}
		t, _ := st.reg.Get(row.Type)
		for _, fs := range t.Spec.Inject.Files {
			content := ""
			if fs.ContentFrom != "" {
				if SkipByWhen(fs.When, fields) {
					continue
				}
				content = fields[fs.ContentFrom]
			} else {
				rn, ok := builtinRenderers[t.Spec.Inject.Renderer]
				if !ok {
					return fmt.Errorf("类型 %s renderer %q 未注册", row.Type, t.Spec.Inject.Renderer)
				}
				content, err = rn(name, fields, dir)
				if err != nil {
					return fmt.Errorf("实例 %s 渲染失败: %w", name, err)
				}
			}
			rel := Interpolate(fs.Path, name, fields, dir)
			final, err := st.writeConfined(dir, rel, content, fs.Mode)
			if err != nil {
				return fmt.Errorf("实例 %s 落盘失败: %w", name, err)
			}
			out.Files = append(out.Files, rel)
			keep[final] = true
		}
		out.Staged = append(out.Staged, name)
	}
	return nil
}

// assembleEnv 阶段④：base 条目（模板仅含 ${staging_dir}）按绑定类型恒注入（零实例也在——
// agentkit 懒拉起子进程的 env 在首次调用烘焙，resync 只写文件不补 env，自挖 bug ⑦）；
// per-instance 条目（含 ${name}/${field}，如 KUBECONFIG 指向具体实例文件）随实例追加。
// 同名值收集去重后":"拼接（kubeconfig 多文件合并语义）。
func (st *Stager) assembleEnv(res *stageResolver, refs []string, order []string, dir string, out *Staged) {
	boundTypes := map[string]bool{}
	for _, ref := range refs {
		typ, _, _ := strings.Cut(ref, ":")
		boundTypes[typ] = true
	}
	byName := map[string][]string{}
	var envOrder []string
	addEnv := func(name, val string) {
		if !slices.Contains(byName[name], val) {
			byName[name] = append(byName[name], val)
			envOrder = append(envOrder, name)
		}
	}
	typs := make([]string, 0, len(boundTypes))
	for typ := range boundTypes {
		typs = append(typs, typ)
	}
	sort.Strings(typs)
	for _, typ := range typs {
		t, ok := st.reg.Get(typ)
		if !ok {
			continue
		}
		for _, e := range t.Spec.Inject.Env {
			if !perInstanceTemplate(e.Value) {
				addEnv(e.Name, Interpolate(e.Value, "", map[string]string{}, dir))
			}
		}
	}
	for _, name := range order {
		row, fields, err := res.resolveFields(name)
		if err != nil {
			continue
		}
		t, _ := st.reg.Get(row.Type)
		for _, e := range t.Spec.Inject.Env {
			if perInstanceTemplate(e.Value) {
				addEnv(e.Name, Interpolate(e.Value, name, fields, dir))
			}
		}
	}
	for _, n := range slicex.Unique(envOrder) {
		out.Env = append(out.Env, n+"="+strings.Join(byName[n], ":"))
	}
}

// pruneStale 阶段⑤：剪除保留清单之外的陈旧文件与残留 .tmp（先文件后空目录；目录根保留；
// 仅空目录会 Remove 成功）。
func pruneStale(dir string, keep map[string]bool) {
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil || p == dir {
			return nil
		}
		if !d.IsDir() && !keep[p] {
			_ = os.Remove(p)
		}
		return nil
	})
	var dirs []string
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, werr error) error {
		if werr == nil && d.IsDir() && p != dir {
			dirs = append(dirs, p)
		}
		return nil
	})
	sort.Slice(dirs, func(i, j int) bool { return dirs[i] > dirs[j] }) // 深度优先自底向上
	for _, d := range dirs {
		_ = os.Remove(d) // 仅空目录会成功
	}
}

// RestageBindings 重物化全部已绑定 server 的 staging（P2-④ 即时生效通道）：
// ssh 类消费端每次建连重读 staging 目录，重写文件即对运行中进程生效，无需重启；
// env 绑定具体实例路径的（如 KUBECONFIG=file1:file2）新增实例仍需进程重启（resp 返回如实呈现）。
// 返回 快照的绑定表 与 各 server 重物化结果；Stage 失败的 server **不出现在结果中**
// （调用方据此对缺失项告警留痕——旧明文文件仍留磁盘，静默丢弃会让生命周期收敛失守），
// 失败详情由 Stage 内部日志承载。
func (st *Stager) RestageBindings(ctx context.Context) (map[string][]string, map[string]*Staged, map[string]error) {
	st.mu.Lock()
	bindings := make(map[string][]string, len(st.loadedRefs))
	for server, refs := range st.loadedRefs {
		bindings[server] = append([]string(nil), refs...)
	}
	st.mu.Unlock()
	out := make(map[string]*Staged, len(bindings))
	failed := make(map[string]error)
	for server, refs := range bindings {
		staged, err := st.Stage(ctx, server, refs)
		if err != nil {
			failed[server] = err
			continue
		}
		out[server] = staged
	}
	return bindings, out, failed
}

// Cleanup 停机清理（app.AddResource 收尾）。
func (st *Stager) Cleanup() { _ = os.RemoveAll(st.instanceRoot()) }

// StagedServers 反查：哪些运行中 server 装载了该实例（删除提示用；空集非 nil，JSON 序列化为 []）。
func (st *Stager) StagedServers(instance string) []string {
	st.mu.Lock()
	defer st.mu.Unlock()
	out := []string{}
	for server, names := range st.loadedNames {
		for _, n := range names {
			if n == instance {
				out = append(out, server)
				break
			}
		}
	}
	return out
}

// writeConfined 相对路径插值后限界检查（最后防线）+ 原子落盘（tmp+rename）。
// 返回最终绝对路径（写-后-剪的 keep 清单用）。
func (st *Stager) writeConfined(baseDir, rel, content, mode string) (string, error) {
	final := filepath.Join(baseDir, rel)
	if !strings.HasPrefix(final, baseDir+string(filepath.Separator)) {
		return "", fmt.Errorf("路径 %q 逃逸 staging 根", rel)
	}
	if isUnsafePath(rel) {
		return "", fmt.Errorf("路径 %q 非法", rel)
	}
	var perm os.FileMode = 0600
	if mode == "0644" {
		perm = 0644
	}
	if err := os.MkdirAll(filepath.Dir(final), 0700); err != nil {
		return "", err
	}
	tmp := final + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), perm); err != nil {
		return "", err
	}
	return final, os.Rename(tmp, final)
}

// skipByWhen v1 仅支持 "<field> != ”"：字段为空则跳过该文件。
// perInstanceTemplate 注入模板是否引用实例级占位符（${name}/${field}）——
// 仅含 ${staging_dir} 的条目与实例无关（写-后-剪目录恒定），零实例也必须注入：
// agentkit 懒拉起子进程的 env 在首次调用时烘焙，晚补文件的前提是 env 已就位（自挖 bug ⑦）。
func perInstanceTemplate(tpl string) bool {
	return strings.Contains(strings.ReplaceAll(tpl, "${staging_dir}", ""), "${")
}

func SkipByWhen(when string, fields map[string]string) bool {
	if when == "" {
		return false
	}
	parts := strings.SplitN(when, " != ", 2)
	if len(parts) != 2 || parts[1] != "''" {
		return false
	}
	field := strings.TrimPrefix(strings.TrimSpace(parts[0]), "'")
	field = strings.TrimSuffix(field, "'")
	return field != "" && fields[field] == ""
}
