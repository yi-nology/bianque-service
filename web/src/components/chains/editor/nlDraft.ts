// 自然语言一句话生成草稿（ChainDagEditor 拆分件，批611）：
// 「用户是否动过出厂内容」的判据抽为纯函数 nlDraftTouched；nlText/nlLoading/nlIssues
// 三态 + generateDraft/applyNlDraft 收进 useNlDraft hook（主组件原逻辑逐字搬迁：
// LLM 产 YAML→服务端 ValidateSpec→画布预填，人工审阅才保存；覆盖前有确认）。
import { useState } from 'react';
import { App as AntApp } from 'antd';

import * as chainsApi from '../../../api/chains';
import { errMsg } from '../../../api/client';
import type { ChainNlDraftView } from '../../../types/api';
import { parseChainSpec, templateGraphSpec } from '../../../utils/chainGraph';
import type { ChainSpecVM } from '../../../utils/chainGraph';

// ⭐ 判「用户没动过出厂模板」：v3 图模型下看 nodes+edges（v2 的 steps 恒空）。
export function nlDraftTouched(name: string, slug: string, spec: ChainSpecVM): boolean {
  return (
    name.trim() !== '' ||
    slug.trim() !== 'workflow/custom/' ||
    JSON.stringify(spec.nodes ?? []) !== JSON.stringify(templateGraphSpec('', '', '').nodes ?? []) ||
    JSON.stringify(spec.edges ?? []) !== JSON.stringify(templateGraphSpec('', '', '').edges ?? [])
  );
}

export interface NlDraft {
  nlText: string;
  setNlText: (v: string) => void;
  nlLoading: boolean;
  nlIssues: string[] | null;
  setNlIssues: (issues: string[] | null) => void;
  // 打开编辑器/换链时清空 NL 输入与内联问题（主组件装载 effect 调用）。
  resetNl: () => void;
  generateDraft: () => void;
}

export function useNlDraft(opts: {
  spec: ChainSpecVM;
  name: string;
  slug: string;
  applySpec: (next: ChainSpecVM) => void;
  // 草稿整卡预填时的元信息/视图态回填（slug/名称/描述 + 清空选中/YAML 文本/切回画布），
  // 这些 state 住在主组件，由它注入；applySpec 之外的 spec 替换副作用全在此回调内。
  onFill: (parsed: ChainSpecVM) => void;
}): NlDraft {
  const { spec, name, slug, applySpec, onFill } = opts;
  const { message, modal } = AntApp.useApp();
  const [nlText, setNlText] = useState('');
  const [nlLoading, setNlLoading] = useState(false);
  const [nlIssues, setNlIssues] = useState<string[] | null>(null);

  const resetNl = (): void => {
    setNlText('');
    setNlIssues(null);
  };

  // 草稿解析后整卡预填（slug/名称/描述/步骤），切回画布态供审阅。画布已有手搭内容
  // （步骤偏离出厂模板或有命名）先确认，防一句话生成静默冲掉人工成果。
  const applyNlDraft = (r: ChainNlDraftView): void => {
    let parsed: ChainSpecVM;
    try {
      parsed = parseChainSpec(r.spec_yaml);
    } catch {
      setNlIssues(['草稿解析失败，请调整描述重试，或直接在画布手动搭建']);
      return;
    }
    const touched = nlDraftTouched(name, slug, spec);
    const fill = (): void => {
      onFill(parsed);
      applySpec(parsed);
      setNlIssues(null);
      message.success('草稿已预填画布——审阅修改后再保存');
    };
    if (touched) {
      modal.confirm({
        title: '覆盖当前内容？',
        content: '画布里已有手动编辑的内容，用生成的草稿替换会一并覆盖（含名称/slug/步骤）。',
        okText: '覆盖',
        cancelText: '取消',
        onOk: fill,
      });
      return;
    }
    fill();
  };

  const generateDraft = (): void => {
    const trimmed = nlText.trim();
    if (!trimmed) {
      message.warning('先用一句话描述要编排的工作流');
      return;
    }
    setNlLoading(true);
    setNlIssues(null);
    void chainsApi
      .nlDraftChain(trimmed)
      .then((r) => {
        if (!r.ok) {
          setNlIssues(r.issues?.length ? r.issues : [r.message || '生成的草稿未过校验，请调整描述重试']);
          return;
        }
        applyNlDraft(r);
      })
      .catch((e) => message.error(errMsg(e, '生成失败')))
      .finally(() => setNlLoading(false));
  };

  return { nlText, setNlText, nlLoading, nlIssues, setNlIssues, resetNl, generateDraft };
}
