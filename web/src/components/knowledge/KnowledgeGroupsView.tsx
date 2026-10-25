// 知识组治理台（批次四百四十九 A2）：把「同输入反复诊断各归档一份」这件事
// 从一次性运维脚本搬到控制台——组视图看得见重复在哪，折叠动作一键可做。
//
// 为什么值得做：飞轮把每个 succeeded 会话都归档成案例，同输入反复诊断会攒出
// 一整组重复副本（>94% 是重复内容，挤占检索 topK）。写入侧有饱和闸增量止血，
// 但存量压缩此前只能靠一次性 CLI ⇒ 治理不可见、不可持续。
//
// 折叠语义（后端口径一致）：**保最新 keep 条，删其余**，至少保留一条；删除复用
// 既有删除通道（文件删除 + 向量面定点删除 + 词料路重建）——不另写删除路径。
import { Button, Card, Empty, InputNumber, Space, Table, Tag, Tooltip, Typography, App as AntApp } from 'antd';
import { FolderOpenOutlined, ReloadOutlined } from '@ant-design/icons';
import { useCallback, useEffect, useState } from 'react';
import {
  collapseKnowledgeGroup,
  listKnowledgeGroups,
  type KnowledgeGroupListView,
  type KnowledgeGroupView,
} from '../../api/knowledge';
import { errMsg } from '../../api/client';
import { fmtDateTime } from '../../utils/datetime';

const fmtTime = (unix: number): string => {
  if (!unix) return '-';
  const d = new Date(unix * 1000);
  return Number.isNaN(d.getTime()) ? '-' : fmtDateTime(d.toISOString());
};

