package model

// 表面不变量（批次五百一十一）：包内 52 个持久化类型与它们认领的表名必须**单源对齐**，
// 且都在 repo.Migrate 的 AutoMigrate 清单内。
//
// 为什么需要这层判据：表的注册面此前散在三处——
//
//  1. 各类型上的 `func (X) TableName() string`（决定 SQL 表名）；
//  2. `internal/repo/migrate_models.go` 的 `migrateModels`（决定谁被建表）；
//  3. 各处 repo/service 里的手写表名字面量（WHERE/JOIN）。
//
// 三者之间**没有任何机制**保证同步。后果都是静默的：漏进 migrateAll ⇒ 该表
// 在 SQLite/PG 上从不被建（跑到 INSERT 才报错，测试里因为各自 AutoMigrate 子集
// 齐全而看不见）；两个类型认领同一表名 ⇒ 后建者静默改掉前者的列；前缀写错
// ⇒ 落到非 `bq_` 命名空间，运维/备份脚本按前缀筛表就漏掉它。
//
// 本测试把 1 与 2 钉在一起：
//   - 源码里每个 TableName 方法的接收者类型都必须在 registrations 里（新增类型
//     忘了登记 ⇒ 红，deny by default）；
//   - registrations 里每个元素都有对应的 TableName 方法（删类型留下死名单 ⇒ 红）；
//   - 表名唯一、非空、`bq_` 前缀、无空白；
//   - migrateAll 的模型清单与 registrations **逐元素相等**（漏建表 ⇒ 红）。

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	ekiterrors "github.com/oekit/pkg/errors"
)

// tableRegistration 受管表类型全集。**新增持久化类型必须在此登记**（否则
// TestTableNamesAreRegistered 直接红）——这份名单是三处注册面的对齐锚点。
//
// 顺序按域（与 models.go 的分域清单同序），仅为可读性，判据不依赖顺序。
var registrations = []interface{ TableName() string }{
	// 会话域
	Session{}, CaseStep{}, Approval{},
	// 会话已读游标（批六四八未读标记数据面）
	SessionRead{},
	// 事件域
	Event{},
	// 可插拔平面
	ExpertToggle{}, McpToggle{}, Plugin{},
	// 按用户启停叠加层（批次六百二十六；批次六百三十八补登记——批626 只进了
	// migrateAll 未进本名单，HEAD 的全量 go test 一直红在这里）
	UserAssetToggle{},
	// 凭证域
	Credential{},
	// 自动化域
	Automation{}, AutomationRun{},
	// 告警域
	Alert{}, AlertRoute{}, WebhookSource{}, WebhookEvent{},
	// 诊断链域
	ChainTemplate{}, ChainResume{}, ChainNodeResult{}, ChainArtifactDecl{}, KnowledgeReview{},
	// 身份与配额域
	User{}, Team{}, TeamMember{}, InviteCode{}, QuotaUsage{}, QuotaLease{}, QuotaLedger{}, Setting{},
	// 个人访问密钥（0.14.0：外部脚本 Bearer 凭据）
	AccessToken{},
	// 助手个人偏好（0.20：新会话缺省规则/思考档/策略档）
	UserPref{},
	// RSI 状态迁移留痕（#8 审计时间线）
	RSITransition{},
	// OIDC 跨副本 flow state（批次五百八十二）
	OidcFlow{},
	// 终态事件 Outbox（批五百九十六，kernel reconcile #272）
	FinalizeOutbox{},
	// 审计与运维域
	AccessLog{}, AuditLog{}, SchemaMigration{}, InstanceHeartbeat{},
	// 入口准入域（批次五百二十五）
	AdmissionLog{},
	Mandate{},
	// 副作用队列域（批次五百二十八）
	Effect{},
	// 工具调用账本（批691，kernel invocation.Store 的落点）
	Invocation{},
	// 副作用闸（批694，kernel sideeffect.Store 的落点：Key 级 + 资源级两表）
	EffectAction{}, EffectResource{},
	// 持久会话引擎（批714，kernel checkpoint.StoreCAS + eventbus.Store 的 GORM 落点）
	EngineSnapshot{}, EngineEvent{},
	// 需求域（M1b，bq_requirement；creator 隔离自动罩 + ShapeOwnerOrTeam 读面）
	Requirement{},
	// 项目空间（0.23，bq_project；creator 隔离自动罩 + 团队可见面）
	Project{},
	Runner{},        // M3-A 执行机器登记面（bq_runner）
	ChainRevision{}, // M4-A 链修订历史（bq_chain_revision）
	RSITask{},       // M5-C1 RSI 改进任务（bq_rsi_task）
	// 执行凭据一次性核销（M1d，bq_exec_nonce；机器作用域无 creator 列）
	ExecNonce{},
	// 记忆域
	MemoryAtom{}, MemoryEntity{}, MemoryAlias{}, MemorySubjectPage{},
	// IM 通道域
	ImBinding{}, ImChannel{},
	// 产出物域
	Artifact{}, ArtifactVersion{}, Attachment{}, BrainBaseline{},
	// 评测域
	EvalSet{}, EvalRun{}, EvalCaseResult{},
	// 会话附属（session.go：输入/目标/分享/压缩/待办/授权 + 审批前请求快照）
	SessionInput{}, SessionTarget{}, SessionShare{}, SessionCompact{}, SessionTodo{}, SessionGrant{},
	RequestSnapshot{},
	// 外部来源接入域
	TicketSource{}, TicketLink{}, Feedback{},
}

