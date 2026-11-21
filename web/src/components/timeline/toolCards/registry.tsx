// 工具卡注册表（批次六百四十，ZCode ToolCallBlocks resolveRenderer 形态对标）：按工具
// 身份分派专用卡面，新工具=加一行注册（未注册 ⇒ 通用行/分类器兜底，零注册成本落兜底）。
// 三槽位：Call（调用行整行替换）/ ResultAdorn（结果行头缀徽标位，与 spill 徽标并列）/
// ResultBody（结果体替换）。卡面可解析不出时（参数/输出形态不认识）由**谓词先行**：
// each 卡自带 when 谓词，谓词不成立 ⇒ 落通用面（宁窄勿吞，不吞参数/不吞输出）。
import type { ComponentType } from 'react';
import {
  CronResultBody,
  ExecCallCard,
  ProgramResultAdorn,
  ProgramRow,
  SkillRow,
} from './cards';
import { cronResultOf, execArgsOf } from './cards';
import type { ToolCallObs, ToolResultObs } from './cards';

export interface ToolCardParts {
  /** 调用行整行替换。 */
  Call?: ComponentType<{ obs: ToolCallObs }>;
  /** Call 卡的适用谓词（false ⇒ 通用工具行）。 */
  callWhen?: (obs: ToolCallObs) => boolean;
  /** 结果行头缀（结果头行徽标位，与 spill 徽标并列）。 */
  ResultAdorn?: ComponentType<{ obs: ToolResultObs }>;
  /** 结果体替换。 */
  ResultBody?: ComponentType<{ obs: ToolResultObs }>;
  /** ResultBody 的适用谓词（false ⇒ 分类器/原文视口通用体）。 */
  resultWhen?: (obs: ToolResultObs) => boolean;
}

// REGISTRY 注册表单源：key=工具名（`obs.tool` 原名精确匹配——MCP 工具名即身份；
// sshx 族的跨服务器同名工具（askops/terminalx 同名 ssh_execute）天然共享同一卡）。
const REGISTRY: Record<string, ToolCardParts> = {
  use_skill: { Call: SkillRow },
  run_program: { Call: ProgramRow, ResultAdorn: ProgramResultAdorn },
  run_readonly_command: { Call: ExecCallCard, callWhen: (o) => execArgsOf(o.args) !== null },
  run_readonly_commands: { Call: ExecCallCard, callWhen: (o) => execArgsOf(o.args) !== null },
  run_approved_command: { Call: ExecCallCard, callWhen: (o) => execArgsOf(o.args) !== null },
  ssh_execute: { Call: ExecCallCard, callWhen: (o) => execArgsOf(o.args) !== null },
};

// cron 族三工具共享 CronResultCard（结果体整替，成功形态才有卡——失败回落通用体）。
for (const t of ['cron_create', 'cron_update', 'cron_delete']) {
  REGISTRY[t] = {
    ResultBody: CronResultBody,
    resultWhen: (o) => cronResultOf(o.tool, o.output) !== null,
  };
}

// resolveToolCard 查表（未注册 ⇒ 空对象——调用侧走通用行，结果侧走分类器兜底）。
// 二段匹配（批642 走查实弹发现）：实况事件的工具名带 **MCP server 前缀**（`ask-ops.
// run_readonly_command`，DB/REST/SSE 全链皆然），裸名 key 会整体落空 ⇒ 先精确匹配，
// 落空再按「最后一个点之后的后缀」匹配（server 段可能含点，从右取最短后缀）。
export function resolveToolCard(tool?: string): ToolCardParts {
  if (!tool) return {};
  const exact = REGISTRY[tool];
  if (exact) return exact;
  const dot = tool.lastIndexOf('.');
  if (dot < 0) return {};
  return REGISTRY[tool.slice(dot + 1)] || {};
}
