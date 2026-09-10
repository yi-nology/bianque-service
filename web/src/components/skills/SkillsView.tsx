// 技能管理页：名册（mode/来源/被引用专家）+ 注入模式切换（写回文件+自动重载）+ 全文查看。
import { App as AntApp, Button, Drawer, Input, Space, Spin, Switch, Table, Tag, Typography } from 'antd';
import { useEffect, useState } from 'react';
import * as invApi from '../../api/inventory';
import type { SkillView } from '../../types/api';

export function SkillsView() {
  const { message, modal } = AntApp.useApp();
  const [rows, setRows] = useState<SkillView[]>([]);
  const [loading, setLoading] = useState(false);
  const [viewing, setViewing] = useState<{ name: string; description: string; mode: string; body: string } | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);

  const fetchList = () => {
    setLoading(true);
    void invApi
      .listSkills()
      .then((r) => setRows(r.skills))
      .catch(() => message.error('技能名册加载失败'))
      .finally(() => setLoading(false));
  };

  useEffect(fetchList, []); // eslint-disable-line react-hooks/exhaustive-deps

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
          .catch((e) => message.error(e instanceof Error ? e.message : '切换失败'))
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
        message.error(e instanceof Error ? e.message : '全文加载失败');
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
      .catch((e) => message.error(e instanceof Error ? e.message : '保存失败'))
      .finally(() => setSaving(false));
  };

  // 保存后刷新名册描述（frontmatter 未动，描述不变，重拉一次对齐）
  const setEditingClean = (_name: string) => fetchList();

  return (
    <div style={{ flex: 1, overflowY: 'auto', padding: '12px 16px' }}>
      <Space direction="vertical" size={10} style={{ width: '100%' }}>
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          技能随领域包外置（文件管定义）；mode 切换会写回 SKILL.md 并自动重载生效。
          static=全文注入系统提示；on_demand=只注入清单、LLM 经 use_skill 按需取全文。
        </Typography.Text>
        <Spin spinning={loading}>
          <Table<SkillView>
            size="small"
            rowKey="name"
            dataSource={rows}
            pagination={false}
            columns={[
              {
                title: '技能',
                dataIndex: 'name',
                render: (v: string, r) => (
                  <Button type="link" size="small" style={{ padding: 0 }} onClick={() => viewContent(r)}>
                    ⚡{v}
                  </Button>
                ),
              },
              { title: '描述', dataIndex: 'description', ellipsis: true },
              {
                title: '注入模式',
                dataIndex: 'mode',
                width: 160,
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
                width: 110,
                render: (v: string) => <Tag style={{ marginRight: 0 }}>{v}</Tag>,
              },
              {
                title: '被引用专家',
                dataIndex: 'used_by',
                ellipsis: true,
                render: (v: string[]) =>
                  v.length ? (
                    <Typography.Text style={{ fontSize: 11 }}>{v.join('、')}</Typography.Text>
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
    </div>
  );
}
