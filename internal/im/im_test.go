// IM 通道平面单测：同键串行+连发合并、绑定复用（续问走注入不建新会话）、失效绑定
// 重建、去重、审批挂起一次性提醒、错误回投。
package im

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// fakeSession 假会话面：记录调用、按脚本回放状态。
type fakeSession struct {
	mu            sync.Mutex
	created       []string // 每元素 entry|host|expert|creator|input
	createdFiles  []string // 每元素 sid序|file 名单（WithFiles 路径）
	injected      []string // (sid, text)
	injectedFiles []string
	states        map[string]string
	reports       map[string]string
	missing       map[string]bool // SessionState 报错（绑定失效模拟）
}

func newFakeSession() *fakeSession {
	return &fakeSession{states: map[string]string{}, reports: map[string]string{}, missing: map[string]bool{}}
}

func (f *fakeSession) CreateSession(entry, input, host, expert, creator, teamSlug string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sid := fmt.Sprintf("sess-%d", len(f.created)+1)
	f.created = append(f.created, entry+"|"+host+"|"+expert+"|"+creator+"|"+teamSlug+"|"+input)
	f.states[sid] = "running"
	return sid, nil
}

func (f *fakeSession) CreateSessionWithFiles(entry, input, host, expert, creator, teamSlug string, files []InboundFile) (string, error) {
	f.mu.Lock()
	sid := fmt.Sprintf("sess-%d", len(f.created)+1)
	names := make([]string, 0, len(files))
	for _, fl := range files {
		names = append(names, fl.Name)
	}
	f.created = append(f.created, entry+"|"+host+"|"+expert+"|"+creator+"|"+teamSlug+"|"+input)
	f.createdFiles = append(f.createdFiles, fmt.Sprintf("%d|%s", len(f.created), strings.Join(names, ",")))
	f.states[sid] = "running"
	f.mu.Unlock()
	return sid, nil
}

func (f *fakeSession) InjectInput(sid, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.injected = append(f.injected, sid+"|"+text)
	f.states[sid] = "running"
	return nil
}

func (f *fakeSession) InjectInputWithFiles(sid, text string, files []InboundFile) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	names := make([]string, 0, len(files))
	for _, fl := range files {
		names = append(names, fl.Name)
	}
	f.injected = append(f.injected, sid+"|"+text)
	f.injectedFiles = append(f.injectedFiles, fmt.Sprintf("%d|%s", len(f.injected), strings.Join(names, ",")))
	f.states[sid] = "running"
	return nil
}

func (f *fakeSession) SessionState(sid string) (string, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.missing[sid] {
		return "", "", fmt.Errorf("not found")
	}
	return f.states[sid], f.reports[sid], nil
}

func (f *fakeSession) finish(sid, st, report string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.states[sid] = st
	f.reports[sid] = report
}

// fakeChannel 假通道：入站同步直达 handler；出站文本落盘。
type fakeChannel struct {
	id      string
	handler func(InboundMessage)
	mu      sync.Mutex
	sent    []string
}

func (f *fakeChannel) ID() string   { return f.id }
func (f *fakeChannel) Kind() string { return "fake" }
func (f *fakeChannel) Start(ctx context.Context, handler func(InboundMessage)) error {
	f.handler = handler
	<-ctx.Done()
	return ctx.Err()
}
func (f *fakeChannel) Close() error { return nil }

func (f *fakeChannel) Send(subject, chatType, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, text)
	return nil
}
func (f *fakeChannel) Connected() bool { return true }

func newTestManager(t *testing.T, fs *fakeSession) (*Manager, *fakeChannel) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.ImBinding{}); err != nil {
		t.Fatal(err)
	}
	m := NewManager(db, fs)
	ch := &fakeChannel{id: "fake"}
	m.Register(ch, ChannelDefaults{Entry: "incident", Host: "h1", Expert: "specialists/io-analysis"})
	return m, ch
}

// 直接驱动 process 链（不经 Run/start——单测同步可控）。
func feed(m *Manager, msgs ...InboundMessage) {
	for _, msg := range msgs {
		m.HandleInbound(msg)
	}
}

