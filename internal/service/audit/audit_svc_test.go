// audit_svc 单测（批次二百六十六）：Record 脱敏落链、nil 接收者 no-op、
// ForwardOnce webhook HMAC 签名/游标推进/失败不推进。
package audit

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/servicetest"
)

func openAuditSvcDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.AuditLog{}, &model.Setting{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestAuditRecordRedactAndChain(t *testing.T) {
	db := openAuditSvcDB(t)
	svc := NewAuditSvc(db, 0, AuditForwardConfig{})
	svc.Record(AuditEntry{Actor: "admin", Action: AuditSettingsGovUpdate,
		ResourceType: "setting", ResourceID: "governance.overrides",
		Detail: map[string]any{"password": "s3cret", "api_key": "ak-1", "ok_field": 1}})
	// 子串口径的**独占形态**（批次三百七十六）：键名迁移到 internal/redact 后，
	// 审计面保留子串匹配（迁移前的正则未加锚点 ⇒ 复合键名也命中）。
	// 这条断言是「迁移零行为变化」的**可测**证据：若把审计面误改成精确口径，
	// 本条会红（"db_password" 不在精确集合里）。
	svc.Record(AuditEntry{Actor: "admin", Action: AuditSettingsGovUpdate,
		ResourceType: "setting", ResourceID: "db.credentials",
		Detail: map[string]any{"db_password": "db-pw", "token_count": 7, "ok_field": 1}})
	svc.Record(AuditEntry{Actor: "boss", Action: AuditApprovalSettle,
		ResourceType: "approval", ResourceID: "ap-1", Detail: map[string]any{"status": "approved"}})

	rows, err := svc.List(context.Background(), repo.AuditLogFilter{})
	if err != nil || len(rows) != 3 {
		t.Fatalf("应落 3 条: %d %v", len(rows), err)
	}
	// 行序：新→旧 ⇒ rows[0]=第 3 条(boss)、rows[1]=第 2 条(db.credentials)、rows[2]=第 1 条(password)
	// logredact 脱敏：敏感键值不得以原文入链（**任何一行**都不得含明文）。
	for i, r := range rows {
		if strings.Contains(string(r.Detail), "s3cret") || strings.Contains(string(r.Detail), "ak-1") {
			t.Fatalf("凭据明文入链(rows[%d]): %s", i, string(r.Detail))
		}
	}
	// 子串口径：复合键名（db_password）必须被整值打码（精确口径打不到 ⇒ 这条钉住口径）
	if strings.Contains(string(rows[1].Detail), "db-pw") {
		t.Fatalf("db_password 明文入链（子串口径失效）: %s", rows[1].Detail)
	}
	// 子串口径也会命中 token_count —— 这是审计面刻意更严的取舍（载荷里无计量字段），
	// 但它必须**显式可见**：把口径改动暴露在用例里，而不是悄悄发生。
	if !strings.Contains(string(rows[1].Detail), "***") {
		t.Fatalf("子串口径应打码 token_count: %s", rows[1].Detail)
	}

	res, err := svc.Verify(context.Background(), 0, true)
	if err != nil || !res.OK || res.Checked != 3 {
		t.Fatalf("链校验应过: %+v %v", res, err)
	}
	if !svc.GenesisAnchored() {
		t.Fatal("retention=0 应含创世锚")
	}
}

// TestAuditRecordPIIMask PII 价值面入链打码（批次二百七十八）：手机号/身份证与
// 键名无关（contact/id_no 均不在敏感键名表），靠价值模式命中；map[string]string
// 嵌套（agentkit RedactValue 结构盲区）一并收口；无关长数字串不误伤。
func TestAuditRecordPIIMask(t *testing.T) {
	db := openAuditSvcDB(t)
	svc := NewAuditSvc(db, 0, AuditForwardConfig{})
	svc.Record(AuditEntry{Actor: "admin", Action: AuditSettingsGovUpdate,
		ResourceType: "setting", ResourceID: "pii-1",
		Detail: map[string]any{
			"contact": "13812345678",
			"id_no":   "11010519491231002X",
			"order":   "123456789012345678",
			"tags":    map[string]string{"owner": "13912345678"},
		}})
	rows, err := svc.List(context.Background(), repo.AuditLogFilter{})
	if err != nil || len(rows) != 1 {
		t.Fatalf("应落 1 条: %d %v", len(rows), err)
	}
	body := string(rows[0].Detail)
	if strings.Contains(body, "13812345678") || strings.Contains(body, "11010519491231002X") ||
		strings.Contains(body, "13912345678") {
		t.Fatalf("PII 明文入链: %s", body)
	}
	// 打码形态：手机 3+4 星+尾 4；身份证 kernel v0.43 起只留前 4 位（尾部两位
	// 也不再保留——上游 #297 归一化批把 maskSpan 的 KindResidentID 从
	// `前4+12星+后2` 收成 `前4+14星`，方向更严，本仓随上游口径）。
	if !strings.Contains(body, "138****5678") || !strings.Contains(body, "1101**************") ||
		!strings.Contains(body, "139****5678") {
		t.Fatalf("应保打码形态: %s", body)
	}
	if !strings.Contains(body, "123456789012345678") {
		t.Fatalf("无关长数字串被误伤: %s", body)
	}
}

func TestAuditNilSafe(t *testing.T) {
	var svc *AuditSvc
	svc.Record(AuditEntry{Action: "x"}) // 不得 panic
	svc.Prune(context.Background(), 30)
	if _, err := svc.List(context.Background(), repo.AuditLogFilter{}); err != nil {
		t.Fatal(err)
	}
	if svc.GenesisAnchored() {
		t.Fatal("nil 接收者不应声明创世锚")
	}
	// 空 Action 不落行（防呆埋点误调）。
	db := openAuditSvcDB(t)
	live := NewAuditSvc(db, 0, AuditForwardConfig{})
	live.Record(AuditEntry{Actor: "a"})
	rows, _ := live.List(context.Background(), repo.AuditLogFilter{})
	if len(rows) != 0 {
		t.Fatalf("空 Action 不应落行: %d", len(rows))
	}
}

func TestAuditForwardWebhookHMACAndCursor(t *testing.T) {
	db := openAuditSvcDB(t)
	const secret = "siem-secret"
	var got [][]byte
	var gotSig []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, b)
		gotSig = append(gotSig, r.Header.Get("X-Bianque-Signature"))
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	svc := NewAuditSvc(db, 0, AuditForwardConfig{WebhookURL: srv.URL, WebhookSecret: secret, BatchSize: 10})
	svc.SkipOutboundGuard = true // httptest 环回地址（notifier 同款测试缝）

	svc.Record(AuditEntry{Actor: "admin", Action: AuditPluginInstall, ResourceType: "plugin", ResourceID: "p1"})
	svc.Record(AuditEntry{Actor: "admin", Action: AuditTeamCreate, ResourceType: "team", ResourceID: "t1"})

	ctx := context.Background()
	cur, err := svc.ForwardOnce(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("应一轮一批: %d", len(got))
	}
	// HMAC 签名可复验。
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(got[0])
	want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if gotSig[0] != want {
		t.Fatalf("签名不匹配: %s != %s", gotSig[0], want)
	}
	var payload struct {
		Events []auditWireEvent `json:"events"`
	}
	if err := json.Unmarshal(got[0], &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Events) != 2 || payload.Events[0].Action != AuditPluginInstall {
		t.Fatalf("批内容不符: %+v", payload.Events)
	}
	if payload.Events[0].Hash == "" || payload.Events[1].PrevHash != payload.Events[0].Hash {
		t.Fatal("外发载荷应携带链哈希（SIEM 侧可对账）")
	}
	if cur != payload.Events[1].ID {
		t.Fatalf("游标应推进到批尾: %d", cur)
	}
	// 游标落库：下一轮零新行不重发。
	if cur2, err := svc.ForwardOnce(ctx); err != nil || cur2 != cur || len(got) != 1 {
		t.Fatalf("无新行不应重发: cur=%d got=%d err=%v", cur2, len(got), err)
	}
	// 游标持久化在 bq_setting（多副本共享语义）。
	v, err := repo.GetSetting(ctx, db, AuditForwardCursorKey)
	if err != nil || v == "" {
		t.Fatalf("游标应落 bq_setting: %q %v", v, err)
	}
}

func TestAuditForwardFailureKeepsCursor(t *testing.T) {
	db := openAuditSvcDB(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	svc := NewAuditSvc(db, 0, AuditForwardConfig{WebhookURL: srv.URL})
	svc.SkipOutboundGuard = true
	svc.Record(AuditEntry{Actor: "admin", Action: AuditTeamDelete, ResourceType: "team", ResourceID: "t1"})

	if _, err := svc.ForwardOnce(context.Background()); err == nil {
		t.Fatal("sink 5xx 应报错")
	}
	v, _ := repo.GetSetting(context.Background(), db, AuditForwardCursorKey)
	if v != "" {
		t.Fatalf("失败不应推进游标: %q", v)
	}
}