// typeName 反射出的类型名（去掉包限定）——与 AST 接收者名同一口径。
func typeName(v any) string {
	full := strings.TrimPrefix(fmt.Sprintf("%T", v), "*")
	return strings.TrimPrefix(full, "model.")
}

// tableNameMethods 解析本包源码，取每个 TableName 方法的接收者类型名与表名。
//
// 用 AST 而不是反射：反射只能看到**已登记**的类型，看不到「源码里有、名单里没有」
// 的新类型——而那正是要拦的漂移方向。
func tableNameMethods(t *testing.T) map[string]string {
	t.Helper()
	fset := token.NewFileSet()
	// 逐文件解析而不是 parser.ParseDir：后者自 Go 1.25 起弃用（不看 build tag），
	// 且本判据只需要「本目录下的非测试 .go 文件」这一层，用 ReadDir 更直白。
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("列本包源码目录失败: %v", err)
	}
	out := map[string]string{}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("解析 %s 失败: %v", name, err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Name.Name != "TableName" || fn.Recv == nil || len(fn.Recv.List) != 1 {
				continue
			}
			recv := receiverName(fn.Recv.List[0].Type)
			if recv == "" {
				continue
			}
			out[recv] = tableNameLiteral(t, fset, fn, recv)
		}
	}
	return out
}

// receiverName 取 `func (X)` / `func (*X)` 的 X。
func receiverName(expr ast.Expr) string {
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = star.X
	}
	if id, ok := expr.(*ast.Ident); ok {
		return id.Name
	}
	return ""
}

// tableNameLiteral 取方法体里那个唯一的字符串字面量。
func tableNameLiteral(t *testing.T, fset *token.FileSet, fn *ast.FuncDecl, recv string) string {
	t.Helper()
	var got string
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if lit, ok := n.(*ast.BasicLit); ok {
			got = strings.Trim(lit.Value, "\"`")
			return false
		}
		return true
	})
	if got == "" {
		t.Fatalf("%s.TableName 方法体里没有字符串字面量（%s）——表名必须是字面量，"+
			"否则表名单源无法静态核对", recv, fset.Position(fn.Pos()))
	}
	return got
}

