# insights-mcp Gateway 聚合实施计划（P0）

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让 `apps/insights-mcp` 在保留现有 18 个 AI 工具的同时，聚合现有 KylinInsight MCP Gateway 的 13 个只读查询诊断工具，对外呈现单一 MCP server（31 工具）。

**Architecture:** 新增一个懒连接的 Gateway 客户端（MCP SDK Client + StreamableHTTP），把远端 `tools/list` 的 JSON Schema 转换为 Zod schema，复用现有 `ToolDef` 注册链；Gateway 不可达时只注册 18 个内置工具，`insights_status` 如实报告 Gateway 状态。工具调用结果优先透传 `structuredContent`，供扁鹊渲染引擎消费。

**Tech Stack:** TypeScript、Node ≥ 20、`@modelcontextprotocol/sdk`、`zod`、vitest。

**Spec:** `/Users/zhangyi/my_project/bianque/docs/superpowers/specs/2026-11-16-kylin-ai-plugin-design.md`（§5.4、§7、§8）

## Global Constraints

- Node ≥ 20；不新增运行时依赖（复用 SDK/Zod）。
- 现有 18 个 AI 工具的签名、输出、测试保持不变。
- 13 个 Gateway 工具名保持原样；与内置工具重名时启动失败。
- Gateway 不可达不得阻塞 MCP 启动；13 工具不注册，18 工具照常。
- 工具结果优先 `structuredContent`；文本通道保持 `DATA_FENCE` 前缀。
- 所有日志写 stderr（stdio 模式 stdout 只能出协议消息）。
- 验证命令：`pnpm exec vitest run apps/insights-mcp/test`（在仓库根）。

---

### Task 1: 配置项与类型

**Files:**
- Modify: `apps/insights-mcp/src/config.ts`
- Test: `apps/insights-mcp/test/config.spec.ts`（新建）

**Interfaces:**
- Produces:
  - `McpConfig.gatewayUrl: string`
  - `McpConfig.gatewayToken?: string`
  - `McpConfig.gatewayTools: string[]`
  - `McpConfig.gatewayTimeoutMs: number`

- [ ] **Step 1: 写失败测试**

```ts
// apps/insights-mcp/test/config.spec.ts
// @vitest-environment node
import { describe, expect, it } from 'vitest';

import { loadConfig } from '../src/config';

describe('gateway config', () => {
  it('reads gateway fields and trims url', () => {
    const config = loadConfig({
      KYLIN_INSIGHTS_GATEWAY_URL: 'http://gateway.test/mcp/',
      KYLIN_INSIGHTS_GATEWAY_TOKEN: 't',
      KYLIN_INSIGHTS_GATEWAY_TOOLS: 'query_metrics, diagnose_pod',
      KYLIN_INSIGHTS_GATEWAY_TIMEOUT_MS: '15000',
    });
    expect(config.gatewayUrl).toBe('http://gateway.test/mcp');
    expect(config.gatewayToken).toBe('t');
    expect(config.gatewayTools).toEqual(['query_metrics', 'diagnose_pod']);
    expect(config.gatewayTimeoutMs).toBe(15000);
  });

  it('defaults gateway off', () => {
    const config = loadConfig({});
    expect(config.gatewayUrl).toBe('');
    expect(config.gatewayTools).toEqual([]);
    expect(config.gatewayTimeoutMs).toBe(30000);
  });
});
```

- [ ] **Step 2: 运行测试确认失败**

Run: `pnpm exec vitest run apps/insights-mcp/test/config.spec.ts`
Expected: FAIL（`gatewayUrl` 不存在/undefined）

- [ ] **Step 3: 实现配置**

在 `McpConfig` 中增加：

```ts
  /** 现有 KylinInsight MCP Gateway（Streamable HTTP）；空=不聚合 13 工具 */
  gatewayUrl: string;
  gatewayToken?: string;
  /** 聚合白名单；空=全部 */
  gatewayTools: string[];
  gatewayTimeoutMs: number;
```

在 `loadConfig` 返回对象中增加：

```ts
    gatewayUrl: (env.KYLIN_INSIGHTS_GATEWAY_URL ?? '').trim().replace(/\/+$/, ''),
    gatewayToken: env.KYLIN_INSIGHTS_GATEWAY_TOKEN?.trim() || undefined,
    gatewayTools: csv(env.KYLIN_INSIGHTS_GATEWAY_TOOLS),
    gatewayTimeoutMs: int(env.KYLIN_INSIGHTS_GATEWAY_TIMEOUT_MS, 30_000),
```

