// activity_wire_test.go —— 活动流（SSE）帧形态的**契约门禁**。
//
// # 这个门禁拦什么
//
// 活动流的帧形态曾散在**三处**、互不校验：
//
//  1. 生产者：internal/repo.ActivityRow（真实吐出的字节由它决定）；
//  2. 前端：web/src/hooks/useOverviewActivity.ts 里**手写**的 wire 类型；
//  3. 契约：IDL 上该端点声明的是 overview.OverviewView——一个**与帧毫无关系**
//     的占位类型（帧是逐条活动记录，不是总览聚合）。
//
// 于是「生产者改字段」这件事没有任何一处会响：前端那份手写类型不跟着改，
// 控制台活动流静默少字段/显空值；而 IDL 上那个占位类型更是让人以为
// 该端点返回总览视图——**一句没人校验的占位谎言**。
//
// 现在：帧形态的声明面收进 IDL（idl/overview.thrift 的 ActivityItemView），
// 前端类型由 IDL 生成（不再手编），本门禁钉住「IDL 声明 == 生产者实际吐出」。
//
// # 为什么驱真实生产者而不是比对结构体
//
// 结构体比对只能证明「两个类型的字段名一样」，证不了「查询真的把这一列取出来了」。
// 本用例走完整链路：**真实迁移建表 → 真实插入 → 真实查询 → 真实序列化**，
// 于是「SELECT 少取一列」这类漂移也会被抓住（那种漂移的表现是
// **键在、值恒空**——比缺键更难发现）。
//
// 变异验证：
//   - 给 repo.ActivityRow 加一个字段（IDL 不改）→ 本用例变红；
//   - 从 ListActivityRecent 的 SELECT 里去掉一列 → 本用例变红；
//   - 改 IDL 里的字段名（不改生产者）→ 本用例变红。
package bianque_test

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/biz/model/overview"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// TestActivityFrameShapeMatchesIDL 活动流帧的**实际 wire 形态**必须与
// IDL 声明（overview.ActivityItemView）逐字段一致：键集相同、值类型相同。
func TestActivityFrameShapeMatchesIDL(t *testing.T) {
	ctx := context.Background()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("开内存库失败: %v", err)
	}
	// :memory: 库随连接生灭——钉单连接，否则换连接就换库（repo 同款纪律）。
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := repo.Migrate(ctx, db); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}

	// 真实插入：一条会话 + 一条属于活动流类型族的事件。
	if err := db.Create(&model.Session{
		SessionID: "sess-wire-1",
		Creator:   "admin",
		Title:     "磁盘写满排查",
		CreatedAt: time.Now(),
	}).Error; err != nil {
		t.Fatalf("插入会话失败: %v", err)
	}
	if err := db.Create(&model.Event{
		SessionID: "sess-wire-1",
		Type:      repo.ActivityTypes[0],
		Level:     "info",
		CreatedAt: time.Now(),
	}).Error; err != nil {
		t.Fatalf("插入事件失败: %v", err)
	}

	rows, err := repo.ListActivityRecent(ctx, db, 10, "")
	if err != nil {
		t.Fatalf("查询活动流失败: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("应取回 1 条活动行，实际 %d 条（生产者的收录类型过滤变了？）", len(rows))
	}

	// 生产者实际吐出的字节。
	raw, err := json.Marshal(rows[0])
	if err != nil {
		t.Fatalf("序列化活动行失败: %v", err)
	}
	produced := shapeOf(t, raw)

	// IDL 声明面（由 make ts-gen / hz update 生成的那一份）。
	declaredRaw, err := json.Marshal(overview.ActivityItemView{})
	if err != nil {
		t.Fatalf("序列化 IDL 声明结构失败: %v", err)
	}
	declared := shapeOf(t, declaredRaw)

	if diff := diffShape(declared, produced); diff != "" {
		t.Fatalf("活动流帧形态与 IDL 声明不一致（生产者改了 / 查询少取列 / IDL 写错）：\n%s\n生产字节: %s", diff, raw)
	}

	// 键集与值类型一致**还不够**：查询少取一列时，键仍在（无 omitempty）、
	// 类型也仍是 string，只是**值恒空**——控制台会显示一行空标题，
	// 且不报任何错。故逐键核对**值**与刚插入的源数据一致。
	var wire map[string]any
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatalf("解析生产字节失败: %v", err)
	}
	want := map[string]any{
		"session_id": "sess-wire-1",
		"type":       repo.ActivityTypes[0],
		"level":      "info",
		"title":      "磁盘写满排查",
		"creator":    "admin",
	}
	for k, wantVal := range want {
		if got, ok := wire[k]; !ok {
			t.Fatalf("帧缺键 %q（生产字节: %s）", k, raw)
		} else if got != wantVal {
			t.Fatalf("帧键 %q 的值不对：期望 %v，实际 %v（生产字节: %s）——"+
				"多半是查询的 SELECT 少取了这列（键在、值恒空的那种漂移）", k, wantVal, got, raw)
		}
	}
	if id, ok := wire["id"].(float64); !ok || id <= 0 {
		t.Fatalf("帧键 id 应为正整数，实际 %v（生产字节: %s）", wire["id"], raw)
	}
	if ca, ok := wire["created_at"].(string); !ok || ca == "" {
		t.Fatalf("帧键 created_at 应为非空时间串，实际 %v（生产字节: %s）", wire["created_at"], raw)
	}
}

// shapeOf 从一段 JSON 对象里抽出「键 → 值类型」的形态表。
//
// 值类型用 JSON 侧的类别（string/number/bool/object/array），
// 而不是 Go 侧的类型——因为 wire 形态由**序列化结果**决定：
// time.Time 序列化成字符串、i64 序列化成数字，两者在 Go 侧不同、在 wire 侧可比。
func shapeOf(t *testing.T, raw []byte) map[string]string {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("解析 JSON 失败: %v（原文 %s）", err, raw)
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		switch v.(type) {
		case string:
			out[k] = "string"
		case float64:
			out[k] = "number"
		case bool:
			out[k] = "bool"
		case map[string]any:
			out[k] = "object"
		case []any:
			out[k] = "array"
		case nil:
			out[k] = "null"
		default:
			out[k] = fmt.Sprintf("%T", v)
		}
	}
	return out
}

// diffShape 比对两张形态表，返回人读差异（无差异返回空串）。
func diffShape(declared, produced map[string]string) string {
	var b []string
	keys := make([]string, 0, len(declared))
	for k := range declared {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		got, ok := produced[k]
		if !ok {
			b = append(b, fmt.Sprintf("  键 %q：IDL 声明有，生产者没吐（查询漏取列 or 结构体没这个字段）", k))
			continue
		}
		if got != declared[k] {
			b = append(b, fmt.Sprintf("  键 %q：IDL 声明 %s，生产者是 %s", k, declared[k], got))
		}
	}
	extra := make([]string, 0)
	for k := range produced {
		if _, ok := declared[k]; !ok {
			extra = append(extra, k)
		}
	}
	sort.Strings(extra)
	for _, k := range extra {
		b = append(b, fmt.Sprintf("  键 %q：生产者多吐了（IDL 声明漏了该字段 → 前端类型缺字段）", k))
	}
	return joinLines(b)
}

func joinLines(lines []string) string {
	out := ""
	for _, l := range lines {
		out += l + "\n"
	}
	return out
}

// 编译期护栏：IDL 声明结构必须真的存在（改了 IDL 结构名 → 立刻红）。
var _ = reflect.TypeOf(overview.ActivityItemView{})
