// run_readonly_command 测试：验证层（结构 + 逐二进制语义）表驱动全量用例、
// handler 行为（退出码标记解析 / 尾部截断 / 超时形态 / 拒绝不触执行器）。
package askops

import (
	"encoding/json"
	"fmt"

	"git.enjoye.top/enjoydream/bianque/tools/sshx"
	"os/exec"
	"strings"
	"testing"
)

// TestValidateReadonly 守卫面全量用例：accepted 必须放行、rejected 必须拒绝
// （拒绝串不钉死文案，只断言非空——文案演进不锁测试）。
func TestValidateReadonly(t *testing.T) {
	accepted := []string{
		// 域 CLI（四领域包的采集面）
		"redis-cli -h cache01 INFO memory",
		"redis-cli -h cache01 -p 6380 -a 'secret word' SLOWLOG GET 20",
		"redis-cli INFO stats | grep -E 'keyspace|evicted'",
		"redis-cli --bigkeys",
		"redis-cli -h cache01 CONFIG GET maxmemory",
		"redis-cli -h cache01 CLUSTER INFO",
		"redis-cli -h cache01 MEMORY USAGE mykey",
		"kafka-consumer-groups.sh --bootstrap-server bs01:9092 --describe --group pay",
		"/opt/kafka/bin/kafka-topics.sh --bootstrap-server bs01:9092 --describe --topic orders",
		"kafka-topics.sh --list --bootstrap-server bs01:9092",
		"kafka-log-dirs.sh --bootstrap-server bs01:9092 --describe --topic-list orders",
		"rabbitmqctl list_queues name messages_ready messages_unacknowledged consumers",
		"rabbitmq-diagnostics cluster_status",
		"mysql -h db01 -e 'SELECT @@max_connections'",
		"mysql -h db01 --execute='SHOW GLOBAL STATUS LIKE \"Threads%\"'",
		"mysql -e 'explain SELECT * FROM t WHERE id=1'",
		"mysqladmin -h db01 processlist",
		"psql -h pg01 -c 'SELECT count(*) FROM pg_stat_activity'",
		"psql -h pg01 --command='SHOW max_connections'",
		"psql -c 'with x as (select 1) select * from x'",
		// 附着值形态（-e'SQL' / -c'SQL' 引号紧贴，splitArgv 成组后为 -eVALUE）
		"mysql -h db01 -e'SELECT @@max_connections'",
		"psql -h pg01 -c'SELECT 1'",
		// SQL 写形态扫描豁免面：函数调用形 INSERT()/REPLACE()、INTO @var
		"mysql -e 'SELECT INSERT(\"abc\",1,2,\"x\")'",
		"mysql -e 'SELECT REPLACE(name, \"a\", \"b\") FROM users'",
		"mysql -e 'SELECT * FROM t INTO @v'",
		"psql -c 'EXPLAIN ANALYZE SELECT count(*) FROM pg_stat_activity'",
		"psql -c 'explain (analyze, buffers) select 1'",
		// ip 动作审计：只读动作放行
		"ip -s link",
		"ip addr show dev eth0",
		"ip route get 8.8.8.8",
		"ip neigh show",
		"ip -4 route show",
		// 写形态族无参/只读旗标形态
		"sort /etc/passwd | head -3",
		"du -x /var | sort -k1 -rn | head",
		"date '+%Y-%m-%d %H:%M:%S'",
		"date -u",
		"date -d yesterday",
		"hostname",
		"hostname -f",
		"timedatectl",
		"timedatectl status",
		"timedatectl list-timezones | head -10",
		"ethtool eth0",
		"ethtool -i eth0",
		"ethtool -k eth0",
		"ethtool -S eth0 | head -20",
		"curl -sv https://example.com | head -20",
		"curl --trace-time -s https://example.com",
		"redis-cli -r 5 -i 1 INFO stats",
		"curl -s https://prom.example.com/api/v1/targets",
		"curl -s -k -H 'Accept: application/json' https://harbor.example.com/api/v2.0/health",
		"curl -sm 5 http://localhost:9090/-/healthy",
		"docker ps --format '{{.Names}}'",
		"docker logs --tail 100 my-container",
		"docker inspect redis01",
		"docker network ls",
		"kubectl get pods -A",
		"kubectl --context prod describe pod api-7d9",
		"kubectl logs --tail=100 api-7d9 -c app",
		"kubectl top nodes",
		// helm/kubeadm 只读面（k8s-ops 宿主侧采集通道）
		"helm list -A -a",
		"helm history my-rel -n prod",
		"helm status my-rel -n prod",
		"helm get values my-rel -n prod --all",
		"helm show chart ./my-chart",
		"helm repo list",
		"helm version",
		"kubeadm certs check-expiration",
		"kubeadm version",
		"argocd app list",
		"argocd app get my-app",
		"argocd app diff my-app",
		"gitlab-runner list",
		"gitlab-runner status",
		// 主机层只读
		"systemctl status redis",
		"systemctl is-active docker",
		"journalctl -u redis -p err --since '1 hour ago' --no-pager | tail -30",
		"df -h /var/lib/docker",
		"du -x -d 1 -k /var | sort -rn | head -20",
		"ss -tlnp | grep 6379",
		"openssl s_client -connect harbor.example.com:443 | openssl x509 -noout -enddate",
		"ip -br addr",
		"sysctl net.ipv4.tcp_tw_reuse",
		"ps -eo pid,user,%cpu,cmd --sort=-%cpu | head -11",
		"echo hello",
		"cat /etc/os-release",
		// 流式/采样族的有界形态（守卫放行面）
		"tail -n 100 /var/log/app.log",
		"tail -20 /var/log/messages | grep -i error",
		"dmesg | tail -30",
		"dmesg --level=err,crit | head -20",
		"lsof -i :6379 -P -n",
		"ping -c 3 10.0.0.5",
		"ping -w 5 gateway.local",
		"vmstat 1 5",
		"iostat -x 1 3",
		"sar -u 1 3",
		"iostat",
		"vmstat",
		// redis --scan 键空间遍历（终止型，此前误拒）
		"redis-cli -h cache01 --scan",
		"redis-cli --scan --pattern 'session:*'",
		// sudo 前缀（含目标用户切换）与绝对路径
		"sudo redis-cli INFO replication",
		"sudo -u postgres psql -c 'SELECT count(*) FROM pg_stat_activity'",
		"sudo --user=postgres psql -c 'SHOW max_connections'",
		"sudo -u root redis-cli -h cache01 INFO replication",
		"/usr/bin/redis-cli INFO replication",
		// 前导环境赋值
		"LC_ALL=C sort /tmp/x",
		"LANG=C.UTF-8 df -h",
		// 引号内管道符不应分段
		`grep 'a|b' /var/log/app.log`,
		// 引号感知（2026-10-02 二轮）：引号内的字面 & ; 与 URL 查询串放行
		`curl -s 'http://es.example.com:9200/_cat/shards?v&h=index,shard,prirep,state'`,
		`curl -s "http://es.example.com:9200/_cat/nodes?v&h=heap.percent,disk.used_percent"`,
		`grep 'a;b&c' /var/log/app.log`,
		`mysql -h db01 -e 'SHOW GLOBAL STATUS LIKE "Threads%";'`,
		"docker stats --no-stream",
		"docker events --since 10m --until 1m",
		// macOS 只读面（Darwin 无 /proc；金标准 r4 采集面缺口）
		"vm_stat",
		"sw_vers",
		"ioreg -l | head -20",
		"top -l 1 -o cpu -n 10",
		"top -l1",
		"launchctl list",
		"launchctl print system/com.apple.foo",
		"log show --last 24h --style compact --predicate 'process == \"launchd\"'",
		"log stats",
		"diskutil list",
		"diskutil info /",
		"pmset -g",
		"pmset -g batt",
		"csrutil status",
		"sysctl vm.swapusage",
	}
	rejected := map[string]string{
		// 结构层
		"cat /etc/passwd; rm -rf /":       "分号",
		"cat a && cat b":                  "与号",
		"cat `whoami`":                    "反引号",
		"cat $(whoami)":                   "命令替换",
		"echo pwned > /etc/passwd":        "重定向",
		"mysql -h db01 -e 'SELECT 1' < f": "输入重定向",
		"cat a\nrm -rf /":                 "换行",
		"ls || echo x":                    "空管道段",
		"| grep x":                        "首段为空",
		"grep x |":                        "尾段为空",
		`(redis-cli FLUSHALL)`:            "子壳",
		"ls \\":                           "行接续",
		`grep 'unterminated`:              "未闭合引号",
		// 白名单外
		"rm -rf /":                            "删除",
		"awk 'BEGIN{system(\"rm -rf /\")}' f": "awk system",
		"sed -i s/a/b/ /etc/hosts":            "sed 写",
		"find / -name x -delete":              "find 删除",
		"find / -name x -exec rm {} ;":        "find exec",
		"xargs rm":                            "xargs",
		"nc -z host 22":                       "nc",
		"python3 -c 'print(1)'":               "解释器",
		"sh -c 'redis-cli INFO'":              "sh",
		"wget http://x/y":                     "wget",
		"env":                                 "env 泄密面",
		"chmod +x x":                          "chmod",
		"kill -9 123":                         "kill",
		"tcpdump -i any":                      "tcpdump",
		"mount -o remount,rw /":               "mount",
		// 域 CLI 写形态
		"redis-cli FLUSHALL":                                   "redis 清库",
		"redis-cli -h cache01 CONFIG SET maxmemory 1G":         "redis 写配置",
		"redis-cli -h cache01 KEYS *":                          "redis KEYS",
		"redis-cli SHUTDOWN":                                   "redis 关停",
		"redis-cli -h cache01 REPLICAOF no one":                "redis 提权切主",
		"redis-cli EVAL 'return 1' 0":                          "redis EVAL",
		"redis-cli --latency":                                  "redis 连续采样",
		"mysql -h db01 -e 'DELETE FROM users'":                 "SQL 删除",
		"mysql -h db01 -e 'SET GLOBAL x=1'":                    "SQL SET",
		"mysql -h db01 -e 'shutdown'":                          "SQL 关停",
		"mysql -h db01 --init-command='SET x=1' -e 'SELECT 1'": "init-command",
		"mysql -h db01":                                        "mysql 无 -e",
		"psql -c '\\! rm -rf /'":                               "psql shell 逃逸",
		"psql -f dump.sql":                                     "psql 脚本文件",
		"psql -c 'VACUUM FULL t'":                              "非只读动词",
		"curl -X POST https://api.example.com":                 "curl 写方法",
		"curl -d 'a=b' https://api.example.com":                "curl 数据体",
		"curl -o /tmp/x https://example.com":                   "curl 落盘",
		"curl file:///etc/shadow":                              "curl file 协议",
		"docker exec redis01 redis-cli FLUSHALL":               "docker exec",
		"docker restart redis01":                               "docker 重启",
		"docker run alpine":                                    "docker run",
		"docker cp a b":                                        "docker cp",
		"kubectl delete pod x":                                 "kubectl 删",
		"kubectl exec -it x -- sh":                             "kubectl exec",
		"kubectl apply -f x.yaml":                              "kubectl apply",
		"helm rollback my-rel 3 -n prod":                       "helm 回滚",
		"helm uninstall my-rel -n prod":                        "helm 卸载",
		"helm install my-rel ./chart -n prod":                  "helm 安装",
		"helm repo add upstream https://charts.example.com":    "helm repo 写",
		"kubeadm certs renew apiserver":                        "kubeadm 续期",
		"kubeadm token list":                                   "kubeadm token",
		"kubeadm reset":                                        "kubeadm 破坏面",
		"argocd app sync my-app":                               "argocd sync",
		"argocd login host":                                    "argocd login",
		"gitlab-runner register":                               "runner 注册",
		"rabbitmqctl stop_app":                                 "rabbitmq 停",
		"rabbitmqctl eval 'x'":                                 "rabbitmq eval",
		"systemctl restart redis":                              "systemctl 重启",
		"journalctl --vacuum-time=1d":                          "journal 清理",
		"sysctl -w net.core.somaxconn=1024":                    "sysctl 写",
		"kafka-consumer-groups.sh --group g --reset-offsets --to-earliest --execute --topic t": "kafka 位点重置",
		"kafka-topics.sh --create --topic t":                                                   "kafka 建题",
		"kafka-topics.sh --bootstrap-server b --delete --topic t":                              "kafka 删题",
		"kafka-configs.sh --alter --entity-type brokers --entity-name 1":                       "kafka 改配置",
		"sudo sudo ls":                           "双层 sudo",
		"sudo -u postgres bash":                  "sudo -u 切到 shell",
		"sudo -i":                                "sudo 登录 shell",
		"FOO=bar":                                "只有环境赋值没有命令",
		"mysql -h db01 -u root -p -e 'SELECT 1'": "mysql 分离密码挂起",
		"psql -W -c 'SELECT 1'":                  "psql 密码提示挂起",
		"../../usr/bin/redis-cli INFO":           "相对路径穿越",
		// 引号感知后的新拒面：双引号内仍展开的形态 + SQL 多语句 + stats 流式
		"echo \"x`whoami`\"":                                       "双引号内反引号",
		`echo "x$(whoami)"`:                                        "双引号内命令替换",
		`mysql -h db01 -e 'SELECT 1; DELETE FROM users'`:           "SQL 多语句",
		`psql -c 'SELECT 1; DROP TABLE x'`:                         "psql 多语句",
		"docker stats":                                             "stats 无 --no-stream",
		"docker events":                                            "events 无 --until",
		"docker events --since 10m":                                "events 无 --until",
		"curl -s http://es.example.com:9200/_cat/shards?v&h=index": "未引号 &（shell 后台语义）",
		// 流式/跟随族（2026-10-02 三轮）：挂满预算零产出的形态一律拒
		"tail -f /var/log/app.log":          "tail 跟随",
		"tail -F /var/log/app.log":          "tail 跟随(F)",
		"tail -n 50 -f /var/log/app.log":    "tail 跟随(混合)",
		"journalctl -u redis -f":            "journal 跟随",
		"journalctl --follow -u redis":      "journal 跟随(长旗标)",
		"dmesg -w":                          "dmesg 跟随",
		"dmesg --follow":                    "dmesg 跟随(长旗标)",
		"lsof -r /var/log/app.log":          "lsof 循环采样",
		"lsof -r5 /var/log/app.log":         "lsof 循环采样(粘值)",
		"ping 10.0.0.5":                     "ping 无界",
		"ping6 ::1":                         "ping6 无界",
		"vmstat 1":                          "vmstat 间隔无次数",
		"iostat -x 1":                       "iostat 间隔无次数",
		"sar -u 3":                          "sar 间隔无次数",
		"kubectl get pods -w":               "kubectl watch",
		"kubectl get pods --watch":          "kubectl watch(长旗标)",
		"kubectl logs -f api-7d9":           "kubectl logs 跟随",
		"kubectl logs --follow api-7d9":     "kubectl logs 跟随(长旗标)",
		"docker logs -f my-container":       "docker logs 跟随",
		"docker logs --follow my-container": "docker logs 跟随(长旗标)",
		"sudo tail -f /var/log/secure":      "sudo 前缀下的 tail 跟随",
		// A1: mysql --pager/--tee（popen shell 执行 / 落盘）
		"mysql --pager='less' -e 'SELECT 1'":      "mysql pager 任意执行",
		"mysql -e 'SELECT 1' --pager='/tmp/evil'": "mysql pager 任意执行(旗标后置)",
		"mysql --tee=/tmp/out.log -e 'SELECT 1'":  "mysql tee 落盘",
		// A2: SQL 语句体写形态
		"mysql -e 'SELECT * FROM users INTO OUTFILE \"/tmp/x\"'":  "SQL INTO OUTFILE 落盘",
		"mysql -e 'SELECT * FROM users INTO DUMPFILE \"/tmp/x\"'": "SQL INTO DUMPFILE 落盘",
		"mysql -e 'SELECT id FROM t WHERE id=1 FOR UPDATE'":       "SQL FOR UPDATE 锁读",
		"mysql -e 'SELECT id FROM t LOCK IN SHARE MODE'":          "SQL 锁读(SHARE MODE)",
		"psql -c 'SELECT * INTO newtable FROM users'":             "PG SELECT INTO 建表",
		"psql -c 'EXPLAIN ANALYZE INSERT INTO t VALUES (1)'":      "PG EXPLAIN ANALYZE 执行 DML",
		"psql -c 'WITH x AS (SELECT 1) DELETE FROM t'":            "PG 数据修改 CTE",
		"mysql -e 'WITH x AS (SELECT 1) UPDATE t SET id=1'":       "MySQL8 数据修改 CTE",
		"psql -o /tmp/out.txt -c 'SELECT 1'":                      "psql -o 落盘",
		"psql --output=/tmp/out.txt -c 'SELECT 1'":                "psql --output 落盘",
		// A3: ip 动作/批量文件
		"ip link set eth0 down":            "ip 拔网卡",
		"ip addr add 10.0.0.1/24 dev eth0": "ip 加地址",
		"ip route flush cache":             "ip 路由刷新",
		"ip neigh flush all":               "ip ARP 清空",
		"ip rule add blackhole 10.0.0.0/8": "ip 策略路由",
		"ip -batch /tmp/cmds route show":   "ip batch 文件绕审计",
		// A4: 写形态族
		"echo x | sort -o /tmp/pwned":                 "sort -o 落盘",
		"sort --output=/tmp/pwned /etc/hosts":         "sort --output 落盘",
		"date -s '2020-01-01 00:00:00'":               "date 改时钟",
		"sudo date --set='2020-01-01'":                "sudo date 改时钟",
		"hostname myhost":                             "hostname 改名",
		"sudo hostnamectl set-hostname foo":           "hostnamectl 表外",
		"timedatectl set-ntp false":                   "timedatectl 改 NTP",
		"sudo timedatectl set-timezone Asia/Shanghai": "timedatectl 改时区",
		"ethtool -s eth0 autoneg off":                 "ethtool 改协商",
		"sudo ethtool -K eth0 tso off":                "ethtool 改 offload",
		"ethtool --set-ring eth0 rx 4096":             "ethtool 改环形缓冲",
		"ethtool -t eth0 online":                      "ethtool 破坏性自检",
		"ethtool --flash eth0 /tmp/fw.bin":            "ethtool 刷固件",
		// A5/A6
		"curl -s --json '{\"a\":1}' https://api.example.com": "curl --json POST",
		"curl -s -D /tmp/headers.txt https://example.com":    "curl 落响应头",
		"curl --trace /tmp/trace.txt https://example.com":    "curl trace 落盘",
		"curl -s --stderr /tmp/err.txt https://example.com":  "curl stderr 落盘",
		"journalctl --rotate":                                "journal 轮转",
		"journalctl --flush":                                 "journal 落盘刷新",
		"openssl x509 -in /tmp/c.pem -out /tmp/new.pem":      "openssl x509 落盘",
		"PATH=/tmp/x cat /etc/passwd":                        "PATH 劫持",
		"LD_PRELOAD=/tmp/evil.so cat /etc/passwd":            "LD_PRELOAD 劫持",
		"sudo LD_LIBRARY_PATH=/tmp/x redis-cli INFO":         "sudo LD_LIBRARY_PATH 劫持",
		"redis-cli -r -1 INFO":                               "redis 无限重复",
		// macOS 只读面的写/流式形态
		"top": "top 无 -l 交互流式",
		"launchctl kickstart -k system/com.apple.foo": "launchctl 重启",
		"launchctl bootout gui/501/com.foo":           "launchctl 卸载",
		"launchctl setenv FOO bar":                    "launchctl 写环境",
		"log stream --predicate 'process == \"x\"'":   "log 流式",
		"log show --style compact":                    "log show 无界",
		"log collect --last 1h":                       "log collect",
		"log erase --all":                             "log 清空",
		"diskutil eraseDisk APFS X disk2":             "diskutil 抹盘",
		"diskutil mount disk2":                        "diskutil 挂载",
		"pmset -a sleep 0":                            "pmset 写策略",
		"csrutil disable":                             "csrutil 关 SIP",
	}
	for _, cmd := range accepted {
		if err := validateReadonly(cmd); err != nil {
			t.Errorf("validateReadonly(%q) 应放行，got %v", cmd, err)
		}
	}
	for cmd, why := range rejected {
		if err := validateReadonly(cmd); err == nil {
			t.Errorf("validateReadonly(%q) 应拒绝（%s），got 放行", cmd, why)
		}
	}
}

