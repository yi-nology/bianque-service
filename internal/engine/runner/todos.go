package runner

// 会话任务清单（批次四十八，对标 ZCode todo：TodoWrite 全量替换 + reminder 注入）：
// 多轮/长链诊断的跨环节计划一致性——LLM 用 todo_plan 维护「已完成/进行中/待办」，
// 每轮请求前把当前清单注入系统提示（ZCode 的 todo_reminder 通道，取每轮注入的简版；
// ZCode 的 10 轮节流在扁鹊不必要——注入是一行前缀，无 token 压力）。
//
// 存储为进程内会话作用域（重启丢失可接受：任务清单是过程中的计划脚手架，跨重启的
// 事实型状态在会话事件流/锚点里）。todo_plan 全量替换语义与 ZCode 一致：每次传
// 完整清单。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

// Todo 单条任务（ZCode TodoWrite 词表：pending|in_progress|done）。
type Todo struct {
	Content string `json:"content"`
	Status  string `json:"status"` // pending|in_progress|done
}

func validTodoStatus(s string) bool {
	return s == "pending" || s == "in_progress" || s == "done"
}

// TodoStore 任务清单存储抽象：水平扩展（批次四十九）下轮次可能被任一副本认领，
// 默认内存实现只在单副本内连续——跨副本场景在 run.go 装配 DB 后端实现。
type TodoStore interface {
	Get(sessionID string) []Todo
	Replace(sessionID string, todos []Todo) []Todo
}

// memTodoCap 进程内清单的会话数上限：条目仅在各会话持续写入，此前无淘汰——长跑进程
// 按历史会话数无界增长。清单是计划脚手架（会话终态后即无消费方），FIFO 驱逐最旧会话
// 不损业务语义。
const memTodoCap = 512

// MemTodoStore 进程内实现（单副本缺省；重启丢失可接受=计划脚手架边界）。
type MemTodoStore struct {
	mu    sync.Mutex
	data  map[string][]Todo
	order []string // 插入序（容量上限的 FIFO 驱逐依据；重复 Replace 不改序）
}

func NewMemTodoStore() *MemTodoStore { return &MemTodoStore{data: map[string][]Todo{}} }

func (s *MemTodoStore) Get(sessionID string) []Todo {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Todo, len(s.data[sessionID]))
	copy(out, s.data[sessionID])
	return out
}

func (s *MemTodoStore) Replace(sessionID string, todos []Todo) []Todo {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data == nil { // 直构零值兼容（tests）
		s.data = map[string][]Todo{}
	}
	if _, exists := s.data[sessionID]; !exists {
		s.order = append(s.order, sessionID)
		if len(s.order) > memTodoCap {
			delete(s.data, s.order[0])
			s.order = s.order[1:]
		}
	}
	out := make([]Todo, len(todos))
	copy(out, todos)
	s.data[sessionID] = out
	return out
}

// Format 清单 → 注入文本（空清单返回空串）。
// 提醒不是无指令快照（2026-10-02 实弹：第二轮模型整轮不调 todo_plan，浮层挂轮 1 旧
// 清单伪装当前进度）——三条时点纪律随注入下达：新任务先重建/做完即标/答复前收口。
func FormatTodos(todos []Todo) string {
	if len(todos) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("【当前任务清单】（会话进度以此为准。纪律：①接到新任务/新诉求先用 todo_plan 重建清单再动手；②做完一项立即标 done，进行中保持恰一项；③输出最终答复前必须把全部项收口为 done——收口动作在答复之前完成）")
	for _, td := range todos {
		mark := "□"
		switch td.Status {
		case "in_progress":
			mark = "▶"
		case "done":
			mark = "☑"
		}
		fmt.Fprintf(&b, "\n%s %s", mark, td.Content)
	}
	return b.String()
}

// todoWriteTool 会话任务清单写入工具（全量替换语义；非变更类——只写进程内计划，
// 不触真机，不受重试守卫约束）。onTodos 非空时在替换成功后回调（执行进程浮层的
// 事件源；nil=静默，存量行为）。
type todoWriteTool struct {
	store     TodoStore
	sessionID string
	onTodos   func([]Todo)
}

func (t *todoWriteTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name: "todo_plan",
		Desc: "维护本会话的诊断计划（全量替换：每次传入完整清单）。时点约束：接到新任务/新诉求先重建整份清单再开始执行；做完一项立即更新状态（pending 待办/in_progress 进行中/done 已完成）；输出最终答复前把所有项更新为 done。",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"todos": {
				Type:     "array",
				Desc:     "完整任务清单数组，元素 {content: string, status: \"pending\"|\"in_progress\"|\"done\"}",
				Required: true,
			},
		}),
	}, nil
}

func (t *todoWriteTool) InvokableRun(ctx context.Context, argsIn string, _ ...tool.Option) (string, error) {
	var parsed struct {
		Todos []Todo `json:"todos"`
	}
	if err := json.Unmarshal([]byte(argsIn), &parsed); err != nil {
		return "", fmt.Errorf("todos 参数须为数组: %w", err)
	}
	for i, td := range parsed.Todos {
		if strings.TrimSpace(td.Content) == "" {
			return "", fmt.Errorf("todos[%d].content 不能为空", i)
		}
		if !validTodoStatus(td.Status) {
			return "", fmt.Errorf("todos[%d].status 非法: %q（pending|in_progress|done）", i, td.Status)
		}
	}
	out := t.store.Replace(t.sessionID, parsed.Todos)
	done := 0
	for _, td := range out {
		if td.Status == "done" {
			done++
		}
	}
	if t.onTodos != nil { // 只在替换生效后通知——校验失败的清单不进事件面
		t.onTodos(out)
	}
	return fmt.Sprintf("任务清单已更新：共 %d 项，已完成 %d", len(out), done), nil
}

// todoReadTool 会话任务清单读取工具。
type todoReadTool struct {
	store     TodoStore
	sessionID string
}

func (t *todoReadTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name: "todo_read",
		Desc: "读取当前会话的任务清单（无需参数）。",
	}, nil
}

func (t *todoReadTool) InvokableRun(ctx context.Context, _ string, _ ...tool.Option) (string, error) {
	if out := FormatTodos(t.store.Get(t.sessionID)); out != "" {
		return out, nil
	}
	return "任务清单为空", nil
}

var (
	_ tool.InvokableTool = (*todoWriteTool)(nil)
	_ tool.InvokableTool = (*todoReadTool)(nil)
)

// todoTools 会话任务清单工具对（写入+读取；sessionID 闭包绑定会话作用域；onTodos
// 为写路径变更回调，可 nil）。
func todoTools(store TodoStore, sessionID string, onTodos func([]Todo)) []tool.BaseTool {
	return []tool.BaseTool{
		&todoWriteTool{store: store, sessionID: sessionID, onTodos: onTodos},
		&todoReadTool{store: store, sessionID: sessionID},
	}
}
