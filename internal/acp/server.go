// Package acp — ACP（Agent Client Protocol）入站桥（批次八十一，对标 Octop
// `octop acp`）：把扁鹊的指定专家以 ACP agent 形态暴露给 Zed/OpenCode 等 IDE/终端
// 工具。形态为 stdio JSON-RPC 2.0（换行分帧），桥接层把会话打到运行中的扁鹊服务
// HTTP API（创建会话钉住专家 / 多轮走 input / 轮询终态取定稿报告）——不自起引擎，
// 复用平台全部治理（审批/记忆召回/观测）。
//
// 协议面（ACP v1 子集）：initialize / session/new / session/prompt；其余方法
// （session/load、fs/*）一律 method not found（capabilities 已声明不支持）。
// 流式以单条 agent_message_chunk 通知承载定稿全文（终稿语义，IDE 一次成段）。
//
// ⭐ JSON-RPC 成帧/方法路由/prompt content-block 解析/会话惰性创建 = gopkg/acp
// （gopkg#12 下沉自本文件，批次五百七十二收编）。本包只剩**宿主缝**：把上游
// `Host` 三个方法（CreateSession/SendInput/WaitTerminal）打到本机 HTTP API
// ——即原来的 postJSON/getJSON/轮询骨架。
package acp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	ekitretry "github.com/oekit/concurrency/retry"
	gkacp "github.com/yi-nology/gopkg/acp"
)

// Options 桥接配置（CLI -acp-* flags 直译）。
type Options struct {
	BaseURL string // 扁鹊服务基址（如 http://127.0.0.1:8900）
	Token   string // Bearer token（auth-on 部署必填；空=不带）
	Expert  string // 钉住的专家 slug（pinned_expert）
	Entry   string // 会话入口（缺省 incident）
	Host    string // 目标主机（缺省 localhost）
}

// promptTimeout 单轮提示的收敛上限（诊断链可能多环节；ACP 客户端自行设短可取消）。
const promptTimeout = 10 * time.Minute

// maxFrameBytes 单帧读上限（长提示/粘贴日志）。
const maxFrameBytes = gkacp.DefaultMaxFrameBytes

// Serve 主循环（协议内核在上游）：逐行读 JSON-RPC 请求，逐行写响应/通知，EOF 返回 nil。
func Serve(in io.Reader, out io.Writer, opts Options) error {
	return gkacp.Serve(in, out, &httpHost{
		opts:   opts,
		client: &http.Client{Timeout: 15 * time.Second},
	}, gkacp.Options{
		AgentName:        "bianque · " + opts.Expert,
		AgentDescription: "扁鹊智能运维专家（经 ACP 桥）",
		MaxFrameBytes:    maxFrameBytes,
	})
}

// httpHost 宿主缝：把上游 Host 三个方法打成本机 HTTP API 调用。
type httpHost struct {
	opts   Options
	client *http.Client
}

// CreateSession 首问建会话（钉专家）：expert_slug 是 CreateSessionReq 的 json tag
// （pinned_expert 是服务层字段名，线格式用之=静默丢弃、钉专家失效回落自动路由
// ——批次二百八十二修）。
func (h *httpHost) CreateSession(ctx context.Context, req gkacp.SessionRequest) (string, error) {
	body := map[string]any{
		"entry": h.entryOrDefault(), "input": req.Input, "host": h.hostOrDefault(),
		"expert_slug": h.opts.Expert,
	}
	var out struct {
		Data struct {
			SessionID string `json:"session_id"`
		} `json:"data"`
	}
	if err := h.postJSON(ctx, "/api/v1/sessions", body, &out); err != nil {
		return "", err
	}
	if out.Data.SessionID == "" {
		return "", ekiterrors.New("响应缺 session_id")
	}
	return out.Data.SessionID, nil
}

// SendInput 追问投递（走 /input）。
func (h *httpHost) SendInput(ctx context.Context, sessionID, text string) error {
	return h.postJSON(ctx, "/api/v1/sessions/"+sessionID+"/input", map[string]any{"text": text}, nil)
}

// WaitTerminal 轮询终态：详情信封为 {data:{session:{...}}}（SessionDetailView；
// 实弹：按 data.* 直读状态恒空，轮询到超时——e2e A83 首跑在案）。
func (h *httpHost) WaitTerminal(ctx context.Context, sessionID string) (gkacp.SessionResult, error) {
	// 轮询骨架单源 ekit/pkg/retry.Poll：cond 错误立即透传，超时统一收敛为业务文案。
	var res gkacp.SessionResult
	err := ekitretry.Poll(ctx, time.Second, promptTimeout, func() (bool, error) {
		var out struct {
			Data struct {
				Session map[string]any `json:"session"`
			} `json:"data"`
		}
		if err := h.getJSON(ctx, "/api/v1/sessions/"+sessionID, &out); err != nil {
			return false, err
		}
		status, _ := out.Data.Session["status"].(string)
		switch status {
		case "succeeded", "failed", "cancelled", "timed_out":
			report, _ := out.Data.Session["final_report"].(string)
			res = gkacp.SessionResult{
				Succeeded:   status == "succeeded",
				Status:      status,
				FinalReport: report,
			}
			return true, nil
		}
		return false, nil
	})
	if err != nil {
		if errors.Is(err, ekitretry.ErrTimeout) {
			return gkacp.SessionResult{}, ekiterrors.Newf("等待会话终态超时（%s）", promptTimeout)
		}
		return gkacp.SessionResult{}, err
	}
	return res, nil
}

func (h *httpHost) entryOrDefault() string {
	if h.opts.Entry != "" {
		return h.opts.Entry
	}
	return "incident"
}

func (h *httpHost) hostOrDefault() string {
	if h.opts.Host != "" {
		return h.opts.Host
	}
	return "localhost"
}

func (h *httpHost) postJSON(ctx context.Context, path string, body any, out any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(h.opts.BaseURL, "/")+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	h.auth(req)
	resp, err := h.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		sb, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return ekiterrors.Newf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(sb)))
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func (h *httpHost) getJSON(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(h.opts.BaseURL, "/")+path, nil)
	if err != nil {
		return err
	}
	h.auth(req)
	resp, err := h.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, resp.Body)
		return ekiterrors.Newf("HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func (h *httpHost) auth(req *http.Request) {
	if h.opts.Token != "" {
		req.Header.Set("Authorization", "Bearer "+h.opts.Token)
	}
}