// TestTableNamesAreRegistered 源码与登记名单双向对齐，并校验命名不变量。
func TestTableNamesAreRegistered(t *testing.T) {
	methods := tableNameMethods(t)

	registered := make([]string, 0, len(registrations))
	for _, v := range registrations {
		name := typeName(v)
		registered = append(registered, name)
		srcTable, ok := methods[name]
		if !ok {
			t.Errorf("%s 已登记但源码里没有 TableName 方法（死名单？类型被删/改名？）", name)
			continue
		}
		// 运行时值与源码字面量互证：两个来源都错才算错，只错一边说明名单/反射
		// 口径漂了（例如方法被改成返回变量、或注册了同名不同包类型）。
		if got := v.TableName(); got != srcTable {
			t.Errorf("%s 运行时表名 %q ≠ 源码字面量 %q", name, got, srcTable)
		}
	}
	sort.Strings(registered)

	declared := make([]string, 0, len(methods))
	for name := range methods {
		declared = append(declared, name)
	}
	sort.Strings(declared)

	if !slices.Equal(registered, declared) {
		missing := difference(declared, registered)
		extra := difference(registered, declared)
		t.Fatalf("持久化类型名单与源码不一致：\n"+
			"  源码有但未登记（新增类型忘了进 registrations）: %v\n"+
			"  已登记但源码没有（死名单）: %v", missing, extra)
	}

	// 表名不变量：非空、bq_ 前缀、无空白、唯一。
	claimed := map[string]string{}
	for _, name := range declared {
		table := methods[name]
		if table == "" {
			t.Errorf("%s 的表名为空", name)
			continue
		}
		if !strings.HasPrefix(table, "bq_") {
			t.Errorf("%s 表名 %q 不以 bq_ 开头（运维/备份脚本按前缀筛表会漏掉它）", name, table)
		}
		if strings.ContainsAny(table, " \t\n") {
			t.Errorf("%s 表名 %q 含空白", name, table)
		}
		if prev, ok := claimed[table]; ok {
			t.Errorf("表名 %q 被 %s 与 %s 同时认领（后建者会静默改掉前者的列）", table, prev, name)
			continue
		}
		claimed[table] = name
	}
	if len(claimed) != len(declared) {
		t.Errorf("表名不唯一：%d 个类型只得到 %d 个不同表名", len(declared), len(claimed))
	}
}

// TestTableNamesAreMigrated AutoMigrate 清单与登记名单逐元素相等。
//
// 漂移方向的代价不对称：**多进 migrateAll** 只是多建一张空表（无害），
// **漏进 migrateAll** 是运行期炸（表不存在）——所以这里要求严格相等，
// 宁可让多发版的人红一次去登记，也不让漏登记静默上线。
func TestTableNamesAreMigrated(t *testing.T) {
	migrated, err := migratedModels(filepath.Join("..", "repo", "migrate_models.go"))
	if err != nil {
		t.Fatalf("%v\n（若 migrateAll 已迁移位置，本测试需同步——判据必须指向真实建表清单，"+
			"不能因为重构而静默失效）", err)
	}

	registered := make([]string, 0, len(registrations))
	for _, v := range registrations {
		registered = append(registered, typeName(v))
	}
	sort.Strings(registered)
	sort.Strings(migrated)

	if !slices.Equal(registered, migrated) {
		t.Fatalf("AutoMigrate 清单与表类型名单不一致：\n"+
			"  未建表（表类型存在但 migrateAll 漏了——运行期会报表不存在）: %v\n"+
			"  migrateAll 有但名单没有: %v",
			difference(registered, migrated), difference(migrated, registered))
	}
}

// migratedModels 从 repo.migrate_models.go 的 migrateModels 里取 `&model.X{}` 的 X 清单。
func migratedModels(path string) ([]string, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		return nil, ekiterrors.Wrapf(err, "解析 %s 失败", path)
	}
	var fn *ast.FuncDecl
	for _, decl := range file.Decls {
		if d, ok := decl.(*ast.FuncDecl); ok && d.Name.Name == "migrateModels" {
			fn = d
			break
		}
	}
	if fn == nil || fn.Body == nil {
		return nil, fmt.Errorf("%s 里没有 migrateModels 函数", path)
	}
	var out []string
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		// `&model.X{}` 的 `&` 是外层 UnaryExpr，CompositeLit.Type 就是
		// `model.X` 这个 SelectorExpr。
		sel, ok := lit.Type.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "model" {
			out = append(out, sel.Sel.Name)
		}
		return true
	})
	if len(out) == 0 {
		return nil, fmt.Errorf("%s 的 migrateModels 里没找到任何 &model.X{} 字面量", path)
	}
	return out, nil
}

// difference a 有而 b 没有的元素（已排序输入保持稳定输出）。
func difference(a, b []string) []string {
	var out []string
	for _, v := range a {
		if !slices.Contains(b, v) {
			out = append(out, v)
		}
	}
	return out
}