func TestBindingReuseAndFollowup(t *testing.T) {
	fs := newFakeSession()
	m, ch := newTestManager(t, fs)
	msg := InboundMessage{Channel: "fake", Subject: "u1", ChatType: "p2p", Text: "第一问", MsgID: "m1"}
	go func() { // 异步收敛（HandleInbound 内部串行+轮询）
		time.Sleep(200 * time.Millisecond)
		fs.finish("sess-1", model.SessionSucceeded, "报告 A")
	}()
	feed(m, msg)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		ch.mu.Lock()
		n := len(ch.sent)
		ch.mu.Unlock()
		if n == 1 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	ch.mu.Lock()
	sentA := append([]string(nil), ch.sent...)
	ch.mu.Unlock()
	fs.mu.Lock()
	createdA := append([]string(nil), fs.created...)
	fs.mu.Unlock()
	if len(sentA) != 1 || !strings.Contains(sentA[0], "报告 A") {
		t.Fatalf("应回投定稿: %v", sentA)
	}
	if len(createdA) != 1 || !strings.Contains(createdA[0], "specialists/io-analysis") || !strings.Contains(createdA[0], "im:fake") {
		t.Fatalf("首轮建会话应带缺省参与机器身份: %v", createdA)
	}
	// 第二条消息：绑定命中 → 注入不建新会话。收尾等注入发生（异步派发时点后移）。
	go func() {
		for i := 0; i < 200; i++ {
			fs.mu.Lock()
			n := len(fs.injected)
			fs.mu.Unlock()
			if n == 1 {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		fs.finish("sess-1", model.SessionSucceeded, "报告 B")
	}()
	feed(m, InboundMessage{Channel: "fake", Subject: "u1", ChatType: "p2p", Text: "追问", MsgID: "m2"})
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		ch.mu.Lock()
		n := len(ch.sent)
		ch.mu.Unlock()
		if n == 2 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	fs.mu.Lock()
	createdN, injectedN := len(fs.created), len(fs.injected)
	createdV, injectedV := append([]string(nil), fs.created...), append([]string(nil), fs.injected...)
	fs.mu.Unlock()
	if createdN != 1 || injectedN != 1 {
		t.Fatalf("续问应走注入: created=%v injected=%v", createdV, injectedV)
	}
}

func TestMergeBurstIntoOneTurn(t *testing.T) {
	fs := newFakeSession()
	m, _ := newTestManager(t, fs)
	// 首轮进入处理（轮询在途）后连发两条 → 第二轮 pickup 合并为一轮注入。
	feed(m, InboundMessage{Channel: "fake", Subject: "u2", ChatType: "p2p", Text: "磁盘告警", MsgID: "a"})
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		fs.mu.Lock()
		n := len(fs.created)
		fs.mu.Unlock()
		if n == 1 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	feed(m, InboundMessage{Channel: "fake", Subject: "u2", ChatType: "p2p", Text: "满了", MsgID: "b"})
	feed(m, InboundMessage{Channel: "fake", Subject: "u2", ChatType: "p2p", Text: "帮忙看看", MsgID: "c"})
	go func() {
		time.Sleep(400 * time.Millisecond)
		fs.finish("sess-1", model.SessionSucceeded, "第一轮")
		for i := 0; i < 200; i++ {
			fs.mu.Lock()
			n := len(fs.injected)
			fs.mu.Unlock()
			if n == 1 {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		fs.mu.Lock()
		text := ""
		if len(fs.injected) == 1 {
			text = fs.injected[0]
		}
		fs.mu.Unlock()
		if strings.Contains(text, "满了") && strings.Contains(text, "帮忙看看") {
			fs.finish("sess-1", model.SessionSucceeded, "合并轮")
		} else {
			fs.finish("sess-1", model.SessionFailed, "未合并:"+text)
		}
	}()
	deadline = time.Now().Add(8 * time.Second)
	ok := false
	for time.Now().Before(deadline) {
		fs.mu.Lock()
		merged := len(fs.injected) == 1 && strings.Contains(fs.injected[0], "满了") && strings.Contains(fs.injected[0], "帮忙看看")
		created := len(fs.created)
		fs.mu.Unlock()
		if merged && created == 1 {
			ok = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !ok {
		fs.mu.Lock()
		defer fs.mu.Unlock()
		t.Fatalf("连发应合并为一轮注入: created=%v injected=%v", fs.created, fs.injected)
	}
}

func TestDedupRetransmit(t *testing.T) {
	fs := newFakeSession()
	m, _ := newTestManager(t, fs)
	go func() { time.Sleep(150 * time.Millisecond); fs.finish("sess-1", model.SessionSucceeded, "r") }()
	feed(m,
		InboundMessage{Channel: "fake", Subject: "u3", ChatType: "p2p", Text: "同一条", MsgID: "x1"},
	)
	// 立刻重投同 MsgID：应被去重。
	feed(m, InboundMessage{Channel: "fake", Subject: "u3", ChatType: "p2p", Text: "同一条", MsgID: "x1"})
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		fs.mu.Lock()
		n := len(fs.created)
		fs.mu.Unlock()
		if n >= 1 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond) // 给潜在第二轮留出窗口
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if len(fs.created) != 1 {
		t.Fatalf("重投不应二次建会话: %v", fs.created)
	}
}

func TestApprovalPendingNoticeOnce(t *testing.T) {
	fs := newFakeSession()
	m, ch := newTestManager(t, fs)
	go func() {
		time.Sleep(150 * time.Millisecond)
		fs.mu.Lock()
		fs.states["sess-1"] = model.SessionWaitingApproval
		fs.mu.Unlock()
		time.Sleep(3 * time.Second) // 审批挂起若干个轮询周期
		fs.finish("sess-1", model.SessionSucceeded, "审批后报告")
	}()
	feed(m, InboundMessage{Channel: "fake", Subject: "u4", ChatType: "p2p", Text: "需要审批的操作", MsgID: "p1"})
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		ch.mu.Lock()
		n := len(ch.sent)
		ch.mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	ch.mu.Lock()
	defer ch.mu.Unlock()
	notices := 0
	for _, s := range ch.sent {
		if strings.Contains(s, "需要审批") {
			notices++
		}
	}
	if notices != 1 {
		t.Fatalf("审批提醒应恰一次: %v", ch.sent)
	}
	if len(ch.sent) < 2 || !strings.Contains(ch.sent[len(ch.sent)-1], "审批后报告") {
		t.Fatalf("终稿应回投: %v", ch.sent)
	}
}

func TestStaleBindingRebuild(t *testing.T) {
	fs := newFakeSession()
	m, ch := newTestManager(t, fs)
	// 预置失效绑定（会话查不到）→ 首轮即重建。
	db := m.db
	if _, err := repo.UpsertImBindingMeta(context.Background(), db, &model.ImBinding{
		BindKey: "fake:u5:p2p", SessionID: "sess-gone", Creator: "im:fake",
	}); err != nil {
		t.Fatal(err)
	}
	fs.missing["sess-gone"] = true
	go func() {
		time.Sleep(200 * time.Millisecond)
		fs.finish("sess-1", model.SessionSucceeded, "重建后报告")
	}()
	feed(m, InboundMessage{Channel: "fake", Subject: "u5", ChatType: "p2p", Text: "重建", MsgID: "r1"})
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		ch.mu.Lock()
		n := len(ch.sent)
		ch.mu.Unlock()
		if n == 1 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	ch.mu.Lock()
	defer ch.mu.Unlock()
	if len(ch.sent) != 1 || !strings.Contains(ch.sent[0], "重建后报告") {
		t.Fatalf("失效绑定应重建并回投: %v", ch.sent)
	}
}

func TestLoopbackInjectOutbox(t *testing.T) {
	l := NewLoopback("loopback")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { _ = l.Start(ctx, func(InboundMessage) {}); close(done) }()
	l.Inject(InboundMessage{Channel: "loopback", Subject: "u", ChatType: "p2p", Text: "hi", MsgID: "1"})
	if err := l.Send("u", "p2p", "回执"); err != nil {
		t.Fatal(err)
	}
	// 注入被消费（Start 消费循环）；outbox 可查。
	time.Sleep(100 * time.Millisecond)
	out := l.Outbox("u")
	if len(out) != 1 || out[0].Text != "回执" {
		t.Fatalf("回环回执异常: %+v", out)
	}
	cancel()
	<-done
}

// ── 批次八十五：群聊二态路由 + 附件入站 ──

func TestGroupSharedRouting(t *testing.T) {
	fs := newFakeSession()
	m, ch := newTestManager(t, fs) // defaults 无 GroupRouting = shared
	def := m.defaults["fake"]
	go func() { time.Sleep(200 * time.Millisecond); fs.finish("sess-1", model.SessionSucceeded, "群报告") }()
	feed(m,
		InboundMessage{Channel: "fake", Kind: "fake", Subject: "chat-g1", ChatType: "group", Sender: "ou-A", Text: "群问题一", MsgID: "g1"},
	)
	waitSent(t, ch, 1)
	bind, _ := repo.GetImBinding(context.Background(), m.db, "fake:group:chat-g1")
	if bind == nil || bind.RoutingMode != "shared" || bind.ChatID != "chat-g1" {
		t.Fatalf("shared 绑定应建: %+v", bind)
	}
	// 成员 B 同群追问 → 同键（同一会话注入，不建新会话）
	go func() {
		for i := 0; i < 200; i++ {
			fs.mu.Lock()
			n := len(fs.injected)
			fs.mu.Unlock()
			if n == 1 {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		fs.finish("sess-1", model.SessionSucceeded, "群报告二")
	}()
	feed(m, InboundMessage{Channel: "fake", Kind: "fake", Subject: "chat-g1", ChatType: "group", Sender: "ou-B", Text: "成员B追问", MsgID: "g2"})
	waitSent(t, ch, 2)
	fs.mu.Lock()
	createdN := len(fs.created)
	injectedN := len(fs.injected)
	fs.mu.Unlock()
	if createdN != 1 || injectedN != 1 {
		t.Fatalf("shared 群成员 B 应复用同会话: created=%d injected=%d", createdN, injectedN)
	}
	_ = def
}

func TestGroupMemberRouting(t *testing.T) {
	fs := newFakeSession()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.ImBinding{}); err != nil {
		t.Fatal(err)
	}
	m := NewManager(db, fs)
	ch := &fakeChannel{id: "fake-m"}
	m.Register(ch, ChannelDefaults{Entry: "incident", Host: "h1", GroupRouting: "member"})
	go func() { time.Sleep(200 * time.Millisecond); fs.finish("sess-1", model.SessionSucceeded, "A 报告") }()
	feed(m, InboundMessage{Channel: "fake-m", Kind: "fake", Subject: "chat-g2", ChatType: "group", Sender: "ou-A", Text: "A 的问题", MsgID: "m1"})
	// 串行化（喂 A 等回投再喂 B）：并发双开会让 sqlite 测试库绑定 Create 撞单写锁
	// 走内存绑定兜底（生产 PG 无此问题），断言要的是路由语义不是竞态窗口。
	waitSent(t, ch, 1)
	go func() { time.Sleep(300 * time.Millisecond); fs.finish("sess-2", model.SessionSucceeded, "B 报告") }()
	feed(m, InboundMessage{Channel: "fake-m", Kind: "fake", Subject: "chat-g2", ChatType: "group", Sender: "ou-B", Text: "B 的问题", MsgID: "m2"})
	waitSent(t, ch, 2)
	bA, _ := repo.GetImBinding(context.Background(), m.db, "fake-m:group:chat-g2:ou-A")
	bB, _ := repo.GetImBinding(context.Background(), m.db, "fake-m:group:chat-g2:ou-B")
	if bA == nil || bB == nil || bA.SessionID == bB.SessionID {
		t.Fatalf("member 群应按成员分会话: A=%+v B=%+v", bA, bB)
	}
	if bA.RoutingMode != "member" || bA.SenderID != "ou-A" || bB.SenderID != "ou-B" {
		t.Fatalf("member 元数据缺失: A=%+v B=%+v", bA, bB)
	}
	// 回投仍统一落群 chat_id
	ch.mu.Lock()
	defer ch.mu.Unlock()
	if len(ch.sent) != 2 {
		t.Fatalf("两轮都应回投: %v", ch.sent)
	}
}

func TestGroupAttachmentInbound(t *testing.T) {
	fs := newFakeSession()
	m, _ := newTestManager(t, fs)
	files := []InboundFile{
		{Name: "run.log", Open: func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("LOG")), nil }},
		{Name: "dump.json", Open: func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("{}")), nil }},
	}
	feed(m, InboundMessage{Channel: "fake", Kind: "fake", Subject: "chat-g3", ChatType: "group", Sender: "ou-A", Text: "看附件", MsgID: "f1", Files: files})
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		fs.mu.Lock()
		n := len(fs.createdFiles)
		fs.mu.Unlock()
		if n == 1 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if len(fs.createdFiles) != 1 || !strings.Contains(fs.createdFiles[0], "run.log,dump.json") {
		t.Fatalf("附件应随建会话下发: %v", fs.createdFiles)
	}
}

func TestAttachmentOnlyMessageSynthesizesText(t *testing.T) {
	fs := newFakeSession()
	m, _ := newTestManager(t, fs)
	files := []InboundFile{{Name: "img-1.png", Open: func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("PNG")), nil }}}
	feed(m, InboundMessage{Channel: "fake", Kind: "fake", Subject: "u9", ChatType: "p2p", Text: "", MsgID: "a1", Files: files})
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		fs.mu.Lock()
		n := len(fs.created)
		fs.mu.Unlock()
		if n == 1 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if len(fs.created) != 1 || !strings.Contains(fs.created[0], "发来 1 个附件") {
		t.Fatalf("纯附件应合成正文: %v", fs.created)
	}
}

