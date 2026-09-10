// 专家专属 UI 注册表（平台化卡片三层递进之第三层，spec §6）：
// slug → 自定义卡片组件。新领域专家默认渲染通用 ExpertCard（零前端改动）；需要
// 专属展示（如安全专家的合规视图）时在此登记，未登记自动回退。
import type { ComponentType } from 'react';
import type { ExpertView } from '../../types/api';

export const expertUIRegistry: Record<string, ComponentType<{ expert: ExpertView }>> = {};

// GROUP_NAMES route_group 中文化（与后端分组枚举同源；未知组原样展示）。
export const GROUP_NAMES: Record<string, string> = {
  system: '系统',
  storage: '存储',
  network: '网络',
  middleware: '中间件',
  infra: '基础设施',
  security: '安全',
  offline: '离线',
  tooling: '工具',
  knowledge: '知识',
  status_query: '状态问答',
};
