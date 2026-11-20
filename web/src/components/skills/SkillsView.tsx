// 技能管理页：名册（mode/来源/被引用专家）+ 注入模式切换（写回文件+自动重载）+ 全文查看。
// 完整版规划 Phase E：成熟度总览、弃用置顶迁移黄条、provides 能力标签（另有 N 个实现）、
// 血缘「跳转对侧」（MCP 依赖 / 被引用专家可点跳页高亮）。
import { App as AntApp, Button, Drawer, Input, Space, Spin, Switch, Table, Tag, Tooltip, Typography } from 'antd';
import { useEffect, useMemo, useState } from 'react';
import * as invApi from '../../api/inventory';
import { MaturityTag } from '../shared/MaturityTag';
import { RunbookDrawer } from './RunbookDrawer';
import { OneShotDrawer } from './OneShotDrawer';
import { LineageDrawer } from '../lineage/LineageDrawer';
import type { SkillView } from '../../types/api';
import { useAssetNav } from '../../store/assetNavStore';
import { useAssetFocus } from '../../hooks/useAssetFocus';
import { deprecationDaysLeft, maturityStats, providesOwners } from '../../utils/assetView';
import { errMsg } from '../../api/client';
import { useListResource } from '../../hooks/useListResource';
import { BianqueEmpty } from '../shared/BianqueEmpty';
import { itemBlocked, useAssetScopeStore } from '../../store/assetScopeStore';