func TestMergeBurstCarriesFiles(t *testing.T) {
	fs := newFakeSession()
	m, _ := newTestManager(t, fs)
	feed(m, InboundMessage{Channel: "fake", Subject: "u10", ChatType: "p2p", Text: "第一条", MsgID: "b1"})
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		fs.mu.Lock()
		n := len(fs.created)
		fs.mu.Unlock()
		if n == 1 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	// 首轮收敛释放 worker，忙时连发才进得了 pickup 合并；合并轮注入出现后再收敛释放。
	go func() {
		for i := 0; i < 200; i++ {
			fs.mu.Lock()
			n := len(fs.created)
			fs.mu.Unlock()
			if n == 1 {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		fs.finish("sess-1", model.SessionSucceeded, "第一轮")
		for i := 0; i < 200; i++ {
			fs.mu.Lock()
			n := len(fs.injected)
			fs.mu.Unlock()
			if n == 1 {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		fs.finish("sess-1", model.SessionSucceeded, "合并轮报告")
	}()
	// 忙时连发两条带附件 → 第二轮合并两份附件+文本标注
	feed(m, InboundMessage{Channel: "fake", Subject: "u10", ChatType: "p2p", Text: "带日志", MsgID: "b2",
		Files: []InboundFile{{Name: "a.log", Open: func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("A")), nil }}}})
	feed(m, InboundMessage{Channel: "fake", Subject: "u10", ChatType: "p2p", Text: "还有截图", MsgID: "b3",
		Files: []InboundFile{{Name: "s.png", Open: func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("S")), nil }}}})
	deadline = time.Now().Add(8 * time.Second)
	ok := false
	for time.Now().Before(deadline) {
		fs.mu.Lock()
		hit := len(fs.injectedFiles) == 1 && strings.Contains(fs.injectedFiles[0], "a.log,s.png") &&
			strings.Contains(fs.injected[0], "带日志") && strings.Contains(fs.injected[0], "还有截图")
		fs.mu.Unlock()
		if hit {
			ok = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !ok {
		fs.mu.Lock()
		defer fs.mu.Unlock()
		t.Fatalf("连发附件应随合并轮下发: files=%v injected=%v", fs.injectedFiles, fs.injected)
	}
}

// waitSent 等通道回投条数到位（异步轮询收敛）。
func waitSent(t *testing.T, ch *fakeChannel, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		ch.mu.Lock()
		got := len(ch.sent)
		ch.mu.Unlock()
		if got >= n {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	ch.mu.Lock()
	defer ch.mu.Unlock()
	t.Fatalf("回投未收敛: 期望 %d 得到 %d", n, len(ch.sent))
}
