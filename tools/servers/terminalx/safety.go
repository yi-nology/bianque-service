// 安全门：危险命令黑名单、风险评级、一次性确认令牌——terminalx 各工具的
// 前置闸门，`rm -rf /` → BLACKLISTED 是对拍的硬断言。
//
// 语义要点（消费方依赖）：
//   - 正则一律非锚定查找（re.search 语义）；
//   - `rm\s+-rf\s+/\s*$` 的 $ 前有 \s*，尾换行被吃掉后恒在真串尾命中。

package terminalx

import (
	"crypto/rand"
	"encoding/hex"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// tokenTTL Python TOKEN_TTL=300，秒。
const tokenTTL = 300 * time.Second

// ruleSet 一套完整安全门规则（正则已编译、action 集合已建）。
type ruleSet struct {
	blacklist []*regexp.Regexp
	highRisk  []*regexp.Regexp
	medium    map[string]struct{}
	high      map[string]struct{}
	low       map[string]struct{}
}

// defaultRuleSet 内置默认规则。外部规则文件未配置或
// 校验失败时回退到此——安全门永不静默失守。
func defaultRuleSet() *ruleSet {
	return &ruleSet{
		blacklist: []*regexp.Regexp{
			regexp.MustCompile(`rm\s+-rf\s+/\s*$`),
			regexp.MustCompile(`rm\s+-rf\s+/\*`),
			regexp.MustCompile(`mkfs`),
			regexp.MustCompile(`dd\s+if=/dev/zero\s+of=/dev/`),
			regexp.MustCompile(`:\(\)\s*\{\s*:\|:&\s*\}\s*;?\s*:`),
			regexp.MustCompile(`>\s*/dev/sd[a-z]`),
		},
		highRisk: []*regexp.Regexp{
			regexp.MustCompile(`kill\s+-?\d*\s*\d+`),
			regexp.MustCompile(`rm\s+-rf\s+`),
			regexp.MustCompile(`systemctl\s+stop\s+`),
			regexp.MustCompile(`service\s+\w+\s+stop`),
		},
		medium: newActionSet("install", "remove", "update", "chmod", "chown", "hostname", "time", "network", "dns", "write", "set"),
		high:   newActionSet("stop", "delete", "disable"),
		low:    newActionSet("status", "read", "list", "info", "create", "close", "backup"),
	}
}

// action 分级集合。均大小写敏感精确匹配。
var activeRules = defaultRuleSet()

func newActionSet(actions ...string) map[string]struct{} {
	set := make(map[string]struct{}, len(actions))
	for _, a := range actions {
		set[a] = struct{}{}
	}
	return set
}

// Risk 风险等级，取值 "low"/"medium"/"high"。
type Risk string

const (
	RiskLow    Risk = "low"
	RiskMedium Risk = "medium"
	RiskHigh   Risk = "high"
)

// normalizeForMatch 正则匹配前的归一化预步骤：把 Unicode 空白折叠为 ASCII
// 空格、Unicode 十进制数字（Nd 类）折叠为对应 ASCII '0'-'9'，并把 C0 信息
// 分隔符 U+001C-U+001F（FS/GS/RS/US）也折叠为空格。背景：Python3 re 的
// \s/\d 默认 Unicode 语义而 RE2 的 Perl 类仅 ASCII，不归一化则
// "rm\u00a0-rf /" 逃过黑名单（fail-open）、"kill -\u0661" 逃过 HIGH_RISK
// （降级）；\x1c-\x1f 是 Python Py_UNICODE_ISSPACE 的成员却不在 RE2 \s 的 [\t\n\f\r ] 内，同理 fail-open
// （"rm\x1c-rf\x1c/"）。10 条正则原文保持与 Python 逐字一致，靠输入归一化
// 对齐语义——对「纯字面输入」的有意偏离。ASCII 输入原样返回（逐字节不变，
// 保证既有路径零回归）；映射为逐 rune 替换，空串性保持，故不影响调用方的
// 真值判断。action 集合匹配不走此函数。
func normalizeForMatch(s string) string {
	asciiOnly := true
	for _, r := range s {
		if (r >= 0x1c && r <= 0x1f) ||
			(r >= utf8.RuneSelf && (unicode.IsSpace(r) || unicode.IsDigit(r))) {
			asciiOnly = false
			break
		}
	}
	if asciiOnly {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r >= 0x1c && r <= 0x1f:
			b.WriteByte(' ') // FS/GS/RS/US：Python \s 视作空白，RE2 \s 不认——折叠对齐
		case r < utf8.RuneSelf:
			b.WriteRune(r) // ASCII 原样（ASCII 空白/数字本就在 \s/\d 内）
		case unicode.IsSpace(r):
			b.WriteByte(' ')
		case unicode.IsDigit(r):
			if v, ok := decimalDigitValue(r); ok {
				b.WriteRune('0' + v)
			} else {
				b.WriteRune(r) // IsDigit 必为 Nd，理论不可达，防御保留
			}
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// decimalDigitValue 求 Unicode 十进制数字 rune（Nd 类）的数值 0-9。
// Nd 的各 RangeTable 段均自某文字的数字 0 起按码点等步长连续排列，
// (r-Lo)/Stride 即该 rune 的数字值（不能对全 Unicode 减固定偏移）。
func decimalDigitValue(r rune) (rune, bool) {
	for _, rng := range unicode.Nd.R16 {
		if r < rune(rng.Lo) {
			break
		}
		if r <= rune(rng.Hi) && (r-rune(rng.Lo))%rune(rng.Stride) == 0 {
			return (r - rune(rng.Lo)) / rune(rng.Stride), true
		}
	}
	for _, rng := range unicode.Nd.R32 {
		if r < rune(rng.Lo) {
			break
		}
		if r <= rune(rng.Hi) && (r-rune(rng.Lo))%rune(rng.Stride) == 0 {
			return (r - rune(rng.Lo)) / rune(rng.Stride), true
		}
	}
	return 0, false
}

// CheckBlacklist 命中任一黑名单正则返回 true（直接拒绝，不可确认）。
// Python check_blacklist。
func CheckBlacklist(command string) bool {
	command = normalizeForMatch(command)
	for _, re := range activeRules.blacklist {
		if re.MatchString(command) {
			return true
		}
	}
	return false
}

// AssessRisk 评估操作风险等级。action 空串等价 Python None；tool 仅保持
// 签名对齐。顺序：命令命中 HIGH_RISK → high；
// action ∈ HIGH → high；∈ MEDIUM → medium；∈ LOW → low；其余（含空
// action）→ low。命令匹配前先 Unicode 归一化（见 normalizeForMatch）。
// Python assess_risk。
func AssessRisk(tool, action string, command string) Risk {
	_ = tool
	if command != "" {
		command = normalizeForMatch(command)
		for _, re := range activeRules.highRisk {
			if re.MatchString(command) {
				return RiskHigh
			}
		}
		// 不可逆面（批693）：正则只认 10 条原型，换写法/包装器/重定向能绕过
		// （find -delete、chmod -R、systemctl disable、bash -c '…'）。bashguard
		// 走真 shell AST + 独立不可逆表，命中即 high（确认令牌可放行——硬拒
		// 只留给黑名单灾难原型）。未评估（超长/解析失败）= 判不了，按保守侧
		// high，不得当「已判安全」放行。
		if destructive, _, unevaluated := irreversibleVerdict(command); destructive || unevaluated {
			return RiskHigh
		}
	}
	if action != "" {
		if _, ok := activeRules.high[action]; ok {
			return RiskHigh
		}
		if _, ok := activeRules.medium[action]; ok {
			return RiskMedium
		}
		if _, ok := activeRules.low[action]; ok {
			return RiskLow
		}
	}
	return RiskLow
}

// tokenPayload 对应 Python TokenPayload。
type tokenPayload struct {
	tool        string
	action      string // 空串 = Python None
	host        string
	description string
	createdAt   time.Time
}

// TokenStore 确认令牌存储：进程内单例。
type TokenStore struct {
	mu     sync.Mutex
	tokens map[string]tokenPayload
	now    func() time.Time
}

var (
	tokenStoreOnce sync.Once
	tokenStore     *TokenStore
)

// NewTokenStore 返回进程内唯一实例（多次调用同指针）。
func NewTokenStore() *TokenStore {
	tokenStoreOnce.Do(func() {
		tokenStore = &TokenStore{
			tokens: make(map[string]tokenPayload),
			now:    time.Now,
		}
	})
	return tokenStore
}

// SetNow 注入时钟（测试 TTL 用）；生产代码无需调用（默认 time.Now）。
func (t *TokenStore) SetNow(fn func() time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.now = fn
}

// clockFunc 取当前时钟函数；调用方须持有 mu。返回的 fn 本身不加锁
// （测试注入的假时钟为纯闭包，无重入），可在持锁期间直接调用。
func (t *TokenStore) clockFunc() func() time.Time {
	if t.now != nil {
		return t.now
	}
	return time.Now
}

// purgeExpired 清理过期未使用的令牌。调用方须持有 mu。
func (t *TokenStore) purgeExpired(now time.Time) {
	for tok, p := range t.tokens {
		if now.Sub(p.createdAt) > tokenTTL {
			delete(t.tokens, tok)
		}
	}
}

// Create 创建确认令牌：crypto/rand 16 字节 hex 32 字符（secrets.token_hex(16)
// 等价），创建前惰性清扫过期令牌。action 空串 = Python None。
// Python create_token。
func (t *TokenStore) Create(tool, action, host, description string) string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		// crypto/rand 失败极罕见（系统熵源故障）；安全门宁拒勿放，直接 panic
		panic("terminalx: 生成确认令牌失败: " + err.Error())
	}
	token := hex.EncodeToString(buf)

	t.mu.Lock()
	defer t.mu.Unlock()
	clock := t.clockFunc()
	t.purgeExpired(clock())
	t.tokens[token] = tokenPayload{
		tool:        tool,
		action:      action,
		host:        host,
		description: description,
		createdAt:   clock(),
	}
	return token
}

// Validate 验证并消费令牌（一次性）。pop 在一切校验之前——无论后续 TTL
// 还是绑定校验成败，令牌都被消费。tool/action/host 三重精确匹配。TTL 严格大于 300s 拒。
// Python validate_token。
func (t *TokenStore) Validate(token, tool, action, host string) bool {
	t.mu.Lock()
	payload, ok := t.tokens[token]
	if ok {
		delete(t.tokens, token)
	}
	clock := t.clockFunc()
	t.mu.Unlock()
	if !ok {
		return false
	}
	if clock().Sub(payload.createdAt) > tokenTTL {
		return false
	}
	return payload.tool == tool && payload.action == action && payload.host == host
}
