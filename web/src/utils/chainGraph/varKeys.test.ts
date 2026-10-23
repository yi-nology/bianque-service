// 变量键表消费判据（批次四百二十一）——「不再手抄」的三条。
//
// ⭐ 为什么要有这组判据：变量键表此前只有**前端手抄**的一份 ⇒ 与后端实际写入面
// 双向漂移 ⇒ 用户在控制台插进去的变量**运行期可能恒为空**（静默空串），
// 而该给的键反而选不到。
//
// ⇒ 现在：后端导出（单一事实源 agents.GraphVarKeys）+ 前端消费（varKeys 模块）。
// 本组判据钉住「前端确实消费后端表」+「不再手抄」。
import { describe, expect, it } from 'vitest';

import { FALLBACK_VAR_KEYS, EMPTY_VAR_KEYS } from './varKeys';
import { GRAPH_DEPTH_MAX, GRAPH_NODE_MAX } from './types';
// 源码文本（?raw：vite 内建，不引 node 类型）。
import PROPANELS_SRC from '../../components/chains/editor/PropPanels.tsx?raw';

describe('变量键表（后端导出，前端消费）', () => {
  it('兜底键表不得给出「后端不写」的键（不猜）', () => {
    // 后端不写这些键 ⇒ 兜底表也不该给（用户选中它们运行期恒为空 = 静默）。
    for (const typ of ['approval', 'notify', 'execute']) {
      expect(FALLBACK_VAR_KEYS.nodeKeys[typ] ?? []).toEqual([]);
    }
    // evidence / sys.now 由后端本批补上实现（Report.Evidence 导出 + 执行器写时间戳）
    // ⇒ 兜底表**可以**给，但不必给（兜底表的职责是「别让编辑器打不开」）。
    expect(FALLBACK_VAR_KEYS.sysVars).toContain('sys.input');
    expect(FALLBACK_VAR_KEYS.sysVars).not.toContain('sys.now');
  });

  it('空表形态安全（无 Provider / 未加载时不列任何键）', () => {
    expect(EMPTY_VAR_KEYS.nodeKeys).toEqual({});
    expect(EMPTY_VAR_KEYS.sysVars).toEqual([]);
    expect(EMPTY_VAR_KEYS.legacyVars).toEqual([]);
  });

  it('前端不再有手抄的键表常量（键表单一来源在后端）', () => {
    // ⭐ 这条是「不再手抄」的**结构性**判据：PropPanels 里若再出现
    // GRAPH_VAR_KEYS / GRAPH_SYS_VARS 的本地定义 ⇒ 又有了第二份键表。
    //
    // 用 `?raw` 导入源码文本（vite 内建）——不引 node 类型（前端 tsconfig 无
    // node 类型，`import('node:fs/promises')` 会让 tsc 直接红）。
    expect(PROPANELS_SRC).not.toMatch(/const\s+GRAPH_VAR_KEYS\b/);
    expect(PROPANELS_SRC).not.toMatch(/const\s+GRAPH_SYS_VARS\b/);
    // ⭐ 且必须**消费**后端表（useVarKeys）。
    expect(PROPANELS_SRC).toMatch(/useVarKeys\(\)/);
  });
});

describe('图模型预算常量（与 Go 侧同源）', () => {
  it('节点/层数上限与 Go 侧 agents 常量一致', () => {
    // Go: internal/agents/graph_v3.go（GraphNodeMax=20 / GraphDepthMax=16）
    expect(GRAPH_NODE_MAX).toBe(20);
    expect(GRAPH_DEPTH_MAX).toBe(16);
  });
});