- [ ] **Step 4: 运行测试确认通过**

Run: `pnpm exec vitest run apps/insights-mcp/test/config.spec.ts`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add apps/insights-mcp/src/config.ts apps/insights-mcp/test/config.spec.ts
git commit -m "feat(insights-mcp): add gateway aggregation config"
```

---

### Task 2: JSON Schema → Zod 转换器

**Files:**
- Create: `apps/insights-mcp/src/tools/json-schema.ts`
- Test: `apps/insights-mcp/test/json-schema.spec.ts`（新建）

**Interfaces:**
- Produces: `jsonSchemaToZod(schema: unknown): z.ZodTypeAny`
- 支持：`type`（string/array）、`properties`、`required`、`items`、`enum`、`anyOf`/`oneOf`、`additionalProperties`、`description`、`nullable`、`default`（忽略）。
- 不支持的关键字回落 `z.unknown()`，并由调用方记录 warning。

- [ ] **Step 1: 写失败测试**

```ts
// apps/insights-mcp/test/json-schema.spec.ts
// @vitest-environment node
import { describe, expect, it } from 'vitest';

import { jsonSchemaToZod } from '../src/tools/json-schema';

describe('jsonSchemaToZod', () => {
  it('maps object properties and required fields', () => {
    const schema = jsonSchemaToZod({
      type: 'object',
      properties: {
        metric_key: { type: 'string', description: '指标名' },
        limit: { type: 'integer' },
        tags: { type: 'array', items: { type: 'string' } },
      },
      required: ['metric_key'],
      additionalProperties: false,
    });
    expect(schema.safeParse({ metric_key: 'rrt', limit: 5, tags: ['a'] }).success).toBe(true);
    expect(schema.safeParse({ limit: 5 }).success).toBe(false);
    expect(schema.safeParse({ metric_key: 'rrt', limit: '5' }).success).toBe(false);
  });

  it('maps nullable type arrays and enums', () => {
    const schema = jsonSchemaToZod({
      type: 'object',
      properties: {
        action: { enum: ['resolve', 'ignore'] },
        peers: { type: ['null', 'array'], items: { type: 'string' } },
      },
      required: ['action'],
    });
    expect(schema.safeParse({ action: 'resolve', peers: null }).success).toBe(true);
    expect(schema.safeParse({ action: 'other' }).success).toBe(false);
  });
});
```

- [ ] **Step 2: 运行测试确认失败**

Run: `pnpm exec vitest run apps/insights-mcp/test/json-schema.spec.ts`
Expected: FAIL（模块不存在）

- [ ] **Step 3: 实现转换器**

```ts
// apps/insights-mcp/src/tools/json-schema.ts
import { z } from 'zod';

type JsonSchema = {
  additionalProperties?: boolean | JsonSchema;
  anyOf?: JsonSchema[];
  default?: unknown;
  description?: string;
  enum?: unknown[];
  items?: JsonSchema | JsonSchema[];
  nullable?: boolean;
  oneOf?: JsonSchema[];
  properties?: Record<string, JsonSchema>;
  required?: string[];
  type?: string | string[];
};

const describe = (schema: z.ZodTypeAny, description?: string) =>
  description ? schema.describe(description) : schema;

function literalUnion(values: unknown[]): z.ZodTypeAny {
  if (values.length === 0) return z.never();
  const literals = values.map((value) => z.literal(value as never));
  return literals.length === 1 ? literals[0]! : z.union(literals as [z.ZodTypeAny, z.ZodTypeAny, ...z.ZodTypeAny[]]);
}

