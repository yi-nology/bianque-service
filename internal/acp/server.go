// Package acp — ACP（Agent Client Protocol）入站桥（批次八十一，对标 Octop
// `octop acp`）：把扁鹊的指定专家以 ACP agent 形态暴露给 Zed/OpenCode 等 IDE/终端
// 工具。形态为 stdio JSON-RPC 2.0（换行分帧），桥接层把会话打到运行中的扁鹊服务
// HTTP API（创建会话钉住专家 / 多轮走 input / 轮询终态取定稿报告）——不自起引擎，
// 复用平台全部治理（审批/记忆召回/观测）。
//
// 协议面（ACP v1 子集）：initialize / session/new / session/prompt；其余方法
// （session/load、fs/*）一律 method not found（capabilities 已声明不支持）。
// 流式以单条 agent_message_chunk 通知承载定稿全文（终稿语义，IDE 一次成段）。
package acp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	ekitretry "git.enjoye.top/enjoydream/ekit/pkg/retry"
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

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// Serve 主循环：逐行读 JSON-RPC 请求，逐行写响应/通知。返回 nil 于 EOF。
func Serve(in io.Reader, out io.Writer, opts Options) error {
	s := &bridge{opts: opts, client: &http.Client{Timeout: 15 * time.Second}, sessions: map[string]string{}}
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024) // 长提示（粘贴日志）上限 4MB
	w := bufio.NewWriter(out)
	defer func() { _ = w.Flush() }()
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal(line, &req); err != nil || req.Method == "" {
			// 非 JSON-RPC 行（用户误用/噪声）：跳过不崩——桥进程被 IDE 反复拉起，健壮优先。
			continue
		}
		resp, notify := s.dispatch(&req)
		for _, n := range notify {
			if err := writeLine(w, n); err != nil {
				return err
			}
		}
		if resp != nil {
			if err := writeLine(w, resp); err != nil {
				return err
			}
		}
		if err := w.Flush(); err != nil {
			return err
		}
	}
	return sc.Err()
}

func writeLine(w io.Writer, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = w.Write(append(data, '\n'))
	return err
}

// bridge 会话状态与 API 桥接。
type bridge struct {
	opts     Options
	client   *http.Client
	sessions map[string]string // acp sessionId → 扁鹊 session_id
	nextID   int
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcNotification struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  any    `json:"params"`
}

func (b *bridge) dispatch(req *rpcRequest) (*rpcResponse, []any) {
	switch req.Method {
	case "initialize":
		return &rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{
			"protocolVersion": 1,
			"agentCapabilities": map[string]any{
				"loadSession":        false,
				"promptCapabilities": map[string]bool{},
			},
			"agentCard": map[string]any{
				"name":        "bianque · " + b.opts.Expert,
				"description": "扁鹊智能运维专家（经 ACP 桥）",
			},
			"authMethods": nil,
		}}, nil
	case "session/new":
		b.nextID++
		id := fmt.Sprintf("acs-%d-%d", time.Now().Unix(), b.nextID)
		b.sessions[id] = "" // 扁鹊会话在首个 prompt 时惰性创建
		return &rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{"sessionId": id}}, nil
	case "session/prompt":
		var p struct {
			SessionID string `json:"sessionId"`
			Prompt    string `json:"prompt"`
		}
		_ = json.Unmarshal(req.Params, &p)
		if p.Prompt == "" {
			return errResp(req.ID, -32602, "prompt 不能为空"), nil
		}
		text, err := b.prompt(p.SessionID, p.Prompt)
		if err != nil {
			return errResp(req.ID, -32603, err.Error()), nil
		}
		notify := []any{rpcNotification{JSONRPC: "2.0", Method: "session/update", Params: map[string]any{
			"sessionId": p.SessionID,
			"update": map[string]any{
				"sessionUpdate": "agent_message_chunk",
				"content":       map[string]any{"type": "text", "text": text},
			},
		}}}
		return &rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{"stopReason": "end_of_turn"}}, notify
	default:
		return errResp(req.ID, -32601, "method not found: "+req.Method), nil
	}
}

func errResp(id json.RawMessage, code int, msg string) *rpcResponse {
	return &rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: msg}}
}

