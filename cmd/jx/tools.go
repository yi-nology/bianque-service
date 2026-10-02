// jx 工具类子命令（自 main.go 大 switch 拆出）：多行字面替换 / stdio MCP 客户端 /
// 常驻假 JSON 上游（e2e 夹具）。
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"strings"
)

func cmdReplace() {
	// replace <in> <out> <oldfile> <newfile>：多行字面替换，count(old)≠1 即报错
	if len(os.Args) != 6 {
		die("replace <in> <out> <oldfile> <newfile>")
	}
	in, err1 := os.ReadFile(os.Args[2])
	oldd, err2 := os.ReadFile(os.Args[4])
	newd, err3 := os.ReadFile(os.Args[5])
	if err1 != nil || err2 != nil || err3 != nil {
		die("读文件失败: %v %v %v", err1, err2, err3)
	}
	src, old, rep := string(in), string(oldd), string(newd)
	if c := strings.Count(src, old); c != 1 {
		die("锚点出现 %d 次（须恰 1）：config 形态漂移", c)
	}
	if err := os.WriteFile(os.Args[3], []byte(strings.Replace(src, old, rep, 1)), 0o644); err != nil {
		die("写 %s: %v", os.Args[3], err)
	}
}

func cmdMcpcall() {
	// mcpcall BIN [ENV=v…] -- tool argsJSON [tool argsJSON…]：stdio MCP 客户端，
	// 逐调用打印 JSON-RPC 响应行（按调用顺序）。返回码：任一调用出错退出 1。
	args := os.Args[2:]
	sep := indexOfArg(args, "--")
	if sep < 1 {
		die("mcpcall BIN [ENV=v…] -- tool argsJSON…")
	}
	bin, envs, calls := args[0], args[1:sep], args[sep+1:]
	argv := []string{bin}
	for _, a := range envs {
		if !strings.Contains(a, "=") {
			argv = append(argv, a) // 子命令（如 bianque-tools datasources）
			continue
		}
	}
	// envs 里非 k=v 的即子命令（至多一个）
	filtered := envs[:0]
	subDone := false
	for _, a := range envs {
		if !strings.Contains(a, "=") && !subDone {
			subDone = true
			continue
		}
		filtered = append(filtered, a)
	}
	envs = filtered
	_ = argv
	if len(calls) == 0 || len(calls)%2 != 0 {
		die("调用须成对：tool argsJSON")
	}
	cmd := exec.Command(bin, argv[1:]...)
	cmd.Env = append([]string{"PATH=/usr/bin:/bin"}, envs...)
	stdin, err1 := cmd.StdinPipe()
	stdout, err2 := cmd.StdoutPipe()
	if err1 != nil || err2 != nil {
		die("管道失败: %v %v", err1, err2)
	}
	if err := cmd.Start(); err != nil {
		die("起 %s: %v", bin, err)
	}
	w := bufio.NewWriter(stdin)
	send := func(o map[string]any) {
		b, _ := json.Marshal(o)
		fmt.Fprintf(w, "%s\n", b)
		_ = w.Flush()
	}
	send(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{
		"protocolVersion": "2024-11-05", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "jx", "version": "0"}}})
	send(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	br := bufio.NewReaderSize(stdout, 4<<20)
	readResp := func() string {
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				return ""
			}
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "{") {
				return line
			}
		}
	}
	_ = readResp() // initialize 响应（结果不消费）
	failN := 0
	for i := 0; i+1 < len(calls); i += 2 {
		var argsv any
		if err := json.Unmarshal([]byte(calls[i+1]), &argsv); err != nil {
			die("args 非 JSON: %v", err)
		}
		send(map[string]any{"jsonrpc": "2.0", "id": i/2 + 2, "method": "tools/call",
			"params": map[string]any{"name": calls[i], "arguments": argsv}})
		resp := readResp()
		if resp == "" {
			resp = `{"error":"no response"}`
			failN++
		}
		if strings.Contains(resp, `"isError":true`) || strings.Contains(resp, `"error"`) {
			failN++
		}
		fmt.Println(resp)
	}
	_ = stdin.Close()
	_ = cmd.Wait()
	if failN > 0 {
		os.Exit(1)
	}
}

func cmdServejson() {
	// servejson PORT path=file [path=file…]：常驻假上游（任意 GET 按路径回固定
	// JSON 文件内容；路径前缀匹配）。e2e 假 Prometheus/Loki/ES 用。
	if len(os.Args) < 4 {
		die("servejson PORT path=file…")
	}
	port := os.Args[2]
	type route struct{ prefix, file string }
	var routes []route
	for _, kv := range os.Args[3:] {
		parts := strings.SplitN(kv, "=", 2)
		if len(parts) != 2 {
			die("路由形态 path=file: %q", kv)
		}
		routes = append(routes, route{parts[0], parts[1]})
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		for _, rt := range routes {
			hit := strings.HasPrefix(r.URL.Path, rt.prefix)
			if strings.HasPrefix(rt.prefix, "~") {
				hit = strings.Contains(r.URL.Path, rt.prefix[1:])
			}
			if hit {
				body, err := os.ReadFile(rt.file)
				if err != nil {
					w.WriteHeader(500)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write(body)
				return
			}
		}
		w.WriteHeader(404)
	})
	log.Fatalf("servejson: %v", http.ListenAndServe("127.0.0.1:"+port, mux))
}
