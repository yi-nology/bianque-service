package bianque

// 告警路由更新端点的**绑定契约**（批次五百五十六 E 审查实弹）：
//
// 前端 updateAlertRoute(id, input) 的 body **不带 id**（id 只出现在路径
// /api/v1/alert-routes/:id/update）⇒ 必须证明 hertz 的 BindAndValidate 能用
// `path:"id,required"` tag 把 :id 填进 req.ID。
//
// 若不成立 ⇒ req.ID=0 ⇒ Update(0) 落「路由不存在」404 ⇒ 整个编辑功能静默失效
// （前端只看到一句「更新失败」）。
//
// 为什么值得单钉：同仓同族的 /enabled、/delete 端点 body **带** id
// （setAlertRouteEnabled/deleteAlertRoute 都把 id 塞进 body）⇒ 两种形态并存，
// 只靠读代码容易误判「反正 body 会带 id」。

import (
	"testing"

	"github.com/cloudwego/hertz/pkg/app/server/binding"
	"github.com/cloudwego/hertz/pkg/protocol"
	"github.com/cloudwego/hertz/pkg/route/param"

	alert "git.enjoye.top/enjoydream/bianque/biz/model/alert"
)

// TestAlertRouteUpdateBindsIDFromPathNotBody 路径参数填 id、body 填其余字段。
func TestAlertRouteUpdateBindsIDFromPathNotBody(t *testing.T) {
	body := []byte("{\"name\":\"磁盘告警\",\"severity\":\"warning\",\"source\":\"node_exporter\",\"labels\":\"{\\\"disk\\\":\\\"high\\\"}\",\"chain\":\"ops\",\"team_id\":\"\",\"enabled\":false}")
	req := protocol.NewRequest("POST", "/api/v1/alert-routes/42/update", nil)
	req.Header.SetContentTypeBytes([]byte("application/json"))
	// ⚠️ 必须显式给 Content-Length：hertz 的 preBindBody 以 ContentLength()<=0 为
	// 「无 body」直接跳过 ⇒ 漏设它时 body 字段**静默不绑**（本用例的初版就踩了，
	// 一度误判成「后端收不到 body」的真 bug）。
	req.Header.SetContentLength(len(body))
	req.SetBody(body)
	var got alert.AlertRouteUpdateReq
	if err := binding.BindAndValidate(req, &got, param.Params{{Key: "id", Value: "42"}}); err != nil {
		t.Fatalf("绑定应成功: %v", err)
	}
	if got.ID != 42 {
		t.Fatalf("路径参数 :id 应填进 req.ID（body 不带 id），实得 %d", got.ID)
	}
	if got.Name != "磁盘告警" || got.Severity != "warning" || got.Chain != "ops" {
		t.Fatalf("body 字段应正常绑定: %+v", got)
	}
	if got.Enabled == nil || *got.Enabled {
		t.Fatalf("enabled 应绑定为 false（整对象语义：不能丢）: %+v", got.Enabled)
	}
}