// withExecSingle 注入假单命令执行器：返回预置 stdout，记录收到的脚本串。
func withExecSingle(t *testing.T, out string, err error) *string {
	t.Helper()
	got := new(string)
	prev := execSingleFn
	execSingleFn = func(_, script string, _ int) (string, error) {
		*got = script
		return out, err
	}
	t.Cleanup(func() { execSingleFn = prev })
	return got
}

func decodeRO(t *testing.T, text string) runReadonlyPayload {
	t.Helper()
	var p runReadonlyPayload
	if err := json.Unmarshal([]byte(text), &p); err != nil {
		t.Fatalf("非 RO 形态 JSON: %v\n%s", err, text)
	}
	return p
}

func TestReadonlyHandlerSuccess(t *testing.T) {
	script := withExecSingle(t, "used_memory:2G\nmaxmemory:4G\n\n__BQ_RC_0\n", nil)
	text, isErr := callTool(t, readonlyHandler(), map[string]any{
		"host": "localhost", "command": "redis-cli INFO memory",
	})
	if isErr {
		t.Fatalf("应非 isError: %s", text)
	}
	p := decodeRO(t, text)
	if p.Command != "redis-cli INFO memory" || p.Output != "used_memory:2G\nmaxmemory:4G" {
		t.Fatalf("command/output 不符: %+v", p)
	}
	if p.ExitCode == nil || *p.ExitCode != 0 {
		t.Fatalf("exit_code 应 0: %+v", p)
	}
	if p.TimedOut || p.Truncated {
		t.Fatalf("不应截断/超时: %+v", p)
	}
	// 后缀拼接形态：受审命令 + 组级 2>&1 合并 + 自有标记（重定向不在用户面；
	// } 前置换行保证组闭合词恒在命令位）
	want := "{ redis-cli INFO memory\n} 2>&1; __bqrc=$?; echo; echo __BQ_RC_$__bqrc"
	if *script != want {
		t.Fatalf("执行脚本形态不符:\n got %q\nwant %q", *script, want)
	}
}

