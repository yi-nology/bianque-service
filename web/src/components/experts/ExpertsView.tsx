// 专家页（平台化包管理界面）：route_group 分组名册 + 启停开关 + 重载。
// 启停带确认（停用改变路由语义）；基座锁定项开关禁用；重载失败弹错误清单（旧视图继续服务）。
// 完整版规划 Phase E：重载影响面 Drawer（impact 分组+可跳转）、挂摘弹窗按 provides 分组、
// 血缘跳转 focus 高亮。
import { Alert, App as AntApp, Button, Checkbox, Collapse, Empty, Input, Modal, Space, Spin, Tag, Typography } from 'antd';
import { ReloadOutlined } from '@ant-design/icons';
import { useEffect, useMemo, useState } from 'react';
import { useExpertsStore } from '../../store/expertsStore';
import { useAssetScopeStore } from '../../store/assetScopeStore';
import { useAuthStore } from '../../store/authStore';
import { useSessionStore } from '../../store/sessionStore';
import { useAssetNav } from '../../store/assetNavStore';
import { useChainDraftStore } from '../../store/chainDraftStore';
import { expertFlowDraft } from '../../utils/expertFlowDraft';
import type { ExpertSkillView, ExpertView } from '../../types/api';
import { ExpertCard } from './ExpertCard';
import { CreateSessionModal } from '../session/CreateSessionModal';
import { ImpactDrawer } from '../shared/ImpactDrawer';
import { LineageDrawer } from '../lineage/LineageDrawer';
import { useAssetFocus } from '../../hooks/useAssetFocus';
import { GROUP_NAMES } from './registry';
import { confirmOnDisable } from '../shared/confirmOnDisable';

const GROUP_ORDER = ['security', 'system', 'storage', 'network', 'middleware', 'tooling', 'knowledge', 'status_query'];

function groupLabel(g: string): string {
  return GROUP_NAMES[g] ?? g;
}

function sortGroups(groups: string[]): string[] {
  return [...groups].sort((a, b) => {
    const ia = GROUP_ORDER.indexOf(a);
    const ib = GROUP_ORDER.indexOf(b);
    return (ia < 0 ? 99 : ia) - (ib < 0 ? 99 : ib) || a.localeCompare(b);
  });
}