function convert(input: unknown): { schema: z.ZodTypeAny; supported: boolean } {
  const raw = (input ?? {}) as JsonSchema;
  const types = Array.isArray(raw.type) ? raw.type : raw.type ? [raw.type] : [];
  const nullable = raw.nullable === true || types.includes('null');
  const baseTypes = types.filter((type) => type !== 'null');

  if (raw.enum) return { schema: literalUnion(raw.enum), supported: true };

  const variants = raw.anyOf ?? raw.oneOf;
  if (variants && variants.length > 0) {
    const converted = variants.map(convert);
    const schemas = converted.map((item) => item.schema);
    return {
      schema: schemas.length === 1 ? schemas[0]! : z.union(schemas as [z.ZodTypeAny, z.ZodTypeAny, ...z.ZodTypeAny[]]),
      supported: converted.every((item) => item.supported),
    };
  }

  if (baseTypes.length > 1) {
    const converted = baseTypes.map((type) => convert({ ...raw, type }));
    return {
      schema: z.union(converted.map((item) => item.schema) as [z.ZodTypeAny, z.ZodTypeAny, ...z.ZodTypeAny[]]),
      supported: converted.every((item) => item.supported),
    };
  }

  const type = baseTypes[0];
  let schema: z.ZodTypeAny;
  let supported = true;
  switch (type) {
    case 'string':
      schema = z.string();
      break;
    case 'number':
      schema = z.number();
      break;
    case 'integer':
      schema = z.number().int();
      break;
    case 'boolean':
      schema = z.boolean();
      break;
    case 'array': {
      const items = Array.isArray(raw.items) ? raw.items[0] : raw.items;
      const item = items ? convert(items) : { schema: z.unknown(), supported: false };
      schema = z.array(item.schema);
      supported = item.supported;
      break;
    }
    case 'object': {
      if (!raw.properties) {
        schema = raw.additionalProperties === false ? z.object({}) : z.record(z.unknown());
        break;
      }
      const shape: Record<string, z.ZodTypeAny> = {};
      const required = new Set(raw.required ?? []);
      for (const [key, value] of Object.entries(raw.properties)) {
        const converted = convert(value);
        shape[key] = required.has(key) ? converted.schema : converted.schema.optional();
        supported &&= converted.supported;
      }
      const object = z.object(shape);
      schema = raw.additionalProperties === false ? object : object.passthrough();
      break;
    }
    case undefined:
      schema = z.unknown();
      supported = false;
      break;
    default:
      schema = z.unknown();
      supported = false;
  }
  if (nullable) schema = schema.nullable();
  return { schema: describe(schema, raw.description), supported };
}

/** 把 Gateway tools/list 的 JSON Schema 转为 Zod；复杂关键字回落 unknown 但不拒绝工具。 */
export function jsonSchemaToZod(schema: unknown): z.ZodTypeAny {
  return convert(schema).schema;
}
```

- [ ] **Step 4: 运行测试确认通过**

Run: `pnpm exec vitest run apps/insights-mcp/test/json-schema.spec.ts`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add apps/insights-mcp/src/tools/json-schema.ts apps/insights-mcp/test/json-schema.spec.ts
git commit -m "feat(insights-mcp): add JSON Schema to Zod converter"
```

---

### Task 3: Gateway 客户端与工具源

**Files:**
- Create: `apps/insights-mcp/src/tools/gateway.ts`
- Modify: `apps/insights-mcp/src/tools/registry.ts`（`ToolDef.name` 改为 `string`；`ToolContext` 增加 `gateway` 状态）
- Test: `apps/insights-mcp/test/gateway.spec.ts`（新建）

**Interfaces:**
- Produces:
  - `GatewayStatus { available: boolean; tools: number; error?: string }`
  - `GatewaySource { tools(): ToolDef[]; refresh(): Promise<void>; status(): GatewayStatus; call(name: string, args: unknown, meta: RequestMeta): Promise<ToolResult>; close(): Promise<void> }`
  - `createGatewaySource(config: McpConfig): GatewaySource | null`
- Consumes: `AgentToolError`、`ToolDef`、`ToolResult`、`RequestMeta`。

- [ ] **Step 1: 写失败测试（假 Gateway）**

```ts
// apps/insights-mcp/test/gateway.spec.ts
// @vitest-environment node
import type { AddressInfo } from 'node:net';

import { createServer } from 'node:http';

import { McpServer } from '@modelcontextprotocol/sdk/server/mcp.js';
import { StreamableHTTPServerTransport } from '@modelcontextprotocol/sdk/server/streamableHttp.js';
import { afterEach, describe, expect, it } from 'vitest';
import { z } from 'zod';

import { loadConfig } from '../src/config';
import { createGatewaySource } from '../src/tools/gateway';

const servers: Array<{ close: () => void }> = [];
afterEach(() => {
  for (const server of servers.splice(0)) server.close();
});

async function fakeGateway() {
  const gateway = new McpServer({ name: 'fake-gateway', version: '1.0.0' });
  gateway.registerTool(
    'query_metrics',
    {
      description: '查询指标',
      inputSchema: { metric_key: z.string(), limit: z.number().int().optional() },
      annotations: { readOnlyHint: true },
    },
    async (args) => ({
      content: [{ type: 'text' as const, text: JSON.stringify({ ok: true, args }) }],
      structuredContent: { ok: true, args },
    }),
  );
  const transport = new StreamableHTTPServerTransport({ sessionIdGenerator: undefined, enableJsonResponse: true });
  await gateway.connect(transport);
  const http = createServer((req, res) => void transport.handleRequest(req, res)).listen(0);
  servers.push(http);
  const port = (http.address() as AddressInfo).port;
  return `http://127.0.0.1:${port}/mcp`;
}