func TestReadonlyHandlerRejectDoesNotExecute(t *testing.T) {
	script := withExecSingle(t, "should not run", nil)
	text, isErr := callTool(t, readonlyHandler(), map[string]any{
		"host": "localhost", "command": "redis-cli FLUSHALL",
	})
	if isErr {
		t.Fatalf("业务拒绝应 isError=false: %s", text)
	}
	if !strings.Contains(text, `"error"`) {
		t.Fatalf("应回错误 dict: %s", text)
	}
	if *script != "" {
		t.Fatalf("被拒命令不应触达执行器: %q", *script)
	}
}

func TestReadonlyHandlerNonZeroExit(t *testing.T) {
	withExecSingle(t, "some stdout\n\n__BQ_RC_127\n", nil)
	text, _ := callTool(t, readonlyHandler(), map[string]any{
		"host": "localhost", "command": "redis-cli INFO memory",
	})
	p := decodeRO(t, text)
	if p.ExitCode == nil || *p.ExitCode != 127 {
		t.Fatalf("exit_code 应 127: %+v", p)
	}
	if p.Output != "some stdout" {
		t.Fatalf("output 不符: %q", p.Output)
	}
}

func TestReadonlyHandlerMissingMarker(t *testing.T) {
	withExecSingle(t, "", nil) // 本地超时/被杀：无标记
	text, _ := callTool(t, readonlyHandler(), map[string]any{
		"host": "localhost", "command": "df -h",
	})
	p := decodeRO(t, text)
	if p.ExitCode != nil {
		t.Fatalf("无标记时 exit_code 应缺省: %+v", p)
	}
}

