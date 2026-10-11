// 工作流画布编辑器（spec 2026-09-18-chain-v2-workflow §9 画布补课）：DAG 拓扑 +
// 节点属性面板 + 结构编辑（增删/移位/分支管理）+ YAML 直编双 Tab 双向同步。
// 自然语言一句话生成草稿内嵌新建态（批次一百八十由独立入口收敛进来，对齐定时任务
// 「用一句话创建」形态）：LLM 产 YAML→服务端 ValidateSpec→画布预填，人工审阅才保存。
// 序列化口径 spec_yaml 直取直存不变（后端保存期全量校验是唯一法律，画布校验只是预检）。
// 语义提醒：链可派发不可路由——分支/并行只改变执行形状，治理闸门全程串行。
import { App as AntApp, Alert, Button, Drawer, Dropdown, Input, Popconfirm, Segmented, Select, Space, Tag, Tooltip, Typography } from 'antd';
import {
  ApartmentOutlined,
  ArrowDownOutlined,
  ArrowUpOutlined,
  CodeOutlined,
  DeleteOutlined,
  PlusOutlined,
  ReloadOutlined,
  SafetyOutlined,
  StopOutlined,
} from '@ant-design/icons';
import { useEffect, useMemo, useRef, useState } from 'react';
import * as chainsApi from '../../api/chains';
import { listMcp } from '../../api/inventory';
import { errMsg } from '../../api/client';
import type { ChainNlDraftView, ChainTemplateView, ChainValidateView, McpServerView } from '../../types/api';
import {
  CHAIN_NODE_MAX,
  chainTypeMeta,
  cloneSteps,
  dumpChainSpec,
  flattenCount,
  getStep,
  insertAfter,
  appendBranch,
  appendIntoBranch,
  moveStep,
  newStep,
  parseChainSpec,
  removeBranch,
  removeStep,
  replaceStep,
  templateChainSpec,
  validateChainSteps,
  issuePathOf,
} from '../../utils/chainGraph';
import type { ChainNodeType, ChainSpecVM, ChainStepVM } from '../../utils/chainGraph';
import { ChainCanvas } from './ChainCanvas';
import type { ChainCanvasHandle } from './ChainCanvas';
import { useExpertOptions } from '../../hooks/useExpertNames';
import { useHotkeys } from '../../hooks/useHotkeys';
import { useAuthStore } from '../../store/authStore';
import { toTeamOptions, useTeamInfos } from '../../hooks/useTeamInfos';
import { CUSTOM_SLUG_RE, TYPE_OPTIONS } from './editor/constants';
import { StepPropPanel, TYPE_ICONS } from './editor/PropPanels';
import { joinPath, siblingInsert } from './editor/helpers';

// ── 主编辑器 ──

export interface ChainDagEditorProps {
  open: boolean;
  creating: boolean;
  chain: ChainTemplateView | null; // editing 时非空
  initialSpec?: ChainSpecVM | null; // creating 时的预填草稿（专家页「生成操作流程链」P3；null=出厂模板）
  onClose: () => void;
  onSaved: () => void;
}