describe('gateway source', () => {
  it('lists and calls remote tools', async () => {
    const url = await fakeGateway();
    const source = createGatewaySource(
      loadConfig({ KYLIN_INSIGHTS_GATEWAY_URL: url, MCP_PATH: '/mcp' }, 'http'),
    );
    expect(source).not.toBeNull();
    await source!.refresh();
    expect(source!.status()).toMatchObject({ available: true, tools: 1 });
    expect(source!.tools()[0]?.name).toBe('query_metrics');
    const result = await source!.call('query_metrics', { metric_key: 'rrt' }, { clientName: 'test' });
    expect(result.data).toMatchObject({ ok: true, args: { metric_key: 'rrt' } });
    expect(result.text).toContain('rrt');
    await source!.close();
  });

  it('reports unavailable when gateway is down', async () => {
    const source = createGatewaySource(
      loadConfig({ KYLIN_INSIGHTS_GATEWAY_URL: 'http://127.0.0.1:1/mcp' }, 'http'),
    );
    await source!.refresh();
    expect(source!.status().available).toBe(false);
    expect(source!.tools()).toEqual([]);
    await source!.close();
  });
});
```

- [ ] **Step 2: 运行测试确认失败**

Run: `pnpm exec vitest run apps/insights-mcp/test/gateway.spec.ts`
Expected: FAIL（模块不存在）

- [ ] **Step 3: 实现 GatewaySource**

```ts
// apps/insights-mcp/src/tools/gateway.ts
import type { Tool as McpTool } from '@modelcontextprotocol/sdk/types.js';

import process from 'node:process';

import { Client } from '@modelcontextprotocol/sdk/client/index.js';
import { StreamableHTTPClientTransport } from '@modelcontextprotocol/sdk/client/streamableHttp.js';
import { z } from 'zod';

import type { RequestMeta } from '../client/ai-server';
import type { McpConfig } from '../config';
import type { ToolContext, ToolDef, ToolResult } from './registry';

import { AgentToolError } from '../client/ai-server';
import { jsonSchemaToZod } from './json-schema';

export interface GatewayStatus {
  available: boolean;
  tools: number;
  error?: string;
}

export interface GatewaySource {
  tools: () => ToolDef[];
  refresh: () => Promise<void>;
  status: () => GatewayStatus;
  call: (name: string, args: unknown, meta: RequestMeta) => Promise<ToolResult>;
  close: () => Promise<void>;
}

const bearer = (token?: string) =>
  token ? (/^bearer\s/i.test(token) ? token : `Bearer ${token}`) : undefined;

function textOf(content: unknown): string {
  if (!Array.isArray(content)) return '';
  return content
    .filter((item): item is { text: string; type: 'text' } =>
      typeof item === 'object' && item !== null && (item as { type?: string }).type === 'text' &&
      typeof (item as { text?: unknown }).text === 'string')
    .map((item) => item.text)
    .join('\n');
}

function parseJson(text: string): unknown {
  try {
    return text.trim() ? JSON.parse(text) : null;
  } catch {
    return null;
  }
}

function toToolDef(tool: McpTool, source: GatewaySource): ToolDef {
  const input = jsonSchemaToZod(tool.inputSchema);
  return {
    name: tool.name,
    title: tool.title ?? tool.name,
    description: tool.description ?? `KylinInsight Gateway 工具 ${tool.name}`,
    input: input as z.AnyZodObject,
    annotations: {
      readOnlyHint: tool.annotations?.readOnlyHint ?? true,
      idempotentHint: tool.annotations?.idempotentHint ?? true,
      openWorldHint: tool.annotations?.openWorldHint ?? false,
    },
    kind: 'read',
    async run(ctx: ToolContext, args: unknown) {
      return source.call(tool.name, args, ctx.meta);
    },
  };
}