func TestReadonlyHandlerTimeout(t *testing.T) {
	withExecSingle(t, "", fmt.Errorf("SSH batch to h failed: %w", sshx.ErrExecTimeout))
	text, _ := callTool(t, readonlyHandler(), map[string]any{
		"host": "localhost", "command": "df -h", "timeout_seconds": "5",
	})
	p := decodeRO(t, text)
	if !p.TimedOut || p.Output != "" {
		t.Fatalf("应回 timed_out 空输出形态: %+v", p)
	}
}

// TestReadonlyHandlerTimeoutKeepsPartial 超时不再丢已收输出：部分结果随
// timed_out 形态回传（2026-10-02 深度优化轮契约）。
func TestReadonlyHandlerTimeoutKeepsPartial(t *testing.T) {
	withExecSingle(t, "load average: 2.1, 2.0, 1.9\nUser  System\n", fmt.Errorf("SSH batch to h failed: %w (partial output returned)", sshx.ErrExecTimeout))
	text, isErr := callTool(t, readonlyHandler(), map[string]any{
		"host": "localhost", "command": "vmstat 1 60", "timeout_seconds": "5",
	})
	if isErr {
		t.Fatalf("超时应回业务形态非 isError: %s", text)
	}
	p := decodeRO(t, text)
	if !p.TimedOut {
		t.Fatalf("应标 timed_out: %+v", p)
	}
	if p.ExitCode != nil {
		t.Fatalf("无标记时 exit_code 应缺省: %+v", p)
	}
	if !strings.Contains(p.Output, "load average") {
		t.Fatalf("部分输出应保留: %+v", p)
	}
}

