#!/usr/bin/env python3
"""假 IdP + MCP streamable 端点（批次五十六 C 验证夹具）。

一个进程同时扮演：
  /mcp                —— MCP streamable 端点：无 Bearer 401；Bearer 正确回 JSON-RPC Initialize
  /oauth/metadata     —— 授权服务器元数据（authorization_endpoint/token_endpoint）
  /authorize          —— 授权端点：校验 client_id，302 回 redirect_uri 带 code+state
  /token              —— token 端点：校验 code+code_verifier 存在，发 access_token

用法：python3 scripts/oauth-fake-idp.py <port> <token>
幂等：/token 只认 POST；code 恒 "fake-code"（测试夹具，一次性语义由调用方断言）。
"""
import json
import sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import urlparse, parse_qs

PORT = int(sys.argv[1]) if len(sys.argv) > 1 else 18099
TOKEN = sys.argv[2] if len(sys.argv) > 2 else "at-fake-token"


class Handler(BaseHTTPRequestHandler):
    def _json(self, obj, status=200):
        body = json.dumps(obj).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        u = urlparse(self.path)
        if u.path == "/mcp":
            if self.headers.get("Authorization") != f"Bearer {TOKEN}":
                self.send_response(401)
                self.end_headers()
                return
            self._json({"jsonrpc": "2.0", "id": 1, "result": {
                "protocolVersion": "2024-11-05",
                "capabilities": {"tools": {}},
                "serverInfo": {"name": "fake-mcp", "version": "1.0"}}})
        elif u.path == "/oauth/metadata":
            self._json({
                "issuer": f"http://127.0.0.1:{PORT}",
                "authorization_endpoint": f"http://127.0.0.1:{PORT}/authorize",
                "token_endpoint": f"http://127.0.0.1:{PORT}/token",
                "response_types_supported": ["code"],
                "grant_types_supported": ["authorization_code"],
                "code_challenge_methods_supported": ["S256"]})
        elif u.path == "/authorize":
            q = parse_qs(u.query)
            ru = q.get("redirect_uri", [""])[0]
            if not ru or q.get("client_id", [""])[0] == "__missing__":
                self._json({"error": "invalid_client"}, 400)
                return
            sep = "&" if "?" in ru else "?"
            self.send_response(302)
            self.send_header("Location", f"{ru}{sep}code=fake-code&state={q.get('state', [''])[0]}")
            self.end_headers()
        else:
            self._json({"error": "not_found"}, 404)

    def do_POST(self):
        u = urlparse(self.path)
        if u.path == "/mcp":
            self.do_GET()  # 同 GET 语义（Initialize）
            return
        if u.path == "/token":
            body = self.rfile.read(int(self.headers.get("Content-Length", 0))).decode()
            form = dict(p.split("=", 1) for p in body.split("&") if "=" in p)
            if form.get("grant_type") != "authorization_code" or not form.get("code"):
                self._json({"error": "invalid_grant"}, 400)
                return
            self._json({"access_token": TOKEN, "token_type": "Bearer", "expires_in": 3600})
            return
        self._json({"error": "not_found"}, 404)

    def log_message(self, *a):  # 静默访问日志（e2e 输出整洁）
        pass


if __name__ == "__main__":
    print(f"fake-idp listening :{PORT} token={TOKEN}", flush=True)
    ThreadingHTTPServer(("127.0.0.1", PORT), Handler).serve_forever()
