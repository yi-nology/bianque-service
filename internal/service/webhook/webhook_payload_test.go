package webhook

// 入站 webhook 留痕面的脱敏判据（批次三百七十八 · P1-d，台账 §8.32.8）：
//
// 缺口本体：`bq_webhook_event.payload` 存**入站请求体原文快照**，此前**零脱敏**
// （值模式 / 键名面 / PII 三层全无）⇒ 外部系统推来的 `{"password":"x"}` 与手机号
// **明文进库**（窗口 7 天 + `ListEvents` 可查）。
//
// 判据钉住六件事：
//  1. **map 裸值**（`{"password":"x"}`）打码 —— 值模式打不到，靠键名面兜住；
//  2. **凭据打码不依赖 PII 开关** —— PII 关掉时密码仍不得明文（配置无关性）；
//  3. PII 开时手机号按价值面打码（`138****5678`），且 `phone` 键**不被键名面**误伤；
//  4. **先脱敏再截断**（顺序不能反）—— 长明文值在 2000 字节内、整个 body 超出时，
//     快照里仍不得有明文（先截断的旧实现必现明文）；
//  5. 非 JSON body 回落字符串级值模式（坏载荷分支也会留痕）；
//  6. **端到端**：走 `Ingest` 后落库的 payload 不得含明文。

import (
	"context"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/yi-nology/goagent-kernel/pii"
)

// pinPII 固定 PII 全局策略（脱敏形态依赖它：宿主在装配期按配置注入
// `pii.SetEnabled(cfg.PIIValueMaskOn())`，单测不能靠「进程恰好是缺省值」断言形态）。
//
// 判据要能分别验证「凭据打码（无条件）」与「PII 打码（配置相关）」⇒ on 可切换。
func pinPII(t *testing.T, on bool) {
	t.Helper()
	origEnabled, origSurfaces := pii.Enabled(), pii.Surfaces()
	pii.SetEnabled(on)
	pii.SetSurfaces(pii.SurfaceAll)
	if err := pii.SetStrategy(pii.StrategyMask); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pii.SetEnabled(origEnabled)
		pii.SetSurfaces(origSurfaces)
	})
}

func TestPayloadSnapRedactsBareMapValue(t *testing.T) {
	pinPII(t, true)
	snap := payloadSnap([]byte(`{"password":"p@ssw0rd","alert":"disk full"}`))
	if strings.Contains(snap, "p@ssw0rd") {
		t.Fatalf("map 裸值明文入快照: %s", snap)
	}
	if !strings.Contains(snap, "***") {
		t.Fatalf("敏感键应整值打码: %s", snap)
	}
	if !strings.Contains(snap, "disk full") {
		t.Fatalf("非敏感字段不应被误伤: %s", snap)
	}
}

func TestPayloadSnapRedactsCredentialsEvenWhenPIIDisabled(t *testing.T) {
	// **配置无关性**：PII 关掉时凭据仍不得明文（值模式与键名面是无条件的）。
	// 这条是「关掉 PII 也不至于裸奔」的保证。
	pinPII(t, false)
	snap := payloadSnap([]byte(`{"password":"p@ssw0rd","api_key":"ak-1"}`))
	if strings.Contains(snap, "p@ssw0rd") || strings.Contains(snap, "ak-1") {
		t.Fatalf("PII 关闭时凭据仍明文入快照: %s", snap)
	}
}

func TestPayloadSnapRedactsPIIWhenPolicyEnabled(t *testing.T) {
	pinPII(t, true)
	snap := payloadSnap([]byte(`{"phone":"13812345678","alert":"disk full"}`))
	if strings.Contains(snap, "13812345678") {
		t.Fatalf("PII 明文入快照: %s", snap)
	}
	if !strings.Contains(snap, "138****5678") {
		t.Fatalf("应保打码形态: %s", snap)
	}
	// `phone` 不在敏感键名表 ⇒ 键名面不该把它整值打码（否则 PII 层就无从验证）。
	if !strings.Contains(snap, "disk full") {
		t.Fatalf("普通字段不应被误伤: %s", snap)
	}
}