// TestReadonlyHandlerNumericTimeout timeout_seconds 传数字形态（JSON number）
// 宽容收下——此前 GetString 只认 string，LLM 传 60 会静默回落 30。
func TestReadonlyHandlerNumericTimeout(t *testing.T) {
	var gotTimeout int
	prev := execSingleFn
	execSingleFn = func(_ string, _ string, timeoutSec int) (string, error) {
		gotTimeout = timeoutSec
		return "ok\n\n__BQ_RC_0\n", nil
	}
	t.Cleanup(func() { execSingleFn = prev })
	for _, tc := range []struct {
		raw  any
		want int
	}{
		{float64(45), 45},
		{int(60), 60},
		{"15", 15},
		{"3", 5},    // 低于下限钳 5
		{"999", 60}, // 高于上限钳 60
	} {
		text, _ := callTool(t, readonlyHandler(), map[string]any{
			"host": "localhost", "command": "df -h", "timeout_seconds": tc.raw,
		})
		if gotTimeout != tc.want {
			t.Fatalf("timeout_seconds=%v 应得 %d，got %d (%s)", tc.raw, tc.want, gotTimeout, text)
		}
	}
}

func TestReadonlyHandlerTruncation(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 600; i++ {
		b.WriteString("line-xxxxxxxxxxxx\n")
	}
	b.WriteString("__BQ_RC_0\n")
	withExecSingle(t, b.String(), nil)
	text, _ := callTool(t, readonlyHandler(), map[string]any{
		"host": "localhost", "command": "journalctl -u x --no-pager",
	})
	p := decodeRO(t, text)
	if !p.Truncated {
		t.Fatalf("应 truncated: %+v", p)
	}
	if got := len(strings.Split(p.Output, "\n")); got != maxOutLines {
		t.Fatalf("截断后应保 %d 行内容，got %d", maxOutLines, got)
	}
	if !strings.HasPrefix(p.Output, "line-") || strings.Contains(p.Output, "__BQ_RC_") {
		t.Fatalf("截断应保尾部且剥标记: %q…", p.Output[:40])
	}
}