// prompt 一轮问答：首问惰性建会话（钉专家），续问走 input；轮询终态取定稿报告。
func (b *bridge) prompt(acpSID, text string) (string, error) {
	sid := b.sessions[acpSID]
	if sid == "" {
		var err error
		sid, err = b.createSession(text)
		if err != nil {
			return "", fmt.Errorf("创建扁鹊会话失败: %w", err)
		}
		b.sessions[acpSID] = sid
	} else if err := b.injectInput(sid, text); err != nil {
		return "", fmt.Errorf("追问投递失败: %w", err)
	}
	sess, err := b.waitTerminal(sid)
	if err != nil {
		return "", err
	}
	if report, _ := sess["final_report"].(string); strings.TrimSpace(report) != "" {
		return report, nil
	}
	if status, _ := sess["status"].(string); status != "succeeded" {
		return "", fmt.Errorf("会话终态 %s 且无定稿报告", status)
	}
	return "（会话成功但无定稿报告文本）", nil
}

func (b *bridge) createSession(input string) (string, error) {
	body := map[string]any{
		"entry": b.entryOrDefault(), "input": input, "host": b.hostOrDefault(),
		// expert_slug 是 CreateSessionReq 的 json tag（pinned_expert 是服务层字段名，
		// 线格式用之=静默丢弃、钉专家失效回落自动路由——批次二百八十二修）。
		"expert_slug": b.opts.Expert,
	}
	var out struct {
		Data struct {
			SessionID string `json:"session_id"`
		} `json:"data"`
	}
	if err := b.postJSON("/api/v1/sessions", body, &out); err != nil {
		return "", err
	}
	if out.Data.SessionID == "" {
		return "", fmt.Errorf("响应缺 session_id")
	}
	return out.Data.SessionID, nil
}

func (b *bridge) injectInput(sid, text string) error {
	return b.postJSON("/api/v1/sessions/"+sid+"/input", map[string]any{"text": text}, &struct{}{})
}

func (b *bridge) waitTerminal(sid string) (map[string]any, error) {
	// 轮询骨架单源 ekit/pkg/retry.Poll（ekit v0.34.0 起收编）：cond 错误立即透传，
	// 超时统一收敛为业务文案。
	var session map[string]any
	err := ekitretry.Poll(context.TODO(), time.Second, promptTimeout, func() (bool, error) {
		// 详情信封为 {data:{session:{...}}}（SessionDetailView；实弹：按 data.* 直读
		// 状态恒空，轮询到超时——e2e A83 首跑在案）。
		var out struct {
			Data struct {
				Session map[string]any `json:"session"`
			} `json:"data"`
		}
		if err := b.getJSON("/api/v1/sessions/"+sid, &out); err != nil {
			return false, err
		}
		switch st, _ := out.Data.Session["status"].(string); st {
		case "succeeded", "failed", "cancelled", "timed_out":
			session = out.Data.Session
			return true, nil
		}
		return false, nil
	})
	if err != nil {
		if errors.Is(err, ekitretry.ErrTimeout) {
			return nil, fmt.Errorf("等待会话终态超时（%s）", promptTimeout)
		}
		return nil, err
	}
	return session, nil
}

func (b *bridge) entryOrDefault() string {
	if b.opts.Entry != "" {
		return b.opts.Entry
	}
	return "incident"
}

func (b *bridge) hostOrDefault() string {
	if b.opts.Host != "" {
		return b.opts.Host
	}
	return "localhost"
}

func (b *bridge) postJSON(path string, body any, out any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, strings.TrimRight(b.opts.BaseURL, "/")+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	b.auth(req)
	resp, err := b.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		sb, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(sb)))
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func (b *bridge) getJSON(path string, out any) error {
	req, err := http.NewRequest(http.MethodGet, strings.TrimRight(b.opts.BaseURL, "/")+path, nil)
	if err != nil {
		return err
	}
	b.auth(req)
	resp, err := b.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func (b *bridge) auth(req *http.Request) {
	if b.opts.Token != "" {
		req.Header.Set("Authorization", "Bearer "+b.opts.Token)
	}
}