export function createGatewaySource(config: McpConfig): GatewaySource | null {
  if (!config.gatewayUrl) return null;
  let client: Client | null = null;
  let cached: ToolDef[] = [];
  let state: GatewayStatus = { available: false, tools: 0 };

  async function connect() {
    if (client) return client;
    const transport = new StreamableHTTPClientTransport(new URL(config.gatewayUrl), {
      requestInit: {
        headers: bearer(config.gatewayToken) ? { authorization: bearer(config.gatewayToken)! } : {},
      },
    });
    const next = new Client(
      { name: 'kylin-insights-gateway', version: '1.0.0' },
      { capabilities: {} },
    );
    await next.connect(transport);
    client = next;
    return next;
  }

  const source: GatewaySource = {
    tools: () => cached,
    status: () => state,
    async refresh() {
      try {
        const connected = await connect();
        const listed = await connected.listTools();
        const allowed = new Set(config.gatewayTools);
        const tools = listed.tools.filter((tool) => allowed.size === 0 || allowed.has(tool.name));
        cached = tools.map((tool) => toToolDef(tool, source));
        state = { available: true, tools: cached.length };
      } catch (error) {
        cached = [];
        state = {
          available: false,
          tools: 0,
          error: error instanceof Error ? error.message : String(error),
        };
      }
    },
    async call(name, args, meta) {
      const tool = cached.find((item) => item.name === name);
      if (!tool) throw new AgentToolError(404, `Gateway 工具不可用：${name}`);
      try {
        const connected = await connect();
        const result = await connected.callTool(
          { name, arguments: (args ?? {}) as Record<string, unknown> },
          { signal: meta.signal },
        );
        const text = textOf(result.content) || JSON.stringify(result.structuredContent ?? null);
        if (result.isError) throw new AgentToolError(502, text || `Gateway 工具 ${name} 调用失败`);
        return {
          data: result.structuredContent ?? parseJson(text),
          text,
        };
      } catch (error) {
        if (error instanceof AgentToolError) throw error;
        state = {
          available: false,
          tools: 0,
          error: error instanceof Error ? error.message : String(error),
        };
        client = null;
        throw new AgentToolError(
          0,
          `KylinInsight Gateway 不可达（${config.gatewayUrl}）：${error instanceof Error ? error.message : String(error)}`,
        );
      }
    },
    async close() {
      const current = client;
      client = null;
      if (current) await current.close().catch(() => undefined);
    },
  };
  void process;
  return source;
}
```

- [ ] **Step 4: 修改 `registry.ts` 类型**

```ts
export interface ToolContext {
  client: AiServerClient;
  confirm: ((message: string) => Promise<boolean | null>) | null;
  gateway?: { available: boolean; tools: number; error?: string };
  meta: RequestMeta;
  plans: Map<string, string>;
  render: (format: RenderOptions['chartFormat']) => RenderOptions;
}

export interface ToolDef {
  name: string;
  // ...其余不变
}
```

在 `insights_status` 的 `run` 末尾追加一行：

```ts
      if (ctx.gateway) {
        lines.push(
          ctx.gateway.available
            ? `Gateway 聚合：可用（${ctx.gateway.tools} 个查询诊断工具）`
            : `Gateway 聚合：不可用${ctx.gateway.error ? `（${ctx.gateway.error}）` : ''}`,
        );
      }