export function ChainDagEditor({ open, creating, chain, initialSpec, onClose, onSaved }: ChainDagEditorProps) {
  const { message, modal } = AntApp.useApp();
  const [mode, setMode] = useState<'canvas' | 'yaml'>('canvas');
  const [slug, setSlug] = useState('');
  const [name, setName] = useState('');
  const [description, setDescription] = useState('');
  // 团队作用域（批次一百一十六，链=资产）：creating 时可选挂本队（空=全局仅 admin）。
  // 团队候选按角色分源走 useTeamInfos 单源 hook（新建态才拉）。
  const isAdmin = useAuthStore((s) => s.role) === 'admin';
  const [teamId, setTeamId] = useState<string | undefined>(undefined);
  const teamOptions = toTeamOptions(useTeamInfos(open && creating));
  const [spec, setSpec] = useState<ChainSpecVM>(() => templateChainSpec('', '', ''));
  const [yamlText, setYamlText] = useState('');
  const [selected, setSelected] = useState<string | null>(null);
  const { experts, bySlug: expertNames } = useExpertOptions();
  const [mcps, setMcps] = useState<McpServerView[]>([]);
  const [saving, setSaving] = useState(false);
  const [validating, setValidating] = useState(false);
  const [serverCheck, setServerCheck] = useState<ChainValidateView | null>(null);
  // 自然语言生成草稿（仅新建态显形）：一句话→LLM 产 YAML→服务端 ValidateSpec→
  // 画布预填人工审阅。issues 内联回显（改话术原地重试），生成覆盖前有确认防手搭内容被冲。
  const [nlText, setNlText] = useState('');
  const [nlLoading, setNlLoading] = useState(false);
  const [nlIssues, setNlIssues] = useState<string[] | null>(null);
  const canvasRef = useRef<ChainCanvasHandle | null>(null);

  // 打开时装载初始内容；YAML 脏数据兜底：解析失败留在 YAML 面修复。
  // creating 时优先消费 initialSpec 草稿（专家页生成链 P3——slug/名称/步骤全预填，
  // 技能钉扎节点直接可校验保存）；无草稿回出厂模板。
  useEffect(() => {
    if (!open) return;
    setSelected(null);
    setMode('canvas');
    setNlText('');
    setNlIssues(null);
    if (creating) {
      if (initialSpec) {
        setSlug(initialSpec.slug || 'workflow/custom/');
        setName(initialSpec.name ?? '');
        setDescription(initialSpec.description ?? '');
        setSpec(initialSpec);
        setYamlText('');
      } else {
        setSlug('workflow/custom/');
        setName('');
        setDescription('');
        const s = templateChainSpec('', '我的工作流', '示例：内存分析 → 低置信转人工闸门');
        setSpec(s);
        setYamlText('');
      }
    } else if (chain) {
      setSlug(chain.slug);
      setName(chain.name);
      setDescription(chain.description);
      setYamlText(chain.spec_yaml);
      try {
        setSpec(parseChainSpec(chain.spec_yaml));
      } catch {
        setSpec(templateChainSpec(chain.slug, chain.name, chain.description));
        setMode('yaml');
        message.warning('存量 spec_yaml 解析失败，请在 YAML 面修复后保存');
      }
    }
    // 画布视图由 ChainCanvas 的 fitKey 机制复位（打开/切换链自动适应）
    // MCP 工具面（tool 节点选择器）；专家名册经 useExpertOptions 单源懒拉
    void listMcp()
      .then((r) => setMcps(r.servers ?? []))
      .catch(() => {});
  }, [open, creating, chain, initialSpec, message]);

  const problems = useMemo(() => validateChainSteps(spec.steps), [spec.steps]);
  const nodeCount = useMemo(() => flattenCount(spec.steps), [spec.steps]);
  const selectedStep = selected ? getStep(spec.steps, selected) : null;

  // Delete 删除选中节点 / Esc 取消选中（输入框聚焦时让位给文本编辑）——经统一注册
  // 中心（批次二百九十九）；open/mode 走 ref 镜像：注册一次的 handler 读现状，
  // 不随渲染重建闭包。
  const hotkeyStateRef = useRef({ open, mode });
  hotkeyStateRef.current = { open, mode };
  useHotkeys(
    {
      id: 'ChainDagEditor',
      keys: ['delete', 'backspace'],
      desc: '删除选中链节点',
      when: () => hotkeyStateRef.current.open && hotkeyStateRef.current.mode === 'canvas',
      handler: (e: KeyboardEvent) => {
        e.preventDefault();
        if (keyRef.current.selected) keyRef.current.remove();
      },
    },
    {
      id: 'ChainDagEditor',
      keys: ['escape'],
      desc: '取消链节点选中',
      when: () => hotkeyStateRef.current.open && hotkeyStateRef.current.mode === 'canvas',
      handler: () => setSelected(null),
    },
  );

  // ── 结构编辑（clone → mutate → set）──
  const mutate = (fn: (steps: ChainStepVM[]) => string | null): void => {
    setSpec((prev) => {
      const steps = cloneSteps(prev.steps);
      const np = fn(steps);
      if (np !== null) setSelected(np);
      return { ...prev, steps };
    });
  };

  const addNode = (type: string): void => {
    const node = newStep(type);
    if (!selected) {
      mutate((steps) => {
        steps.push(node);
        return `${steps.length - 1}`;
      });
      return;
    }
    const { prefix, index } = siblingInsert(selected);
    mutate((steps) => (insertAfter(steps, selected, node) ? joinPath(prefix, index) : null));
  };

  const addToContainer = (branchIdx: number): void => {
    if (!selected) return;
    const step = getStep(spec.steps, selected);
    if (!step) return;
    const key = branchIdx === -1 ? 'then' : branchIdx === -2 ? 'else' : `branch/${branchIdx}`;
    const len = branchIdx === -1 ? (step.then ?? []).length : branchIdx === -2 ? (step.else ?? []).length : (step.branches?.[branchIdx]?.steps ?? []).length;
    // 并行分支内仅 agent/tool 合法，出厂给 tool；then/else 通用，出厂给 agent
    const node = newStep(branchIdx >= 0 ? 'tool' : 'agent');
    mutate((steps) => (appendIntoBranch(steps, selected, branchIdx, node) ? `${selected}/${key}/${len}` : null));
  };

  const addBranchToSelected = (): void => {
    if (!selected) return;
    mutate((steps) => {
      const n = (getStep(steps, selected)?.branches?.length ?? 0) + 1;
      return appendBranch(steps, selected, `分支${n}`) ? selected : null;
    });
  };

  const removeBranchAt = (bi: number): void => {
    if (!selected) return;
    mutate((steps) => {
      removeBranch(steps, selected, bi);
      return null;
    });
  };

  const renameBranchAt = (bi: number, branchName: string): void => {
    if (!selected) return;
    setSpec((prev) => {
      const steps = cloneSteps(prev.steps);
      const node = getStep(steps, selected);
      if (node?.branches?.[bi]) node.branches[bi] = { ...node.branches[bi], name: branchName.trim() || undefined };
      return { ...prev, steps };
    });
  };

  const changeType = (type: string): void => {
    if (!selected) return;
    mutate((steps) => {
      const old = getStep(steps, selected);
      const node = newStep(type);
      // 换型保留新类型同样暴露的已填字段（误触换型不再清空 agent/tool 配置；
      // 类型专属字段如 condition.when/parallel.branches 不跨型搬运）
      if (old) {
        if (node.agent !== undefined && old.agent) node.agent = old.agent;
        if (node.instruction !== undefined && old.instruction) node.instruction = old.instruction;
        // 钉扎技能随 agent 语义保属性（agent→其它→agent 往返不丢）
        if (node.agent !== undefined && old.skill) {
          node.skill = old.skill;
          if (old.skill_version) node.skill_version = old.skill_version;
        }
        if (node.tool !== undefined && old.tool) node.tool = old.tool;
        if (node.args !== undefined && old.args && Object.keys(old.args).length > 0) node.args = old.args;
      }
      return replaceStep(steps, selected, node) ? selected : null;
    });
  };

  const updateSelected = (patch: Partial<ChainStepVM>): void => {
    if (!selected) return;
    setSpec((prev) => {
      const steps = cloneSteps(prev.steps);
      const node = getStep(steps, selected);
      if (node) Object.assign(node, patch);
      return { ...prev, steps };
    });
  };

  const removeSelected = (): void => {
    if (!selected) return;
    mutate((steps) => {
      removeStep(steps, selected);
      return null;
    });
    setSelected(null);
  };

  // 键盘操作用 ref 镜像（监听只绑一次，回调永远拿到最新选中态）
  const keyRef = useRef<{ selected: string | null; remove: () => void }>({ selected: null, remove: () => {} });
  keyRef.current = { selected, remove: removeSelected };

  const moveSelected = (delta: -1 | 1): void => {
    if (!selected) return;
    const segs = selected.split('/');
    const idx = Number(segs[segs.length - 1]);
    mutate((steps) => (moveStep(steps, selected, delta) ? joinPath(segs.slice(0, -1).join('/'), idx + delta) : null));
  };

  // ── YAML 双向 ──
  // 顶部 slug/名称/描述为权威面，序列化前合并进 spec，避免两处漂移。
  const mergedSpec = (base: ChainSpecVM): ChainSpecVM => ({
    ...base,
    slug: (creating ? slug.trim() : chain?.slug || base.slug) || base.slug,
    name: name.trim() || base.name,
    description: description.trim() || base.description,
  });

  const switchMode = (m: 'canvas' | 'yaml'): void => {
    if (m === mode) return;
    if (m === 'yaml') {
      setYamlText(dumpChainSpec(mergedSpec(spec)));
      setMode('yaml');
      return;
    }
    try {
      const s = parseChainSpec(yamlText);
      setSpec(s);
      if (s.slug) setSlug(s.slug);
      if (s.name) setName(s.name);
      if (s.description) setDescription(s.description);
      setSelected(null);
      setMode('canvas');
    } catch (e) {
      message.error(errMsg(e, 'YAML 解析失败'));
    }
  };

  const slugInvalid = creating && !CUSTOM_SLUG_RE.test(slug);
  const canSave = !slugInvalid && problems.length === 0;

  // 内容一动，服务端校验结论即过期（spec 保存前预检：客户端清单即时 + 服务端按需）
  useEffect(() => {
    setServerCheck(null);
  }, [spec, yamlText, slug]);

  // 服务端全量校验+结构回显（不落库；专家注册/路由字段/包链冲突只有服务端知道）
  const serverValidate = async (): Promise<void> => {
    const yaml = mode === 'yaml' ? yamlText : dumpChainSpec(spec);
    setValidating(true);
    try {
      setServerCheck(await chainsApi.validateChain(slug.trim() || chain?.slug || '', yaml));
    } catch (e) {
      message.error(errMsg(e, '校验请求失败'));
    } finally {
      setValidating(false);
    }
  };

  // 自然语言生成草稿：LLM 产 YAML 已过服务端全量校验，这里解析后整卡预填（slug/名称/
  // 描述/步骤），切回画布态供审阅。画布已有手搭内容（步骤偏离出厂模板或有命名）先确认，
  // 防一句话生成静默冲掉人工成果。
  const applyNlDraft = (r: ChainNlDraftView): void => {
    let parsed: ChainSpecVM;
    try {
      parsed = parseChainSpec(r.spec_yaml);
    } catch {
      setNlIssues(['草稿解析失败，请调整描述重试，或直接在画布手动搭建']);
      return;
    }
    const touched =
      name.trim() !== '' ||
      slug.trim() !== 'workflow/custom/' ||
      JSON.stringify(spec.steps) !== JSON.stringify(templateChainSpec('', '', '').steps);
    const fill = (): void => {
      setSlug(parsed.slug || 'workflow/custom/');
      setName(parsed.name ?? '');
      setDescription(parsed.description ?? '');
      setSpec(parsed);
      setYamlText('');
      setSelected(null);
      setNlIssues(null);
      setMode('canvas');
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

  const save = async (): Promise<void> => {
    let final = spec;
    if (mode === 'yaml') {
      try {
        final = parseChainSpec(yamlText);
      } catch (e) {
        message.error(errMsg(e, 'YAML 解析失败'));
        return;
      }
    }
    if (!canSave) {
      message.warning(problems.length > 0 ? `校验未通过（${problems.length} 项），见右侧问题清单` : 'slug 须匹配 workflow/custom/[a-z0-9-]+');
      return;
    }
    setSaving(true);
    try {
      const spec_yaml = dumpChainSpec(mergedSpec(final));
      if (creating) {
        if (!isAdmin && !teamId) {
          message.warning('成员建链须挂本队（团队=资产归属，产出会话落团）');
          setSaving(false);
          return;
        }
        await chainsApi.createChain({ slug: slug.trim(), name: name.trim(), description: description.trim(), spec_yaml, team_id: teamId ?? '' });
        message.success('工作流已创建（默认停用，启用后可触发）');
      } else if (chain) {
        await chainsApi.updateChain(chain.id, { name: name.trim(), description: description.trim(), spec_yaml });
        message.success('工作流已更新');
      }
      onClose();
      onSaved();
    } catch (e) {
      message.error(errMsg(e, '保存失败'));
    } finally {
      setSaving(false);
    }
  };

  return (
    <Drawer
      title={creating ? '新建工作流（画布）' : `编辑工作流：${chain?.slug ?? ''}`}
      width={Math.min(1180, window.innerWidth - 48)}
      open={open}
      destroyOnClose
      onClose={onClose}
      extra={
        <Space>
          <Button onClick={onClose}>取消</Button>
          <Tooltip title={canSave ? '' : slugInvalid ? 'slug 须匹配 workflow/custom/[a-z0-9-]+' : '存在校验问题，见右侧清单'}>
            <Button type="primary" loading={saving} disabled={!canSave} onClick={() => void save()}>
              保存
            </Button>
          </Tooltip>
        </Space>
      }
    >
      <div style={{ display: 'flex', flexDirection: 'column', gap: 8, height: '100%' }}>
        {creating && (
          <div>
            <Space size={8} align="baseline" wrap>
              <Typography.Text strong style={{ fontSize: 12 }}>
                用一句话创建
              </Typography.Text>
              <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                可跳过——生成草稿回填后可修改，人工确认后才保存；不满意可改话术重新生成
              </Typography.Text>
            </Space>
            <Input.Search
              style={{ marginTop: 4 }}
              enterButton={nlLoading ? '生成中…' : '生成草稿'}
              disabled={nlLoading}
              value={nlText}
              onChange={(e) => setNlText(e.target.value)}
              onSearch={() => generateDraft()}
              maxLength={1000}
              placeholder="例：先做内存分析，发现泄漏就通知我，最后生成一份处置建议"
            />
            {nlIssues && (
              <Alert
                type="error"
                showIcon
                closable
                onClose={() => setNlIssues(null)}
                style={{ marginTop: 6 }}
                message="生成的草稿未过校验"
                description={
                  <ul style={{ margin: 0, paddingLeft: 18 }}>
                    {nlIssues.map((iss, k) => (
                      <li key={k}>{iss}</li>
                    ))}
                  </ul>
                }
              />
            )}
          </div>
        )}
        <Space wrap>
          <Input
            style={{ width: 230 }}
            addonBefore="slug"
            disabled={!creating}
            value={slug}
            placeholder="workflow/custom/disk-triage"
            onChange={(e) => setSlug(e.target.value)}
            status={slugInvalid ? 'error' : undefined}
          />
          <Input style={{ width: 180 }} addonBefore="名称" value={name} onChange={(e) => setName(e.target.value)} />
          {creating && (
            <Select
              style={{ width: 190 }}
              allowClear={isAdmin}
              placeholder={isAdmin ? '团队（空=全局）' : '所属团队（必选）'}
              value={teamId}
              onChange={(v) => setTeamId(v)}
              options={teamOptions}
            />
          )}
          <Input
            style={{ width: 280 }}
            addonBefore="描述"
            value={description}
            placeholder="告警进来自动分诊，低置信才人工介入"
            onChange={(e) => setDescription(e.target.value)}
          />
          <Segmented
            value={mode}
            onChange={(v) => switchMode(v as 'canvas' | 'yaml')}
            options={[
              { value: 'canvas', label: '拓扑画布', icon: <ApartmentOutlined /> },
              { value: 'yaml', label: 'YAML', icon: <CodeOutlined /> },
            ]}
          />
        </Space>

        {mode === 'canvas' ? (
          <div style={{ display: 'flex', gap: 8, flex: 1, minHeight: 0 }}>
            <div style={{ flex: 1, display: 'flex', flexDirection: 'column', gap: 6, minWidth: 0 }}>
              <Space size={4} wrap>
                <Dropdown
                  menu={{
                    items: TYPE_OPTIONS.map((o) => ({ key: o.value, label: o.label, icon: TYPE_ICONS[o.value as ChainNodeType] })),
                    onClick: ({ key }) => addNode(key),
                  }}
                >
                  <Button size="small" type="primary" ghost icon={<PlusOutlined />}>
                    {selected ? '在此之后添加节点' : '添加节点'}
                  </Button>
                </Dropdown>
                {selectedStep && (selectedStep.type || 'agent') === 'condition' && (
                  <>
                    <Button size="small" icon={<PlusOutlined />} onClick={() => addToContainer(-1)}>
                      命中分支加步骤
                    </Button>
                    <Button size="small" icon={<PlusOutlined />} onClick={() => addToContainer(-2)}>
                      否则分支加步骤
                    </Button>
                  </>
                )}
                <span style={{ flex: 1 }} />
                <Tag color={nodeCount > CHAIN_NODE_MAX ? 'red' : 'default'}>
                  扁平节点 {nodeCount}/{CHAIN_NODE_MAX}
                </Tag>
                <Button size="small" icon={<SafetyOutlined />} loading={validating} onClick={() => void serverValidate()}>
                  服务端校验
                </Button>
                <Button size="small" icon={<ReloadOutlined />} onClick={() => canvasRef.current?.fit()}>
                  适应画布
                </Button>
                <Button size="small" onClick={() => canvasRef.current?.zoom(1 / 1.2)}>
                  −
                </Button>
                <Button size="small" onClick={() => canvasRef.current?.zoom(1.2)}>
                  ＋
                </Button>
              </Space>
              <ChainCanvas
                ref={canvasRef}
                spec={spec}
                expertNames={expertNames}
                problems={problems}
                selected={selected}
                onSelect={setSelected}
                fitKey={open ? (creating ? 'new' : chain?.id ?? '') : 'closed'}
              />
            </div>

            <div className="dag-panel">
              {selectedStep ? (
                <>
                  <Space size={6} style={{ marginBottom: 8 }}>
                    <Tag color={chainTypeMeta(selectedStep.type || 'agent')?.color} style={{ margin: 0 }}>
                      {chainTypeMeta(selectedStep.type || 'agent')?.label}
                    </Tag>
                    <Typography.Text type="secondary" code style={{ fontSize: 12 }}>
                      {selected}
                    </Typography.Text>
                  </Space>
                  <Select style={{ width: '100%' }} value={selectedStep.type || 'agent'} options={TYPE_OPTIONS} onChange={changeType} />
                  <StepPropPanel step={selectedStep} experts={experts} mcps={mcps} onChange={updateSelected} />
                  {(selectedStep.type || 'agent') === 'parallel' && (
                    <div className="dag-branches">
                      <Typography.Text strong style={{ fontSize: 12 }}>
                        并行分支（仅 agent/tool）
                      </Typography.Text>
                      {(selectedStep.branches ?? []).map((b, bi) => (
                        <Space.Compact key={bi} block style={{ marginTop: 4 }}>
                          <Input defaultValue={b.name} placeholder={`分支${bi + 1} 名称`} onBlur={(e) => renameBranchAt(bi, e.target.value)} />
                          <Button icon={<PlusOutlined />} title="分支尾加步骤" onClick={() => addToContainer(bi)} />
                          <Popconfirm title="删除该分支（含分支内步骤）？" onConfirm={() => removeBranchAt(bi)}>
                            <Button danger icon={<DeleteOutlined />} />
                          </Popconfirm>
                        </Space.Compact>
                      ))}
                      <Button size="small" block style={{ marginTop: 4 }} icon={<PlusOutlined />} onClick={addBranchToSelected}>
                        添加分支
                      </Button>
                    </div>
                  )}
                  <Space size={4} style={{ marginTop: 8 }} wrap>
                    <Tooltip title="同层上移">
                      <Button size="small" icon={<ArrowUpOutlined />} onClick={() => moveSelected(-1)} />
                    </Tooltip>
                    <Tooltip title="同层下移">
                      <Button size="small" icon={<ArrowDownOutlined />} onClick={() => moveSelected(1)} />
                    </Tooltip>
                    <Popconfirm title="删除该节点（分支子树一并删除）？" onConfirm={removeSelected}>
                      <Button size="small" danger icon={<StopOutlined />}>
                        删除
                      </Button>
                    </Popconfirm>
                  </Space>
                </>
              ) : (
                <>
                  <Typography.Text strong>节点属性</Typography.Text>
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    点击画布节点编辑；选中后可「在此之后添加节点」。
                  </Typography.Text>
                </>
              )}
              <div style={{ marginTop: 12 }}>
                <Typography.Text strong style={{ fontSize: 12 }}>
                  校验清单（保存前预检，服务端仍全量校验）
                </Typography.Text>
                {problems.length === 0 ? (
                  <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block' }}>
                    ✓ 无问题
                  </Typography.Text>
                ) : (
                  <ul className="dag-problems">
                    {problems.map((p, i) => {
                      const path = issuePathOf(p);
                      return (
                        <li
                          key={i}
                          style={path ? { cursor: 'pointer' } : undefined}
                          onClick={() => path && setSelected(path)}
                          title={path ? '点击定位该节点' : undefined}
                        >
                          {p}
                        </li>
                      );
                    })}
                  </ul>
                )}
                {serverCheck &&
                  (serverCheck.ok ? (
                    <Alert
                      type="success"
                      showIcon
                      style={{ marginTop: 8 }}
                      message="服务端校验通过，链结构如下"
                      description={
                        <pre className="mono" style={{ margin: 0, fontSize: 12, whiteSpace: 'pre-wrap' }}>
                          {serverCheck.outline}
                        </pre>
                      }
                    />
                  ) : (
                    <Alert
                      type="error"
                      showIcon
                      style={{ marginTop: 8 }}
                      message="服务端校验未通过"
                      description={
                        <ul style={{ margin: 0, paddingLeft: 18 }}>
                          {serverCheck.issues.map((iss: string, k: number) => {
                            const path = issuePathOf(iss);
                            return (
                              <li
                                key={k}
                                style={{ fontSize: 12, ...(path ? { cursor: 'pointer' } : {}) }}
                                onClick={() => path && setSelected(path)}
                                title={path ? '点击定位该节点' : undefined}
                              >
                                {iss}
                              </li>
                            );
                          })}
                        </ul>
                      }
                    />
                  ))}
              </div>
            </div>
          </div>
        ) : (
          <Input.TextArea
            style={{ flex: 1, fontFamily: 'monospace', fontSize: 12 }}
            value={yamlText}
            onChange={(e) => setYamlText(e.target.value)}
            placeholder="链定义 YAML（slug/steps）"
          />
        )}
      </div>
    </Drawer>
  );
}