func TestReadonlyHandlerBadTimeout(t *testing.T) {
	text, _ := callTool(t, readonlyHandler(), map[string]any{
		"host": "localhost", "command": "df -h", "timeout_seconds": "abc",
	})
	if !strings.Contains(text, "timeout_seconds") {
		t.Fatalf("应回 timeout_seconds 错误: %s", text)
	}
}

func TestTailCapBytes(t *testing.T) {
	// 行数 ≤400 但字节超限：按字节尾部截断并对齐行首——巨型单行（64KB 的 x）
	// 被视为半行整体丢弃，只保完整的尾部行。
	big := strings.Repeat("x", 64*1024) + "\ntail-line\n"
	got, truncated := tailCap(big)
	if !truncated {
		t.Fatal("应 truncated")
	}
	if got != "tail-line\n" {
		t.Fatalf("应对齐行首只保完整尾行, got %q", got)
	}
}

// ---- run_readonly_commands 批量形态 ----

func withExecMulti(t *testing.T, outs []string, err error) *[][]string {
	t.Helper()
	got := new([][]string)
	prev := execMultiFn
	execMultiFn = func(_ string, scripts []string, _ int) ([]string, error) {
		*got = append([][]string(nil), scripts)
		return outs, err
	}
	t.Cleanup(func() { execMultiFn = prev })
	return got
}