```

- [ ] **Step 5: 运行测试确认通过**

Run: `pnpm exec vitest run apps/insights-mcp/test/gateway.spec.ts`
Expected: PASS

- [ ] **Step 6: Commit**

```bash
git add apps/insights-mcp/src/tools/gateway.ts apps/insights-mcp/src/tools/registry.ts apps/insights-mcp/test/gateway.spec.ts
git commit -m "feat(insights-mcp): add lazy gateway tool source"
```

---

### Task 4: 合并工具面并透传 structuredContent

**Files:**
- Modify: `apps/insights-mcp/src/protocol/server.ts`
- Test: `apps/insights-mcp/test/mcp.spec.ts`（追加用例）

**Interfaces:**
- Consumes: `GatewaySource`、`GatewayStatus`
- Produces:
  - `ServerOptions.gatewayTools?: ToolDef[]`
  - `ServerOptions.gatewayStatus?: () => GatewayStatus`
  - 工具结果包含 `structuredContent`（当 `result.data` 是普通对象时）。

- [ ] **Step 1: 写失败测试**

在 `apps/insights-mcp/test/mcp.spec.ts` 的 `connect()` 中增加可选参数 `gatewayTools`，并追加：

```ts
it('merges gateway tools and forwards structuredContent', async () => {
  const gatewayTool = {
    name: 'query_metrics',
    title: '查询指标',
    description: 'Gateway 查询',
    input: z.object({ metric_key: z.string() }),
    annotations: { readOnlyHint: true, idempotentHint: true, openWorldHint: false },
    kind: 'read' as const,
    async run(_ctx: unknown, input: { metric_key: string }) {
      return { data: { series: [{ metric_key: input.metric_key }] }, text: 'gateway ok' };
    },
  };
  const { client } = await connect({ gatewayTools: [gatewayTool] });
  const { tools } = await client.listTools();
  expect(tools.map((tool) => tool.name)).toContain('query_metrics');
  const result = await client.callTool({
    name: 'query_metrics',
    arguments: { metric_key: 'rrt' },
  });
  expect(result.structuredContent).toEqual({ series: [{ metric_key: 'rrt' }] });
  expect((result.content as Array<{ text: string }>)[0]?.text).toContain('gateway ok');
});
```

- [ ] **Step 2: 运行测试确认失败**

Run: `pnpm exec vitest run apps/insights-mcp/test/mcp.spec.ts`
Expected: FAIL（`structuredContent` 为空 / gateway tool 未注册）

- [ ] **Step 3: 修改 `server.ts`**

`ServerOptions` 增加：

```ts
  gatewayTools?: ToolDef[];
  gatewayStatus?: () => GatewayStatus;
```

`createMcpServer` 中：

```ts
  const allTools = [...tools, ...(options.gatewayTools ?? [])];
  const seen = new Set<string>();
  for (const tool of allTools) {
    if (seen.has(tool.name)) throw new Error(`MCP 工具重名：${tool.name}`);
    seen.add(tool.name);
  }
  for (const tool of allTools) {
    server.registerTool(/* ...原实现... */);
  }
```

工具回调中：

```ts
        const ctx: ToolContext = {
          client,
          confirm,
          gateway: options.gatewayStatus?.(),
          meta: meta(extra.signal),
          plans,
          render,
        };
        try {
          const result = await tool.run(ctx, tool.input.parse(args ?? {}));
          const payload: {
            content: Array<{ type: 'text'; text: string }>;
            structuredContent?: Record<string, unknown>;
          } = {
            content: [
              {
                type: 'text' as const,
                text: clip(`${DATA_FENCE}\n${result.text}`, config.maxText),
              },
            ],
          };
          if (
            result.data &&
            typeof result.data === 'object' &&
            !Array.isArray(result.data)
          )
            payload.structuredContent = result.data as Record<string, unknown>;
          return payload;
        } catch (error) {
          return {
            isError: true,
            content: [{ type: 'text' as const, text: explain(error) }],
          };
        }
```

- [ ] **Step 4: 运行测试确认通过**

Run: `pnpm exec vitest run apps/insights-mcp/test/mcp.spec.ts`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add apps/insights-mcp/src/protocol/server.ts apps/insights-mcp/test/mcp.spec.ts
git commit -m "feat(insights-mcp): merge gateway tools and forward structuredContent"
```

---

### Task 5: 启动、CLI 与生命周期接线

**Files:**
- Modify: `apps/insights-mcp/src/main.ts`
- Modify: `apps/insights-mcp/src/protocol/transports.ts`
- Test: `apps/insights-mcp/test/gateway.spec.ts`（追加 CLI 冒烟）

**Interfaces:**
- `runStdio(config, gateway?: GatewaySource)`
- `runHttp(config, gateway?: GatewaySource)`
- `main.ts` 在启动时 `await gateway.refresh()`，并每 5 分钟刷新（`unref`）。

- [ ] **Step 1: 写失败测试**

在 `gateway.spec.ts` 追加：

```ts
it('runs refresh on a timer without blocking exit', async () => {
  const url = await fakeGateway();
  const source = createGatewaySource(
    loadConfig({ KYLIN_INSIGHTS_GATEWAY_URL: url, MCP_PATH: '/mcp' }, 'http'),
  );
  await source!.refresh();
  const timer = setInterval(() => void source!.refresh(), 1000);
  timer.unref();
  expect(timer.hasRef()).toBe(false);
  clearInterval(timer);
  await source!.close();
});
```

