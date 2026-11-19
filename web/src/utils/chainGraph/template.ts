// template.ts -- new document/step/node templates (editor scaffold).

import { load, dump } from 'js-yaml';

import { asRecord, num, strCoerce as str } from '../coerce';
import type {
  ChainBranchVM,
  ChainSpecVM,
  ChainStepVM,
  ChainWhenVM,
  GraphCaseVM,
  GraphEdgeVM,
  GraphNodeVM,
  GraphWhenVM,
} from './types';
import {
  CHAIN_NODE_MAX,
  GRAPH_CASE_DEFAULT,
  GRAPH_NODE_ID_RE,
  GRAPH_DEPTH_MAX,
  GRAPH_NODE_MAX,
  GRAPH_NODE_TYPES,
  GRAPH_ON_ERRORS,
  GRAPH_PORT_FAIL,
  GRAPH_PORT_OUT,
  GRAPH_VERSION,
  flattenCount,
  graphEffectiveOnError,
  graphNodeType,
  isGraphSpec,
  stepType,
} from './types';


// 新链初始内容（新建入口默认：分析 → 低置信闸门 → 通知，画布开箱即示例）。
export function templateChainSpec(slug: string, name: string, description: string): ChainSpecVM {
  return {
    slug,
    name,
    description,
    steps: [
      { type: 'agent', agent: '', instruction: '针对 {{input}} 做分析' },
      {
        type: 'condition',
        when: { field: 'confidence', op: 'eq', value: 'low' },
        then: [{ type: 'approval', prompt: '自动分析置信度不足，是否继续深度诊断？' }],
        else: [],
      },
      { type: 'notify', message: '工作流完成' },
    ],
  };
}

// 新节点出厂值：插入即基本成形（未选专家/工具由校验清单红字提示补齐）。


// 新节点出厂值：插入即基本成形（未选专家/工具由校验清单红字提示补齐）。
export function newStep(type: string): ChainStepVM {
  switch (type) {
    case 'agent':
      return { type: 'agent', agent: '', instruction: '处理 {{input}}' };
    case 'tool':
      return { type: 'tool', tool: '' };
    case 'condition':
      return { type: 'condition', when: { field: 'confidence', op: 'eq', value: 'low' }, then: [newStep('agent')], else: [] };
    case 'approval':
      return { type: 'approval', prompt: '是否继续执行？' };
    case 'notify':
      return { type: 'notify', message: '链执行完成' };
    case 'execute':
      return { type: 'execute', reason: '恢复处置', steps: [''], rollback: '' };
    case 'parallel':
      return {
        type: 'parallel',
        branches: [
          { name: '磁盘', steps: [newStep('tool')] },
          { name: '内存', steps: [newStep('tool')] },
        ],
      };
    default:
      return newStep('agent');
  }
}

// ── 图模型（v3）：YAML ↔ 图 ──


// 新图节点出厂值（插入即基本成形；未选专家/工具由校验清单红字提示补齐）。
export function newGraphNode(type: string, id: string): GraphNodeVM {
  const base: GraphNodeVM = { id, type };
  switch (type) {
    case 'agent':
      return { ...base, agent: '', instruction: '处理 {{sys.input}}' };
    case 'tool':
      return { ...base, tool: '' };
    case 'condition':
      // 必有 default 兜底 case（Go GraphCaseDefault）——出厂即合法骨架
      return {
        ...base,
        cases: [
          { id: 'low', when: { field: 'confidence', op: 'eq', value: 'low' } },
          { id: GRAPH_CASE_DEFAULT },
        ],
      };
    case 'approval':
      return { ...base, prompt: '是否继续执行？' };
    case 'notify':
      return { ...base, message: '工作流完成' };
    case 'execute':
      return { ...base, reason: '恢复处置', steps: [''], rollback: '' };
    default:
      return { ...base, type: 'agent', agent: '', instruction: '处理 {{sys.input}}' };
  }
}

// 图模型新链出厂模板（v3：一条「分析 → 条件闸 → 通知」的最小合法图）。


// 图模型新链出厂模板（v3：一条「分析 → 条件闸 → 通知」的最小合法图）。
export function templateGraphSpec(slug: string, name: string, description: string): ChainSpecVM {
  return {
    slug,
    name,
    description,
    version: GRAPH_VERSION,
    route_priority: '',
    route_group: '',
    route_keywords: [],
    symptoms: [],
    route_desc: '',
    nodes: [
      // ⚠️ agent 必须**有值**：空 agent 会被校验判「agent 节点缺 agent」⇒
      // 新建链点保存仍被拒（批次四百二十一）。给平台自带的通用专家
      // （platform/generalist 在 _shared 包里 ⇒ 生产必有）⇒ 出厂模板**零问题**、
      // 新建即可保存；用户可自行改成别的专家。
      { id: 'n1', type: 'agent', agent: 'platform/generalist', instruction: '针对 {{sys.input}} 做分析' },
      {
        id: 'n2',
        type: 'condition',
        cases: [
          { id: 'low', when: { field: 'n1.output.confidence', op: 'eq', value: 'low' } },
          { id: GRAPH_CASE_DEFAULT },
        ],
      },
      { id: 'n3', type: 'approval', prompt: '自动分析置信度不足，是否继续深度诊断？' },
      { id: 'n4', type: 'notify', message: '工作流完成：{{n1.output.summary}}' },
    ],
    edges: [
      { from: 'n1', to: 'n2' },
      { from: 'n2', port: 'low', to: 'n3' },
      { from: 'n2', port: GRAPH_CASE_DEFAULT, to: 'n4' },
      { from: 'n3', to: 'n4' },
    ],
    steps: [],
  };
}

// ── 校验清单（Go ValidateChainSteps 镜像，路径格式逐字对齐：steps[2].then[0]）──