func TestPayloadSnapRedactsBeforeTruncating(t *testing.T) {
	// **顺序判据**（本批的核心）：敏感键的**值是对象** ⇒ 文本级值模式打不到
	// 内层明文（它只认「键名 + 分隔符 + 字符串值」形态）⇒ **只有键名面**能
	// 整值打码。若把顺序倒置（先截断），JSON 变得不完整 ⇒ 键名面失效 ⇒
	// 回落文本级值模式 ⇒ 内层明文原样留在快照里。
	//
	// （对照：字符串值的形态对顺序**不敏感**——探针实测文本级值模式能覆盖
	// `"password":"x"` 这类 JSON 文本形态 ⇒ 用字符串值写这条判据会假绿。）
	pinPII(t, true)
	const secret = "p@ssw0rd-inner"
	body := `{"credential":{"user":"admin","pw":"` + secret + `"},"pad":"` + strings.Repeat("B", 3000) + `"}`
	if len(body) <= 2000 {
		t.Fatalf("夹具前提错：body 应超出快照上限，得 %d", len(body))
	}
	snap := payloadSnap([]byte(body))
	if strings.Contains(snap, secret) {
		t.Fatalf("明文入快照（脱敏发生在截断之后）: %.200s", snap)
	}
	if len(snap) > webhookPayloadCap {
		t.Fatalf("快照应截断到 %d，得 %d", webhookPayloadCap, len(snap))
	}
}

func TestPayloadSnapKeepsCapAndNonSensitiveContent(t *testing.T) {
	pinPII(t, true)
	snap := payloadSnap([]byte(`{"level":"critical","msg":"` + strings.Repeat("x", 5000) + `"}`))
	if len(snap) > webhookPayloadCap {
		t.Fatalf("快照应截断到 %d，得 %d", webhookPayloadCap, len(snap))
	}
	if !strings.Contains(snap, "critical") {
		t.Fatalf("普通字段不应被误伤: %.200s", snap)
	}
}

func TestPayloadSnapRedactsCompositeKeyName(t *testing.T) {
	// 子串口径的**独占形态**：webhook 载荷由**外部系统**决定、键空间不可控 ⇒ 取子串
	// 口径（`user_password` 这类复合名在精确口径下打不到）。
	// 这条断言是「口径选择」的可测证据：若把 webhook 面误改成精确口径，本条会红。
	pinPII(t, false)
	snap := payloadSnap([]byte(`{"user_password":"pw-1","alert":"disk full"}`))
	if strings.Contains(snap, "pw-1") {
		t.Fatalf("复合键名明文入快照（子串口径失效）: %s", snap)
	}
	if !strings.Contains(snap, "disk full") {
		t.Fatalf("非敏感字段不应被误伤: %s", snap)
	}
}

func TestPayloadSnapFallsBackOnNonJSONBody(t *testing.T) {
	// 坏载荷分支**也会留痕**（Ingest 第一行就取快照）⇒ 非 JSON body 同样要脱敏。
	pinPII(t, true)
	snap := payloadSnap([]byte(`not-json body password=s3cretvalue`))
	if strings.Contains(snap, "s3cretvalue") {
		t.Fatalf("非 JSON 体的明文入快照: %s", snap)
	}
}

func TestPayloadSnapHandlesEmptyAndNullBodies(t *testing.T) {
	pinPII(t, true)
	if got := payloadSnap([]byte("")); got != "" {
		t.Fatalf("空 body 应得空快照: %q", got)
	}
	if got := payloadSnap([]byte("null")); got != "null" {
		t.Fatalf("null body 应原样: %q", got)
	}
}

func TestIngestStoresRedactedPayload(t *testing.T) {
	// **端到端**：真正要钉的面是「落库的 payload」——脱敏在快照层生效即够。
	pinPII(t, true)
	svc, db := newWhSvc(t)
	ctx := context.Background()
	mustSource(t, svc, WebhookSourceInput{Name: "redact-src", Entry: "incident", Host: "localhost"})
	secret := whSourceSecret(t, svc, "redact-src")

	body := []byte(`{"password":"p@ssw0rd","phone":"13812345678","alert":"disk full"}`)
	if _, err := svc.Ingest(ctx, "redact-src", "Bearer "+secret, "", "", body); err != nil {
		t.Fatalf("ingest: %v", err)
	}
	var rows []model.WebhookEvent
	if err := db.Find(&rows).Error; err != nil {
		t.Fatalf("查留痕: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("应落 1 条留痕: %d", len(rows))
	}
	got := rows[0].Payload
	if strings.Contains(got, "p@ssw0rd") {
		t.Fatalf("密码明文入库: %s", got)
	}
	if strings.Contains(got, "13812345678") {
		t.Fatalf("手机号明文入库: %s", got)
	}
	if !strings.Contains(got, "disk full") {
		t.Fatalf("普通字段不应被误伤: %s", got)
	}
}