func TestReadonlyBatchHandler(t *testing.T) {
	got := withExecMulti(t, []string{"used:1G\n\n__BQ_RC_0\n", "no keys\n\n__BQ_RC_0\n"}, nil)
	text, isErr := callTool(t, readonlyBatchHandler(), map[string]any{
		"host":     "localhost",
		"commands": []any{"redis-cli INFO memory", "redis-cli DBSIZE"},
	})
	if isErr {
		t.Fatalf("应非 isError: %s", text)
	}
	var p struct {
		Results []runReadonlyPayload `json:"results"`
	}
	if err := json.Unmarshal([]byte(text), &p); err != nil || len(p.Results) != 2 {
		t.Fatalf("results 形态不符: %s", text)
	}
	if p.Results[0].Output != "used:1G" || p.Results[1].Output != "no keys" {
		t.Fatalf("逐命令输出不符: %+v", p.Results)
	}
	if p.Results[0].ExitCode == nil || *p.Results[0].ExitCode != 0 {
		t.Fatalf("逐命令 exit_code 应 0: %+v", p.Results)
	}
	if len(*got) != 1 || len((*got)[0]) != 2 {
		t.Fatalf("应单连接整批执行 2 条: %v", *got)
	}
	if want := "{ redis-cli INFO memory\n} 2>&1; __bqrc=$?; echo; echo __BQ_RC_$__bqrc"; (*got)[0][0] != want {
		t.Fatalf("脚本形态不符: %q", (*got)[0][0])
	}
}

func TestReadonlyBatchRejectCarriesIndex(t *testing.T) {
	withExecMulti(t, nil, nil)
	text, isErr := callTool(t, readonlyBatchHandler(), map[string]any{
		"host":     "localhost",
		"commands": []any{"df -h", "rm -rf /"},
	})
	if isErr {
		t.Fatalf("业务拒绝应 isError=false: %s", text)
	}
	if !strings.Contains(text, "commands[1]") || !strings.Contains(text, `"error"`) {
		t.Fatalf("应带序号拒绝: %s", text)
	}
}

