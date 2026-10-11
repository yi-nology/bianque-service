// 通知类事件的「payload → 文案/级别」纯函数（批次三十一从 buildTimeline switch 拆出——
// 五段大号文案内联让主函数难以导航）。纯移动不改输出，timeline.test.ts 为回归准绳。
import type { WireEvent } from '../types/domain';
import { policyModePlain } from './vocab';

export type NoticeView = { level: 'info' | 'warn' | 'error'; text: string; subtle: boolean };

const str = (v: unknown): string => (typeof v === 'string' ? v : '');

// 切换类留痕（批二百五十切权限档 / 批二百五十二换模型档案）：无 verdict 裁决语义，
// 原先被塞进「工具调用 {tool|op_type} → 未知」模板，真机 sess-1009-g4mhfrxy 实弹出
// 「操作审计：工具调用 policy_mode_switch → 未知」两张蓝卡——改按 from → to 人话化。
// from==to（点了「平台缺省」但本来就是缺省这类原地操作）不值得占一张显眼卡，弱化成一行。
const SWITCH_OP_TYPES = new Set(['policy_mode_switch', 'model_profile_switch']);

function switchNotice(ev: WireEvent, opType: string): NoticeView {
  const from = str(ev.payload?.from);
  const to = str(ev.payload?.to);
  const same = from === to;
  const reason = str(ev.payload?.reason);
  const tail = reason ? `（${reason}）` : '';
  const level: NoticeView['level'] = ev.level === 'error' ? 'error' : ev.level === 'warn' ? 'warn' : 'info';
  const isPolicy = opType === 'policy_mode_switch';
  // 未设/空档案 = 平台缺省（SetModel 空串即清除回落角色路由）
  const name = (v: string) => (isPolicy ? (policyModePlain(v)?.label ?? v) || '（未设）' : v || '平台缺省');
  const label = isPolicy ? '权限档' : '模型档案';
  return {
    level,
    subtle: same,
    text: same
      ? `${label}：${name(from)}（未变更）${tail}`
      : `${label}切换：${name(from)} → ${name(to)}${tail}`,
  };
}

// auditNotice 操作审计门逐次裁决（spec 2026-09-14-policy-modes-audit-gate-design）：
// plan_submit 与 tool_call/execute_step 都渲染为轻量 notice；auto 放行 subtle 弱化。
export function auditNotice(ev: WireEvent): NoticeView {
  const opType = str(ev.payload?.op_type);
  if (SWITCH_OP_TYPES.has(opType)) return switchNotice(ev, opType);
  const verdict = str(ev.payload?.verdict);
  const verdictText =
    verdict === 'auto_proceed'
      ? '自动放行'
      : verdict === 'need_human'
        ? '升级人审'
        : verdict === 'deny'
          ? '拒绝'
          : verdict === 'plan_only'
            ? '只审不执行'
            : verdict || '未知';
  const subject =
    opType === 'plan_submit'
      ? `方案提审（风险 L${str(ev.payload?.risk_level) || '?'}）`
      : `工具调用 ${str(ev.payload?.tool) || opType}`;
  const rule = str(ev.payload?.rule_id);
  const reason = str(ev.payload?.reason);
  return {
    level: verdict === 'deny' ? 'error' : verdict === 'need_human' ? 'warn' : 'info',
    text: `操作审计：${subject} → ${verdictText}${rule ? `（${rule}）` : ''}${reason ? ` ${reason}` : ''}`,
    subtle: verdict === 'auto_proceed',
  };
}

// alertNotice 外部告警接入（A2 告警驱动面）：来源告警卡（critical 红、去重/合并注记）。
export function alertNotice(ev: WireEvent): NoticeView {
  const severity = str(ev.payload?.severity);
  const deduped = ev.payload?.deduped === true;
  const merged = ev.payload?.merged === true;
  const tag = deduped ? '（去重复用会话）' : merged ? '（风暴合并注入）' : '';
  return {
    level: severity === 'critical' ? 'error' : severity === 'warning' ? 'warn' : 'info',
    text: `来源告警[${severity || 'warning'}]：${str(ev.payload?.title)}（${str(ev.payload?.source)}｜指纹 ${str(ev.payload?.fingerprint)}）${tag}`,
    subtle: false,
  };
}

// identityViolationNotice 身份守卫违规（spec 2026-09-15-tool-identity-otel-guard-design
// P4）：「声明 A 实得 B」红色卡——声明/实得/校验和/已采取动作一目了然。
export function identityViolationNotice(ev: WireEvent): NoticeView {
  const violation = str(ev.payload?.violation);
  const action = str(ev.payload?.action);
  return {
    level: 'error',
    text: `工具身份违规[${violation || 'unknown'}]：${str(ev.payload?.tool) || 'use_skill'} 声明加载 ${str(ev.payload?.requested)}，实际返回 ${str(ev.payload?.resolved)}（checksum ${str(ev.payload?.checksum) || '-'}）${action ? `，已${action === 'abort_step' ? '中断环节收敛待复核' : '拒绝本次调用'}` : ''}`,
    subtle: false,
  };
}

// pairingLeakNotice 配对不变量告警（watchdog 被动面）：声明未执行 / 幽灵结果，橙卡提示。
export function pairingLeakNotice(ev: WireEvent): NoticeView {
  const reason = str(ev.payload?.reason);
  return {
    level: 'warn',
    text: `配对异常[${reason === 'declared_not_executed' ? '声明未执行' : reason === 'unpaired_result' ? '无声明结果' : reason || 'unknown'}]：工具 ${str(ev.payload?.tool)}（call_id ${str(ev.payload?.call_id)}）`,
    subtle: false,
  };
}

// sessionFinishedNotice 会话终局通知：失败收敛红卡；成功收敛无卡（有终态气泡）。
export function sessionFinishedNotice(ev: WireEvent): NoticeView | null {
  if (ev.level === 'error' || ev.payload?.error) {
    return {
      level: 'error',
      text: `会话失败收敛：${str(ev.payload?.error) || '引擎异常终止'}`,
      subtle: false,
    };
  }
  return null;
}

// turnNotice 轮次括号（批三百零一显形；批二百八十四轮次硬收口的事件对此前被时间线
// default 分支静默丢弃）：turn_started 开括号 subtle 低噪；turn_ended 闭括号按
// closed_by 分话术——loop 正常收口 subtle、panic/recovery 异常收口 warn 带 error、
// boot-reconcile=进程停机后启动对账补记（「中断轮」语义的显形处）。
export function turnNotice(ev: WireEvent): NoticeView {
  if (ev.type === 'turn_started') {
    return { level: 'info', subtle: true, text: '轮次开始' };
  }
  const closedBy = str(ev.payload?.closed_by);
  const status = str(ev.payload?.status);
  const error = str(ev.payload?.error);
  switch (closedBy) {
    case 'panic':
      return { level: 'warn', subtle: false, text: `轮次异常收口（panic）：${error || '执行体恐慌，已收口留痕'}` };
    case 'recovery':
      return {
        level: 'warn',
        subtle: false,
        text: `轮次被恢复机制收口${status ? `（${status}）` : ''}${error ? `：${error}` : ''}`,
      };
    case 'boot-reconcile':
      return {
        level: 'warn',
        subtle: true,
        text: `轮次中断未收口（进程停机），启动对账补记${status ? `：${status}` : ''}`,
      };
    default:
      return { level: 'info', subtle: true, text: `轮次收口${status ? ` · ${status}` : ''}` };
  }
}
