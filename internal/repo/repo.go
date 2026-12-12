// Package repo GORM 数据访问（双方言共用：SQLite standalone / PostgreSQL cluster，Phase① §6.0）。
//
// 本包按聚合拆文件（同包纯函数，零行为语义）：
//
//	repo_session.go    会话生命周期/输入队列/认领/摘要投影
//	repo_step.go       环节 CRUD 与状态机守卫迁移
//	repo_event.go      事件 append-only 读写与审计流
//	repo_approval.go   审批单 CAS 决策/过期/令牌核销
//	repo_usage.go      总览聚合投影（状态分布/用量/专家分布/趋势行）
//	repo_toggle.go     专家/MCP 插拔启停 upsert
//	repo_automation.go 定时规则与运行记录（锚点 CAS 续约）
//	repo_notify.go     终态通知与身份违规推送的扫描兜底游标
//	repo_chain.go      诊断链模板
//
// 约定：本文件只放跨聚合共用件（404 构造、事件载荷兜底）。
package repo

import (
	"encoding/json"
	"fmt"

	ekiterrors "github.com/oekit/pkg/errors"
	"github.com/oekit/pkg/pagination"
)

// notFoundf 构造 404 业务错误（ekit BizError，handler 层 mw.Fail 直接按 HTTPCode 落 404）。
func notFoundf(format string, args ...any) error {
	return ekiterrors.NewNotFoundError("repo: " + fmt.Sprintf(format, args...))
}

// NotFoundf notFoundf 的导出面：守卫族在「可见性判定=不可见」时需要与 getOr404
// 同形的防枚举 404（会话域入口 WithoutScope 逃生后，判定层从「谓词拦」上移到
// 「守卫判」——合成 notfound 必须与库内同文案同 BizCode，否则前端/契约钉漂移）。
func NotFoundf(format string, args ...any) error { return notFoundf(format, args...) }

// IsNotFound 判断错误是否为「资源不存在」（getOr404 系的 404 业务错误）。
//
// 为什么需要这个谓词（批次五百三十九）：扫描兜底类调用方读一行有两种失败，代价完全相反——
//
//   - 「这行已经不在了」（永久）：重试一万次也一样。而扫描是按 id 升序 + Limit 取窗口的，
//     于是每一条永久坏行都会**每轮**重新占到窗口里的一席；攒够 Limit 条，整条扫描就
//     彻底停摆，真正待处理的行一条也轮不到，且平台零痕迹。
//   - 「这次没读到」（瞬时）：下一轮可能就好了。把这类判成永久 = 直接漏处理一条。
//
// 所以判据必须先分开这两种。走**结构字段**而不是错误文本：本仓错误串会拼进任意内容
// （工具输出片段、模型自由文本），裸文本匹配是已记录的系统性病根。
//
// 判 BizCode 而非 HTTPCode：NewNotFoundError 两者都置 404，但 NewBizError(404, …) 的
// HTTPCode 留 0（由 middleware.StatusMapper 推导）⇒ 判 HTTPCode 会漏掉这一类。
func IsNotFound(err error) bool {
	b, ok := ekiterrors.AsBizError(err)
	return ok && b.BizCode == 404
}

// MustPayload 任意值转 JSON（失败回退为字符串值），事件载荷兜底。
func MustPayload(v any) json.RawMessage {
	if raw, ok := v.(json.RawMessage); ok {
		return raw
	}
	data, err := json.Marshal(v)
	if err != nil {
		data, _ = json.Marshal(map[string]string{"error": fmt.Sprintf("marshal payload: %v", err)})
	}
	return data
}

// ─── 分页钳制单源（spec 2026-09-20-backend-integration-round3 §4）───
// 两种口径是刻意并存不是待统一：回落型用于历史流水（越界视为非法输入给缺省），
// 钳制型是方案审批列表的 idl 契约口径（越界取上限，契约测试按此产用例）。

const (
	pageDefaultLimit = 50
	pageMaxLimit     = 200
)

// limit 归一化单源 = pkg/pagination.Policy（家族库深采第五波）：三种口径与 Policy
// 的超限语义一一对应——
//   - default：非正取缺省、正数原样（**显式 MaxPageSize:-1** 表示不限上限；
//     零值 0 会被 Policy 解释成包级默认 500，行为就变了）；
//   - fallback：非正或越上限回落缺省；
//   - cap：非正取缺省、越上限钳上限。
func clampLimitDefault(limit, def int) int {
	return pagination.Policy{DefaultPageSize: def, MaxPageSize: -1}.NormalizeLimit(limit)
}

func clampLimitFallback(limit, def, maxSize int) int {
	return pagination.Policy{
		DefaultPageSize: def, MaxPageSize: maxSize, OverMax: pagination.OverMaxFallback,
	}.NormalizeLimit(limit)
}

func clampLimitCap(limit, def, maxSize int) int {
	return pagination.Policy{DefaultPageSize: def, MaxPageSize: maxSize}.NormalizeLimit(limit)
}

// ClampLimitFallback 回落型 limit 钳制（审计事件/自动化运行历史）：非正或越上限 → 缺省 50。
func ClampLimitFallback(limit int) int {
	return clampLimitFallback(limit, pageDefaultLimit, pageMaxLimit)
}

// ClampLimitCap 钳制型 limit（方案审批列表，idl 契约口径）：非正 → 缺省 50，越上限钳 200。
func ClampLimitCap(limit int) int { return clampLimitCap(limit, pageDefaultLimit, pageMaxLimit) }

// ClampOffset offset 非负钳制（负值在 SQL 层是错误而非空页）。
func ClampOffset(offset int) int { return max(offset, 0) }
