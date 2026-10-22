// 终局报告的**三个出口**簇（从 EventTimeline.tsx 拆出，批次四百零四）。
//
// # 本簇是什么
//
// 会话成功收口后，终报卡上给运维的三个动作出口：
//  ① **沉淀为工作流**（批次二百零三）：incident 类会话 → 工作流草稿（画布修剪后保存）
//  ② **评估建议固化**（批三百零四 R7）：通用顾问/plan 档会话 → nl-draft 起草的工作流草稿
//  ③ **按建议/按计划执行**（批次二百零七 / 二百五十）：注入确认话术进治理管线
//     （方案→风险评估→审批→执行）
//
// # 为什么拆
//
// 三个出口是同一语义域（**终态报告的「下一步」**），此前挤在装配文件中间，把
// 「装配三视图」这件纯渲染的事搅浑了；且它们各自带一个 loading 状态与资格判据，
// 单独成簇后可**独立推理资格口径**（谁在什么时候能点哪个出口）。
import { App as AntApp } from 'antd';
import { useCallback, useState } from 'react';
import { nlDraftChain, promoteDraftChain } from '../../api/chains';
import { injectInput } from '../../api/sessions';
import { errMsg } from '../../api/client';
import { parseChainSpec } from '../../utils/chainGraph';
import { useChainDraftStore } from '../../store/chainDraftStore';
import type { AssetView } from '../../store/assetNavStore';
import type { SessionView } from '../../types/api/sessions';
import type { StepView } from '../../types/api/sessions';

export interface ReportActions {
  /** ① 沉淀为工作流 */
  promoting: boolean;
  promotable: boolean;
  onPromote: () => void;
  /** ② 评估建议固化（生成工作流草稿） */
  drafting: boolean;
  draftable: boolean;
  onDraft: () => void;
  /** ③ 按建议 / 按计划执行 */
  handoffLoading: boolean;
  handoffReady: boolean;
  planHandoff: boolean;
  onAdviceHandoff: () => void;
}

export function useReportActions(props: {
  session: SessionView | null;
  steps: StepView[];
  readonly: boolean;
  message: ReturnType<typeof AntApp.useApp>['message'];
  navigate: (v: AssetView) => void;
}): ReportActions {
  const { session, steps, readonly, message, navigate } = props;

  // 通用顾问会话（platform/generalist）：其终报是**评估建议**（可交接执行），
  // 而非 incident 故障链——两套沉淀入口并存必打架（/plan 档方案会话的走法：三棱镜
  // 步骤≠可复用链，对它们环节序列沉淀是错语义，两草稿入口并存必打架）；
  // 「按建议发起审批」=本次就执行（治理管线，非草稿）。
  const generalistSession = steps.some((n) => n.agent_slug === 'platform/generalist');
  const planSession = session?.policy_mode === 'plan' && session?.status === 'succeeded';

  // 会话沉淀入口（批次二百零三）：终报卡上给「沉淀为工作流」。前端只做粗筛（成功收口
  // 的 incident 会话+非只读视图），资格窄口径（机器身份/模板来源）服务端判定并回显原因。
  const [promoting, setPromoting] = useState(false);
  const promotable =
    !readonly && session?.status === 'succeeded' && session?.entry === 'incident' && !generalistSession && !planSession;
  const onPromote = useCallback(() => {
    const sid = session?.session_id;
    if (!sid) return;
    setPromoting(true);
    promoteDraftChain(sid)
      .then((r) => {
        if (!r.ok) {
          message.warning(r.issues?.length ? r.issues.join('；') : r.message || '该会话暂不可沉淀为工作流');
          return;
        }
        const spec = parseChainSpec(r.spec_yaml);
        spec.description = r.description; // 建议描述不入 YAML（画布表单列），随 VM 预填
        useChainDraftStore.getState().setDraft({ spec, sourceExpert: '会话沉淀' });
        message.success(r.message || '草稿已生成，请在画布修剪后保存');
        navigate('workflows');
      })
      .catch((e) => message.error(errMsg(e, '沉淀失败')))
      .finally(() => setPromoting(false));
  }, [session?.session_id, message, navigate]);

  // 生成工作流草稿（批三百零四，R7「交接」件）：评估报告改法建议→nl-draft 笼子
  // （LLM 起草+ValidateSpec 全量校验不落库+自修轮）→DAG 编辑器人工修剪确认→回流
  // 确定性轨。素材=服务端终报机读面直读（数据不是指令定界在服务端 prompt）。
  const [drafting, setDrafting] = useState(false);
  const draftable = !readonly && session?.status === 'succeeded' && (generalistSession || planSession);
  const onDraft = useCallback(() => {
    const sid = session?.session_id;
    if (!sid) return;
    setDrafting(true);
    nlDraftChain('', sid)
      .then((r) => {
        if (!r.ok) {
          message.warning(r.issues?.length ? r.issues.join('；') : r.message || '该会话暂不可生成工作流草稿');
          return;
        }
        const spec = parseChainSpec(r.spec_yaml);
        useChainDraftStore.getState().setDraft({ spec, sourceExpert: '评估建议固化' });
        message.success(r.message || '草稿已生成，请在画布修剪后保存');
        navigate('workflows');
      })
      .catch((e) => message.error(errMsg(e, '草稿生成失败')))
      .finally(() => setDrafting(false));
  }, [session?.session_id, message, navigate]);

  // 通用执行交接（批次二百零七）：通用顾问评估报告的「按建议发起审批」——注入确认话
  // 术（与引擎构式同源），确定性进唯一治理管线（方案→审批→受审执行）。粗筛=最新终报
  // 会话有通用顾问环节；底稿在场校验在引擎（无底稿回落顾问追问，不炸会话）。
  // plan 档执行出口（批次二百五十）：plan 档获批=仅认可不执行收尾（finalizePlanOnly），
  // 终报即方案底稿——发「按计划执行」构式，引擎先切回 confirm 再进治理管线（服务端原子
  // 切换，客户端不双写：先切档后发话会令交接判据失效）。
  const [handoffLoading, setHandoffLoading] = useState(false);
  const adviceReady = !readonly && session?.status === 'succeeded' && steps.some((n) => n.agent_slug === 'platform/generalist');
  const planHandoff = !readonly && session?.policy_mode === 'plan' && session?.status === 'succeeded' && !adviceReady;
  const handoffReady = adviceReady || planHandoff;
  const onAdviceHandoff = useCallback(() => {
    const sid = session?.session_id;
    if (!sid) return;
    setHandoffLoading(true);
    injectInput(sid, planHandoff
      ? '按计划执行：已认可该方案，请转入执行并提交审批'
      : '按建议执行：请基于上述评估产出可执行方案并提交审批')
      .then(() => message.success(planHandoff
        ? '已确认，本会话切回执行档并进治理审批管线（方案→风险评估→审批→执行），进展见时间线'
        : '已确认，进入治理审批管线（方案→风险评估→审批→执行），进展见时间线'))
      .catch((e) => message.error(errMsg(e, '交接失败')))
      .finally(() => setHandoffLoading(false));
  }, [session?.session_id, planHandoff, message]);

  return {
    promoting,
    promotable,
    onPromote,
    drafting,
    draftable,
    onDraft,
    handoffLoading,
    handoffReady,
    planHandoff,
    onAdviceHandoff,
  };
}
