// 技能管理页：名册（mode/来源/被引用专家）+ 注入模式切换（写回文件+自动重载）+ 全文查看。
import { App as AntApp, Button, Drawer, Space, Spin, Switch, Table, Tag, Typography } from 'antd';
import { useEffect, useState } from 'react';
import * as invApi from '../../api/inventory';
import type { SkillView } from '../../types/api';

export function SkillsView() {
  const { message, modal } = AntApp.useApp();
  const [rows, setRows] = useState<SkillView[]>([]);
  const [loading, setLoading] = useState(false);
  const [viewing, setViewing] = useState<{ name: string; content: string } | null>(null);
  const [busy, setBusy] = useState<string | null>(null);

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
      .then((r) => setViewing({ name: r.name, content: r.content }))
      .catch((e) => {
        message.error(e instanceof Error ? e.message : '全文加载失败');
        setViewing(null);
      })
      .finally(() => setBusy(null));
  };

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
        title={`技能全文 · ${viewing?.name ?? ''}`}
        width={720}
        open={!!viewing}
        onClose={() => setViewing(null)}
      >
        <pre style={{ whiteSpace: 'pre-wrap', fontSize: 12 }}>{viewing?.content}</pre>
      </Drawer>
    </div>
  );
}