export function KnowledgeGroupsView({ canWrite }: { canWrite: boolean }) {
  const { message, modal } = AntApp.useApp();
  const [data, setData] = useState<KnowledgeGroupListView | null>(null);
  const [loading, setLoading] = useState(false);
  const [busy, setBusy] = useState('');

  const load = useCallback(() => {
    setLoading(true);
    void listKnowledgeGroups()
      .then(setData)
      .catch(() => setData(null))
      .finally(() => setLoading(false));
  }, []);

  useEffect(load, [load]);

  const doCollapse = (g: KnowledgeGroupView, keep: number) => {
    const removeCount = g.cases - keep;
    modal.confirm({
      title: `折叠知识组「${g.title || g.key}」？`,
      content: (
        <div>
          <Typography.Paragraph style={{ marginBottom: 6 }}>
            组内 {g.cases} 个案例，将<strong>保留最新 {keep} 个</strong>、删除其余 {removeCount} 个。
          </Typography.Paragraph>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            删除会同步移除向量面索引（不可恢复）。保留最新的是因为它通常对应最近一次诊断——
            其余案例的内容与它高度重复（同一输入的重复归档）。
            {removeCount >= 100 && (
              <>
                <br />
                ⚠️ 本组有 {removeCount} 个案例将被删除，这是<strong>大批量不可逆</strong>操作——
                建议先展开确认组内案例确实是重复归档。
              </>
            )}
          </Typography.Text>
        </div>
      ),
      okButtonProps: { danger: true },
      okText: '折叠',
      onOk: async () => {
        setBusy(g.key);
        try {
          const r = await collapseKnowledgeGroup(g.key, keep);
          message.success(`已折叠：保留 ${r.kept} 个，删除 ${r.removed} 个`);
          load();
        } catch (e) {
          message.error(errMsg(e, '折叠失败'));
        } finally {
          setBusy('');
        }
      },
    });
  };

  // 折叠保留条数（可改）：超大组（1218 例）默认保留 1 条过于激进 ⇒ 让治理者自己定。
  const [keepN, setKeepN] = useState(1);

  const groups = data?.groups ?? [];

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
      <Card
        size="small"
        title="知识组治理台"
        extra={
          <Space>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {data ? `${data.total_groups} 组 · ${data.total_cases} 个案例` : ''}
              {data && data.cap > 0 ? ` · 飞轮同组上限 ${data.cap}` : ''}
            </Typography.Text>
            {/* 保留条数：超大组（生产最大组 1218 例）保留 1 条过于激进 ⇒ 让治理者自己定 */}
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              折叠保留
            </Typography.Text>
            <InputNumber
              size="small"
              min={1}
              max={99}
              value={keepN}
              onChange={(v) => setKeepN(Math.max(1, Number(v) || 1))}
              style={{ width: 64 }}
            />
            <Button size="small" icon={<ReloadOutlined />} onClick={load} loading={loading} />
          </Space>
        }
      >
        {groups.length === 0 ? (
          <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="暂无知识组——还没有飞轮归档的案例" />
        ) : (
          <Table
            size="small"
            rowKey="key"
            dataSource={groups}
            loading={loading}
            expandable={{
              expandedRowRender: (g) => (
                <Table
                  size="small"
                  rowKey="path"
                  dataSource={g.docs}
                  pagination={false}
                  columns={[
                    {
                      title: '文件',
                      dataIndex: 'name',
                      ellipsis: true,
                      render: (v: string) => (
                        <Typography.Text className="mono" style={{ fontSize: 12 }}>
                          {v}
                        </Typography.Text>
                      ),
                    },
                    {
                      title: '作用域',
                      dataIndex: 'team_slug',
                      width: 100,
                      render: (v: string) => (v ? <Tag color="purple">团队 {v}</Tag> : <Tag>全局</Tag>),
                    },
                    {
                      title: '更新',
                      dataIndex: 'updated_at',
                      width: 150,
                      render: (v: number) => (
                        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                          {fmtTime(v)}
                        </Typography.Text>
                      ),
                    },
                  ]}
                />
              ),
            }}
            pagination={{ pageSize: 10, showSizeChanger: false, showTotal: (n) => `共 ${n} 组` }}
            columns={[
              {
                title: '组（同一用户输入）',
                dataIndex: 'title',
                ellipsis: true,
                width: 300,
                render: (v: string, g) => (
                  <Space direction="vertical" size={0}>
                    <Typography.Text strong style={{ fontSize: 13 }} ellipsis>
                      {v || g.key}
                    </Typography.Text>
                    {/* 归一化键只在与主标题**不同**时显示（多数组二者一致 ⇒ 冗余噪音） */}
                    {g.key && g.key !== v && (
                      <Typography.Text type="secondary" className="mono" style={{ fontSize: 11 }} ellipsis>
                        {g.key}
                      </Typography.Text>
                    )}
                  </Space>
                ),
              },
              {
                title: '案例数',
                dataIndex: 'cases',
                width: 90,
                render: (v: number, g) => (
                  <Space size={4}>
                    <span className="mono">{v}</span>
                    {g.saturated && (
                      <Tooltip title={`已达飞轮同组上限 ${g.cap}——新归档会被饱和闸拦下`}>
                        <Tag color="orange">饱和</Tag>
                      </Tooltip>
                    )}
                  </Space>
                ),
              },
              {
                title: '可折叠',
                dataIndex: 'redundant',
                width: 90,
                // 可折叠数随「保留条数」变（保 keepN 条 ⇒ 删 cases-keepN 个）。
                render: (v: number, g) => <span className="mono">{Math.max(0, g.cases - keepN)}</span>,
              },
              {
                title: '最近更新',
                dataIndex: 'last_at',
                width: 160,
                render: (v: string) => (
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    {v ? fmtDateTime(v) : '-'}
                  </Typography.Text>
                ),
              },
              {
                title: '操作',
                key: 'ops',
                width: 110,
                render: (_, g) =>
                  canWrite && g.redundant > 0 ? (
                    <Button
                      size="small"
                      type="link"
                      icon={<FolderOpenOutlined />}
                      loading={busy === g.key}
                      onClick={() => doCollapse(g, keepN)}
                    >
                      折叠
                    </Button>
                  ) : null,
              },
            ]}
          />
        )}
      </Card>
    </div>
  );
}