func TestReadonlyBatchSizeLimit(t *testing.T) {
	eleven := make([]any, 11)
	for i := range eleven {
		eleven[i] = "df -h"
	}
	text, _ := callTool(t, readonlyBatchHandler(), map[string]any{"host": "localhost", "commands": eleven})
	if !strings.Contains(text, "1-10") {
		t.Fatalf("应拒超上限: %s", text)
	}
}

// TestReadonlyBatchTimeout 整批超时不再整体报错：已收部分照常切分回传，
// 无标记（未完成）条目逐条标 timed_out（2026-10-02 深度优化轮契约）。
func TestReadonlyBatchTimeout(t *testing.T) {
	withExecMulti(t, []string{"used:1G\n\n__BQ_RC_0\n", "load: 2.1\n"}, fmt.Errorf("SSH batch to h failed: %w (partial output returned)", sshx.ErrExecTimeout))
	text, isErr := callTool(t, readonlyBatchHandler(), map[string]any{
		"host": "localhost", "commands": []any{"redis-cli DBSIZE", "vmstat 1 60"},
	})
	if isErr {
		t.Fatalf("超时应回业务形态非 isError: %s", text)
	}
	var p struct {
		Results []runReadonlyPayload `json:"results"`
	}
	if err := json.Unmarshal([]byte(text), &p); err != nil || len(p.Results) != 2 {
		t.Fatalf("results 形态不符: %s", text)
	}
	r0, r1 := p.Results[0], p.Results[1]
	if r0.TimedOut || r0.ExitCode == nil || *r0.ExitCode != 0 {
		t.Fatalf("已完成条目应正常: %+v", r0)
	}
	if !r1.TimedOut || r1.ExitCode != nil || !strings.Contains(r1.Output, "load: 2.1") {
		t.Fatalf("未完成条目应标 timed_out 且保部分输出: %+v", r1)
	}
}

// ---- Secret 材料面与证书面守卫（2026-10-02 安加固）----

func TestKubectlSecretsRejected(t *testing.T) {
	for _, cmd := range []string{
		"kubectl get secrets -A",
		"kubectl get secret db-cred -o yaml",
		"kubectl describe secret db-cred",
		"kubectl -n prod get secrets",
		"kubectl get pods", // 对照：非 secret 资源照常放行
	} {
		err := validateReadonly(cmd)
		if strings.Contains(cmd, "secret") && err == nil {
			t.Errorf("%q 应拒（secret 材料面）", cmd)
		}
		if !strings.Contains(cmd, "secret") && err != nil {
			t.Errorf("%q 应放行: %v", cmd, err)
		}
	}
}

func TestKubectlConfigViewRawRejected(t *testing.T) {
	if err := validateReadonly("kubectl config view --raw -o json"); err == nil {
		t.Fatal("config view --raw 应拒（吐客户端证书/密钥）")
	}
	if err := validateReadonly("kubectl config view"); err != nil {
		t.Fatalf("config view 应放行: %v", err)
	}
}

func TestKubectlSecretsBehindValueFlag(t *testing.T) {
	if err := validateReadonly("kubectl get -n prod secrets"); err == nil {
		t.Fatal("-n prod secrets 应拒（值接旗标后资源词不得漏判）")
	}
}

// TestBuildReadonlyScriptRealShellExitCode 真 shell 回归（2026-10-10 假 RC=0 实弹
// 的盲区补位）：单测桩自造 marker 串，照不见「空行 echo 重置 $?」的 shell 语义——
// 本机直接跑 sh 断言 parseRCMarker 还原真实退出码（成功/失败/管道末段契约三形态）。
func TestBuildReadonlyScriptRealShellExitCode(t *testing.T) {
	cases := []struct {
		cmd  string
		want int
	}{
		{"true", 0},
		{"false", 1},
		{"sh -c 'exit 32'", 32},
		{"ls /nonexistent-xyz | head -1", 0}, // 管道=末段退出码（POSIX 无 pipefail 契约）
	}
	for _, c := range cases {
		out, err := exec.Command("/bin/sh", "-c", buildReadonlyScript(c.cmd)).CombinedOutput()
		if err != nil {
			t.Fatalf("wrapper 自身应恒零退（末尾 echo）: %v (%s)", err, out)
		}
		rc, body := parseRCMarker(string(out))
		if rc == nil || *rc != c.want {
			t.Errorf("cmd=%q: RC = %v, want %d (body=%q)", c.cmd, rc, c.want, body)
		}
		if strings.Contains(body, rcMarker) {
			t.Errorf("cmd=%q: marker 应被剥离: %q", c.cmd, body)
		}
	}
}