export function SkillsView() {
  const { message, modal } = AntApp.useApp();
  const [viewing, setViewing] = useState<{ name: string; description: string; mode: string; body: string } | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [creating, setCreating] = useState(false);
  const [oneShot, setOneShot] = useState(false);
  // 血缘抽屉（批次三百二十三）：焦点技能名非空 = 打开装配血缘子图。
  const [lineageFocus, setLineageFocus] = useState<string | null>(null);
  const navigate = useAssetNav((s) => s.navigate);
  const focused = useAssetFocus();
  // 用户可用面（批次六百二十六）：技能表的「对我启用」开关数据源。
  const surface = useAssetScopeStore((s) => s.surface);
  const itemOf = useAssetScopeStore((s) => s.itemOf);
  const setSelf = useAssetScopeStore((s) => s.setSelf);
  const loadScope = useAssetScopeStore((s) => s.load);
  useEffect(() => {
    void loadScope();
  }, [loadScope]);

  const { rows, loading, refetch: fetchList } = useListResource<SkillView>(
    async () => (await invApi.listSkills()).skills,
    '技能名册加载失败',
  );

  // 成熟度总览（名册顶栏统计）+ provides 归属（跨技能重复=人工选型提示）。
  const stats = useMemo(() => maturityStats(rows), [rows]);
  const owners = useMemo(() => providesOwners(rows), [rows]);
  // 弃用置顶：deprecated 排最前（迁移条第一屏可见），其余按名字稳定序。
  const sortedRows = useMemo(
    () =>
      [...rows].sort((a, b) => {
        const da = a.maturity === 'deprecated' ? 0 : 1;
        const db = b.maturity === 'deprecated' ? 0 : 1;
        return da - db || a.name.localeCompare(b.name);
      }),
    [rows],
  );

  const toggleMode = (row: SkillView) => {
    const next = row.mode === 'on_demand' ? 'static' : 'on_demand';
    modal.confirm({
      title: `切换「${row.name}」注入模式为 ${next}？`,
      content:
        next === 'on_demand'
          ? '系统提示只保留技能清单，LLM 判断相关后经 use_skill 工具取全文（省 token；依赖模型自主调用）。'
          : '恢复全文注入（引用该技能的专家系统提示将拼入完整方法论）。',
      okText: '切换并重载',
      onOk: () => {
        setBusy(row.name);
        return invApi
          .setSkillMode(row.name, next)
          .then(() => {
            message.success('已切换并重载生效');
            fetchList();
          })
          .catch((e) => message.error(errMsg(e, '切换失败')))
          .finally(() => setBusy(null));
      },
    });
  };

  const viewContent = (row: SkillView) => {
    setBusy(row.name);
    invApi
      .getSkillContent(row.name)
      .then((r) =>
        setViewing({ name: r.name, description: r.description, mode: r.mode, body: r.body }),
      )
      .catch((e) => {
        message.error(errMsg(e, '全文加载失败'));
        setViewing(null);
      })
      .finally(() => setBusy(null));
  };

  const saveContent = () => {
    if (!viewing) return;
    setSaving(true);
    void invApi
      .setSkillContent(viewing.name, viewing.body)
      .then(() => {
        message.success('技能正文已保存并重载生效');
        setEditingClean(viewing.name);
      })
      .catch((e) => message.error(errMsg(e, '保存失败')))
      .finally(() => setSaving(false));
  };

  // 保存后刷新名册描述（frontmatter 未动，描述不变，重拉一次对齐）
  const setEditingClean = (_name: string) => fetchList();

  // 弃用迁移黄条：替代 + 剩余天数 + 仍被 X 引用（Phase E）。
  const deprecationBanner = (r: SkillView) => {
    if (r.maturity !== 'deprecated') return null;
    const days = deprecationDaysLeft(r.deprecated?.remove_after);
    const parts = [
      r.deprecated?.replaced_by ? `替代 → ${r.deprecated.replaced_by}` : '未指定替代',
      days === null ? '' : days > 0 ? `窗口剩 ${days} 天` : '窗口已到期',
      r.used_by.length > 0 ? `仍被 ${r.used_by.length} 个专家引用` : '无引用（可删除）',
    ].filter(Boolean);
    return <div className="deprecation-banner">{parts.join(' · ')}</div>;
  };

  return (
    <div style={{ flex: 1, overflowY: 'auto', padding: '12px 16px' }}>
      <Space direction="vertical" size={10} style={{ width: '100%' }}>
        <Space style={{ width: '100%', justifyContent: 'space-between' }} align="start">
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            技能随领域包外置（文件管定义）；mode 切换会写回 SKILL.md 并自动重载生效。
            static=全文注入系统提示；on_demand=只注入清单、LLM 经 use_skill 按需取全文。
          </Typography.Text>
          <Space size={4} wrap style={{ flexShrink: 0 }}>
            <Button size="small" onClick={() => setCreating(true)}>
              新建技能
            </Button>
            <Button size="small" type="dashed" onClick={() => setOneShot(true)}>
              一句话创建
            </Button>
            <Typography.Text type="secondary" style={{ fontSize: 11 }}>成熟度总览</Typography.Text>
            <Tag color="orange" style={{ marginRight: 0, fontSize: 11 }}>⚗ {stats.experimental}</Tag>
            <Tag color="green" style={{ marginRight: 0, fontSize: 11 }}>stable {stats.stable}</Tag>
            <Tag color="cyan" style={{ marginRight: 0, fontSize: 11 }}>❄ {stats.frozen}</Tag>
            <Tag color="red" style={{ marginRight: 0, fontSize: 11 }}>⚠ {stats.deprecated}</Tag>
          </Space>
        </Space>
        <Spin spinning={loading}>
          <Table<SkillView>
            size="small"
            rowKey="name"
            dataSource={sortedRows}
            pagination={false}
            // 列宽下限：窄屏时表格横向滚动，而不是把某列压成 0 宽（0 宽 + 无省略
            // ⇒ 长技能名冲出单元格、压到邻列文字上——批次四百零八实弹）。
            scroll={{ x: 1240 }}
            locale={{ emptyText: <BianqueEmpty /> }}
            rowClassName={(r) => (r.name === focused ? 'asset-focus' : '')}
            columns={[
              {
                title: '技能',
                dataIndex: 'name',
                width: 220,
                render: (v: string, r) => (
                  <Space direction="vertical" size={2} style={{ maxWidth: '100%' }}>
                    {/* 这里不用 <Space>：它给每个子项套一层 .ant-space-item（min-width:auto），
                        该层不肯收缩 ⇒ 按钮保持 max-content 宽、长技能名冲出单元格压到描述列。
                        直接用 flex 容器，让「谁收缩」显式可控（批次四百零八实弹）。 */}
                    <div style={{ display: 'flex', alignItems: 'center', gap: 8, maxWidth: '100%', minWidth: 0 }}>
                      <Button
                        type="link"
                        size="small"
                        style={{ padding: 0, flex: '1 1 auto', minWidth: 0, overflow: 'hidden' }}
                        onClick={() => viewContent(r)}
                      >
                        {/* 省略号落在块级子元素上：.ant-btn 是 inline-flex，
                            text-overflow 直接挂按钮不生效（文字是匿名 flex 项）。 */}
                        <Typography.Text ellipsis={{ tooltip: v }} style={{ maxWidth: '100%' }}>
                          ⚡{v}
                        </Typography.Text>
                      </Button>
                      <Tooltip title="装配血缘：谁引用该技能、技能依赖哪些 MCP（1/2 跳焦点子图）">
                        <Button
                          type="link"
                          size="small"
                          style={{ padding: 0, fontSize: 11, flexShrink: 0 }}
                          onClick={() => setLineageFocus(r.name)}
                        >
                          血缘
                        </Button>
                      </Tooltip>
                    </div>
                    {deprecationBanner(r)}
                  </Space>
                ),
              },
              { title: '描述', dataIndex: 'description', ellipsis: true },
              {
                title: '对我启用',
                dataIndex: 'my_enabled',
                width: 96,
                render: (_: unknown, r) => {
                  const it = itemOf('skills', r.name);
                  if (!it) return null;
                  const blocked = itemBlocked(surface, it);
                  return (
                    <Tooltip title={blocked ?? (it.self_disabled ? '我的可用面：已关闭（点击启用）' : '我的可用面：已启用（点击关闭）')}>
                      <span>
                        <Switch
                          size="small"
                          checked={!it.self_disabled}
                          disabled={!!blocked}
                          onChange={(v) => void setSelf('skills', r.name, v)}
                        />
                      </span>
                    </Tooltip>
                  );
                },
              },
              {
                title: '版本/成熟度',
                dataIndex: 'version',
                width: 140,
                render: (_: string, r) => (
                  <Space size={4} wrap>
                    <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                      {r.version || '0.0.0'}
                    </Typography.Text>
                    <MaturityTag
                      maturity={r.maturity}
                      removeAfter={r.deprecated?.remove_after}
                      replacedBy={r.deprecated?.replaced_by}
                    />
                  </Space>
                ),
              },
              {
                title: 'provides',
                dataIndex: 'provides',
                width: 140,
                render: (v?: string[], _r?: SkillView) =>
                  v?.length ? (
                    <Space size={4} wrap>
                      {v.map((p) => {
                        const n = owners[p]?.length ?? 1;
                        return (
                          <Tooltip key={p} title={n > 1 ? `${n} 个技能声明此能力（另有 ${n - 1} 个实现）——仅登记不自动选型，请人工确认` : `能力标签：${p}`}>
                            <Tag color="gold" style={{ marginRight: 0, fontSize: 11 }}>
                              {p}
                              {n > 1 ? ` ×${n}` : ''}
                            </Tag>
                          </Tooltip>
                        );
                      })}
                    </Space>
                  ) : (
                    <Typography.Text type="secondary" style={{ fontSize: 11 }}>（未声明）</Typography.Text>
                  ),
              },
              {
                title: 'MCP 依赖',
                dataIndex: 'requires_mcp',
                width: 180,
                ellipsis: true,
                render: (v?: SkillView['requires_mcp']) =>
                  v?.length ? (
                    <Space direction="vertical" size={0}>
                      {v.map((d) => (
                        <Button
                          key={d.server}
                          type="link"
                          size="small"
                          style={{ padding: 0, fontSize: 11, height: 'auto' }}
                          onClick={() => navigate('mcp', d.server)}
                        >
                          {d.server}
                          {d.min_version ? ` ≥${d.min_version}` : ''}
                          {d.tools?.length ? `（${d.tools.length} 工具）` : ''}
                        </Button>
                      ))}
                    </Space>
                  ) : (
                    <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                      （未声明）
                    </Typography.Text>
                  ),
              },
              {
                title: '注入模式',
                dataIndex: 'mode',
                width: 140,
                render: (m: string, r) => (
                  <Space size={6}>
                    <Tag color={m === 'on_demand' ? 'purple' : 'blue'} style={{ marginRight: 0 }}>
                      {m === 'on_demand' ? '决策式' : '全文注入'}
                    </Tag>
                    <Switch
                      size="small"
                      checked={m === 'on_demand'}
                      disabled={busy === r.name}
                      onChange={() => toggleMode(r)}
                    />
                  </Space>
                ),
              },
              {
                title: '来源',
                dataIndex: 'source',
                width: 90,
                render: (v: string) => <Tag style={{ marginRight: 0 }}>{v}</Tag>,
              },
              {
                title: '被引用专家',
                dataIndex: 'used_by',
                width: 140,
                ellipsis: true,
                render: (v: string[]) =>
                  v.length ? (
                    <Space size={4} wrap>
                      {v.map((slug) => (
                        <Button
                          key={slug}
                          type="link"
                          size="small"
                          style={{ padding: 0, fontSize: 11, height: 'auto' }}
                          onClick={() => navigate('experts', slug)}
                        >
                          {slug}
                        </Button>
                      ))}
                    </Space>
                  ) : (
                    <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                      （储备，未被引用）
                    </Typography.Text>
                  ),
              },
            ]}
          />
        </Spin>
      </Space>
      <Drawer
        title={
          <Space>
            技能正文 · {viewing?.name}
            {viewing && <Tag color={viewing.mode === 'on_demand' ? 'purple' : 'blue'}>{viewing.mode}</Tag>}
          </Space>
        }
        width={760}
        open={!!viewing}
        onClose={() => setViewing(null)}
        extra={
          <Button type="primary" size="small" loading={saving} onClick={saveContent}>
            保存并生效
          </Button>
        }
      >
        {viewing && (
          <Space direction="vertical" style={{ width: '100%' }} size={8}>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {viewing.description || '（无描述）'}——frontmatter（name/mode/description）由平台与模式开关管理，
              这里只编辑正文；保存后自动重载热生效。
            </Typography.Text>
            <Input.TextArea
              value={viewing.body}
              onChange={(e) => setViewing({ ...viewing, body: e.target.value })}
              rows={24}
              style={{ fontFamily: 'monospace', fontSize: 12 }}
            />
          </Space>
        )}
      </Drawer>
      <RunbookDrawer
        open={creating}
        draft={null}
        onClose={() => setCreating(false)}
        onCreated={() => fetchList()}
      />
      <OneShotDrawer
        open={oneShot}
        onClose={() => setOneShot(false)}
        onCreated={() => fetchList()}
      />
      <LineageDrawer focus={lineageFocus} onClose={() => setLineageFocus(null)} />
    </div>
  );
}