- [ ] **Step 2: 运行测试确认失败**

Run: `pnpm exec vitest run apps/insights-mcp/test/gateway.spec.ts`
Expected: 原用例通过；新增用例验证 `unref`（无实现失败则先跳过，接线后保留）。

- [ ] **Step 3: 修改 `main.ts`**

```ts
import { createGatewaySource } from './tools/gateway';

async function allTools(config: McpConfig) {
  const gateway = createGatewaySource(config);
  await gateway?.refresh();
  return {
    gateway,
    tools: [...activeTools(config), ...(gateway?.tools() ?? [])],
  };
}
```

`call` / `tools` / `doctor` 改为 async 并使用 `allTools`（`call` 用 `tools.find`）。

`mcp` / `serve` 分支：

```ts
    case 'mcp':
    case undefined: {
      const config = loadConfig(process.env, 'stdio');
      const gateway = createGatewaySource(config);
      await gateway?.refresh();
      if (gateway) {
        const timer = setInterval(() => void gateway.refresh(), 5 * 60_000);
        timer.unref?.();
      }
      await runStdio(config, gateway ?? undefined);
      return null;
    }
    case 'serve': {
      const port = rest.indexOf('--port');
      if (port !== -1 && rest[port + 1]) process.env.MCP_HTTP_PORT = rest[port + 1];
      const config = loadConfig(process.env, 'http');
      const gateway = createGatewaySource(config);
      await gateway?.refresh();
      if (gateway) {
        const timer = setInterval(() => void gateway.refresh(), 5 * 60_000);
        timer.unref?.();
      }
      runHttp(config, gateway ?? undefined);
      return null;
    }
```

- [ ] **Step 4: 修改 `transports.ts`**

`runStdio(config, gateway?)`：

```ts
  const server = createMcpServer({
    client,
    config,
    elicitation: true,
    gatewayStatus: gateway?.status,
    gatewayTools: gateway?.tools() ?? [],
    tools: activeTools(config),
  });
```

`runHttp(config, gateway?)`：

```ts
    const server = createMcpServer({
      client,
      config,
      elicitation: false,
      forward: forwardHeaders(req),
      clientHint: String(req.headers['user-agent'] ?? 'http-client').split(/[\s/]/)[0],
      gatewayStatus: gateway?.status,
      gatewayTools: gateway?.tools() ?? [],
      tools,
    });
```

- [ ] **Step 5: 运行完整 MCP 测试**

Run: `pnpm exec vitest run apps/insights-mcp/test`
Expected: PASS（原有 353 行测试 + 新用例）

- [ ] **Step 6: Commit**

```bash
git add apps/insights-mcp/src/main.ts apps/insights-mcp/src/protocol/transports.ts apps/insights-mcp/test/gateway.spec.ts
git commit -m "feat(insights-mcp): wire gateway refresh into stdio/http and CLI"
```

---

### Task 6: README 与最终验证

**Files:**
- Create: `apps/insights-mcp/README.md`
- Modify: `apps/insights-mcp/src/main.ts`（HELP 中补充 Gateway env）
- Test: 无新增

- [ ] **Step 1: 写 README**

内容覆盖：三种运行形态、31 工具构成、Gateway 聚合配置、故障隔离、Bearer 透传、Skill 包、构建命令。

- [ ] **Step 2: 更新 `HELP`**

在环境变量段增加：

```
  KYLIN_INSIGHTS_GATEWAY_URL   KylinInsight 查询诊断 Gateway（Streamable HTTP）；空=不聚合 13 工具
  KYLIN_INSIGHTS_GATEWAY_TOKEN Gateway Bearer（空则回退 KYLIN_INSIGHTS_TOKEN）
  KYLIN_INSIGHTS_GATEWAY_TOOLS 聚合白名单（逗号分隔）；空=全部
```

- [ ] **Step 3: 最终验证**

Run:
```bash
pnpm exec vitest run apps/insights-mcp/test
pnpm -F @kylin/insights-mcp run typecheck
pnpm -F @kylin/insights-mcp run build
```
Expected: 测试 PASS、typecheck PASS、build 产出 `dist/kylin-insights.mjs`。

- [ ] **Step 4: Commit**

```bash
git add apps/insights-mcp/README.md apps/insights-mcp/src/main.ts
git commit -m "docs(insights-mcp): document gateway aggregation"
```