export function ExpertsView() {
  const { message, modal } = AntApp.useApp();
  const { experts, groups, allSkills, loading, loaded, loadError, reloadWarnings, reloadImpact, reloadExpertCount, loadExperts, toggle, reload, setSkills } =
    useExpertsStore();
  // 技能挂摘弹窗状态：编辑目标 + 勾选集（覆盖集；「恢复文件默认」走 reset）
  const [editing, setEditing] = useState<ExpertView | null>(null);
  // 挂摘弹窗技能过滤（视觉评审：196 项无搜索不可用）。
  const [skillFilter, setSkillFilter] = useState('');
  const [checked, setChecked] = useState<string[]>([]);
  // 影响面 Drawer（reload 成功且有 impact/警告时弹出）
  const [impactOpen, setImpactOpen] = useState(false);
  const focused = useAssetFocus();
  // 专家「对话」入口（专家粘性会话）：slug 非空 = 打开绑定该专家的建会话弹窗。
  const [chatExpert, setChatExpert] = useState<string | null>(null);
  // 血缘抽屉（批次三百二十三）：焦点 slug 非空 = 打开装配血缘子图。
  const [lineageFocus, setLineageFocus] = useState<string | null>(null);
  const selectSession = useSessionStore((s) => s.selectSession);
  const navigate = useAssetNav((s) => s.navigate);

  // 「生成操作流程链」（P3，spec 2026-09-30-chain-skill-pin）：按已挂技能顺序预填
  // 钉扎草稿 → 跨页递给链编辑器（chainDraftStore 读后清）；保存仍走全量校验。
  const makeFlowChain = (e: ExpertView): void => {
    const { spec, truncated, skillCount } = expertFlowDraft(e);
    useChainDraftStore.getState().setDraft({ spec, sourceExpert: e.slug });
    if (truncated) {
      message.warning(`技能数超出链节点预算，草稿已截取前 ${skillCount} 个技能（可在编辑器调整）`);
    }
    navigate('workflows');
  };

  useEffect(() => {
    if (!loaded) void loadExperts();
  }, [loaded, loadExperts]);
  // 用户可用面（批次六百二十六）：专家卡片的「对我启用」开关数据源。
  const loadScope = useAssetScopeStore((s) => s.load);
  useEffect(() => {
    void loadScope();
  }, [loadScope]);
  // 登录态变化即重拉名册（视觉评审：登录后陈旧的「加载失败」告示需手动重试才消）。
  const role = useAuthStore((s) => s.role);
  useEffect(() => {
    if (role !== 'anonymous') void loadExperts();
  }, [role, loadExperts]);

  // 挂摘弹窗按 provides 分组浏览（Phase D2：辅助人工选型，不做自动选型）。
  const groupedSkillOptions = useMemo(() => {
    const byProvide = new Map<string, ExpertSkillView[]>();
    const plain: ExpertSkillView[] = [];
    for (const s of allSkills) {
      const ps = (s.provides ?? []).filter(Boolean);
      if (ps.length === 0) {
        plain.push(s);
        continue;
      }
      for (const p of ps) {
        if (!byProvide.has(p)) byProvide.set(p, []);
        byProvide.get(p)!.push(s);
      }
    }
    const sections: { key: string; label: string; skills: ExpertSkillView[] }[] = [];
    for (const [p, list] of byProvide) {
      // 重复 provides（×N）提示多实现——人工确认选型。
      sections.push({ key: `p:${p}`, label: `${p}${list.length > 1 ? `（${list.length} 个实现）` : ''}`, skills: list });
    }
    if (plain.length) sections.push({ key: 'plain', label: '未声明 provides', skills: plain });
    // 同一技能可能出现在多个 provide 组——只保留首个出现（避免重复勾选歧义）。
    const seen = new Set<string>();
    return sections
      .map((sec) => ({ ...sec, skills: sec.skills.filter((s) => !seen.has(s.name) && seen.add(s.name)) }))
      .filter((sec) => sec.skills.length > 0);
  }, [allSkills]);

  const filteredSkillSections = useMemo(() => {
    const kw = skillFilter.trim().toLowerCase();
    if (!kw) return groupedSkillOptions;
    return groupedSkillOptions
      .map((sec) => ({
        ...sec,
        skills: sec.skills.filter(
          (s) => s.name.toLowerCase().includes(kw) || (s.description ?? '').toLowerCase().includes(kw),
        ),
      }))
      .filter((sec) => sec.skills.length > 0);
  }, [groupedSkillOptions, skillFilter]);

  const toggleSkill = (name: string, on: boolean) => {
    setChecked((prev) => (on ? [...prev, name] : prev.filter((n) => n !== name)));
  };

  const openSkillsEditor = (expert: ExpertView) => {
    setEditing(expert);
    setChecked(expert.skills?.map((s) => s.name) ?? []);
  };

  const saveSkills = (reset: boolean) => {
    if (!editing) return;
    const slug = editing.slug;
    void setSkills(slug, reset ? [] : checked, reset).then((ok) => {
      if (ok) message.success(reset ? '已恢复文件默认技能组合' : '技能组合已生效（新会话即时使用）');
      else message.error('保存失败，已回滚显示');
      setEditing(null);
      setSkillFilter('');
    });
  };

  const onToggle = (expert: ExpertView, enabled: boolean) => {
    const apply = () =>
      void toggle(expert.slug, enabled).then((ok) => {
        if (ok) {
          message.success(enabled ? `已启用 ${expert.name}` : `已停用 ${expert.name}（路由即刻走兜底）`);
        } else {
          message.error('操作失败，已回滚显示');
        }
      });
    confirmOnDisable(modal, enabled, {
      title: `停用「${expert.name}」？`,
      content: '停用后路由立即不再命中该专家，相关请求走兜底路径（决策树可见插拔留痕）。已运行会话不中断。',
      okText: '停用',
    }, apply);
  };

  const onReload = () => {
    void reload().then((ok) => {
      if (ok) {
        // 有影响面或警告 → Drawer 呈现（逐条可跳转定位）；完全干净 → 轻提示。
        if (useExpertsStore.getState().reloadImpact.length > 0 || useExpertsStore.getState().reloadWarnings.length > 0) {
          setImpactOpen(true);
        } else {
          message.success('专家包已重载（无可观察变化）');
        }
      } else {
        message.error('重载失败：领域包校验未通过，旧视图继续服务');
      }
    });
  };

  if (loading && !loaded) {
    return (
      <div style={{ flex: 1, display: 'grid', placeItems: 'center' }}>
        <Spin tip="加载专家名册…" />
      </div>
    );
  }

  const items = sortGroups(groups).map((g) => {
    const members = experts.filter((e) => e.route_group === g);
    const enabledCount = members.filter((e) => e.enabled).length;
    return {
      key: g,
      label: (
        <span>
          {groupLabel(g)}
          <Typography.Text type="secondary" style={{ fontSize: 11, marginLeft: 8 }}>
            {enabledCount}/{members.length} 启用
          </Typography.Text>
        </span>
      ),
      children: (
        <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(320px, 1fr))', gap: 8 }}>
          {members.map((e) => (
            <ExpertCard key={e.slug} expert={e} focused={focused === e.slug} onToggle={(slug, enabled) => onToggle(e, enabled)} onEditSkills={openSkillsEditor} onChat={setChatExpert} onMakeChain={makeFlowChain} onLineage={(x) => setLineageFocus(x.slug)} />
          ))}
        </div>
      ),
    };
  });
  // 未登记路由的条目（引擎节点等）归入「其他」。
  const ungrouped = experts.filter((e) => !e.route_group || e.route_group === '-');
  if (ungrouped.length > 0) {
    items.push({
      key: '-',
      label: (
        <span>
          其他
          <Typography.Text type="secondary" style={{ fontSize: 11, marginLeft: 8 }}>
            {ungrouped.filter((e) => e.enabled).length}/{ungrouped.length} 启用
          </Typography.Text>
        </span>
      ),
      children: (
        <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(320px, 1fr))', gap: 8 }}>
          {ungrouped.map((e) => (
            <ExpertCard key={e.slug} expert={e} focused={focused === e.slug} onToggle={(slug, enabled) => onToggle(e, enabled)} onEditSkills={openSkillsEditor} onChat={setChatExpert} onMakeChain={makeFlowChain} onLineage={(x) => setLineageFocus(x.slug)} />
          ))}
        </div>
      ),
    });
  }

  return (
    <div style={{ flex: 1, overflowY: 'auto', padding: '12px 16px' }}>
      <Space direction="vertical" size={10} style={{ width: '100%' }}>
        <Space style={{ width: '100%', justifyContent: 'space-between' }}>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            专家定义外置于 experts/ 领域包（文件管定义、页面管启停）；新增专家无需改动前端。
          </Typography.Text>
          <Button icon={<ReloadOutlined />} size="small" loading={loading} onClick={onReload}>
            重载专家包
          </Button>
        </Space>
        {reloadWarnings.map((w, i) => (
          <Alert key={i} type="warning" showIcon message={w} />
        ))}
        {loadError && (
          <Alert
            type="error"
            showIcon
            message="专家名册加载失败"
            description={loadError}
            action={<Button size="small" onClick={() => void loadExperts()}>重试</Button>}
          />
        )}
        {!loadError && experts.length === 0 ? (
          <Empty description="名册为空（experts 目录为空？点「重载专家包」或重启触发种子落盘）" />
        ) : (
          <Collapse
            size="small"
            defaultActiveKey={items.map((i) => i.key)}
            items={items}
          />
        )}
        {items.length > 0 && (
          <Typography.Text type="secondary" style={{ fontSize: 11 }}>
            <Tag style={{ marginRight: 4 }}>提示</Tag>
            停用立即生效：决策树中可见「插拔闸门」留痕；基座（🔒）不可停用；重装同名包将重置为启用。
          </Typography.Text>
        )}
      </Space>
      <Modal
        open={!!editing}
        title={`技能挂摘 · ${editing?.name ?? ''}`}
        okText="保存组合"
        cancelText="取消"
        onOk={() => saveSkills(false)}
        onCancel={() => {
          setEditing(null);
          setSkillFilter('');
        }}
        footer={[
          <Button
            key="reset"
            onClick={() => saveSkills(true)}
            disabled={!editing?.overridden}
          >
            恢复文件默认
          </Button>,
          <Button
            key="cancel"
            onClick={() => {
              setEditing(null);
              setSkillFilter('');
            }}
          >
            取消
          </Button>,
          <Button key="save" type="primary" onClick={() => saveSkills(false)}>
            保存组合
          </Button>,
        ]}
      >
        <Typography.Paragraph type="secondary" style={{ fontSize: 12 }}>
          勾选即该专家的技能组合（跨包自由选取），保存后立即生效；「恢复文件默认」清除页面覆盖、回到 agent.yaml 声明。
          按 provides 能力分组浏览——同名能力多实现时请人工确认选型。
        </Typography.Paragraph>
        <Input
          placeholder="按技能名 / 描述过滤…"
          allowClear
          value={skillFilter}
          onChange={(e) => setSkillFilter(e.target.value)}
          style={{ marginBottom: 8 }}
        />
        <Space direction="vertical" size={10} style={{ width: '100%', maxHeight: 420, overflowY: 'auto' }}>
          {filteredSkillSections.length === 0 && (
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>无匹配技能（已勾选的不受过滤影响，保存时仍保留）</Typography.Text>
          )}
          {filteredSkillSections.map((sec) => (
            <div key={sec.key}>
              <Typography.Text type="secondary" style={{ fontSize: 11, display: 'block', marginBottom: 4 }}>
                <Tag color="gold" style={{ marginRight: 4, fontSize: 10 }}>{sec.label}</Tag>
                {sec.skills.length} 技能
              </Typography.Text>
              {sec.skills.map((s) => (
                <Checkbox
                  key={s.name}
                  checked={checked.includes(s.name)}
                  onChange={(e) => toggleSkill(s.name, e.target.checked)}
                  style={{ display: 'flex', marginInlineStart: 0, marginBottom: 4 }}
                >
                  <span style={{ fontSize: 12 }}>
                    {s.name}
                    {s.description ? <Typography.Text type="secondary" style={{ fontSize: 11 }}>（{s.description}）</Typography.Text> : null}
                    {s.version && s.version !== '0.0.0' ? <Tag style={{ marginRight: 0, marginLeft: 4, fontSize: 10 }}>v{s.version}</Tag> : null}
                  </span>
                </Checkbox>
              ))}
            </div>
          ))}
        </Space>
      </Modal>
      <ImpactDrawer
        open={impactOpen}
        expertCount={reloadExpertCount}
        warnings={reloadWarnings}
        impact={reloadImpact}
        onClose={() => setImpactOpen(false)}
      />
      <CreateSessionModal
        open={!!chatExpert}
        pinnedExpert={chatExpert ?? undefined}
        onClose={() => setChatExpert(null)}
        onCreated={(id) => {
          selectSession(id);
          navigate('sessions');
          setChatExpert(null);
          message.success('绑定专家会话已创建，等待编排');
        }}
      />
      <LineageDrawer focus={lineageFocus} onClose={() => setLineageFocus(null)} />
    </div>
  );
}
