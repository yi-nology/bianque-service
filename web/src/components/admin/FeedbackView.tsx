// 反馈列表页（admin 面，批次五百五十六 C）：诊断质量反馈的**读面**。
//
// 后端 GET /api/v1/feedback 已实现但界面零出口——报告卡能一键提交意见，
// 提交出去的意见却没有任何地方看得到（此前只有 POST 面）⇒ 本页补这个出口。
// 数据面：/api/v1/feedback（PermFeedbackRead 门；limit 缺省 50、上限 200）。
//
// 列宽契约（承批次四百七十二）：弹性列必须给显式 width，否则窄容器里被压塌。
import { Table, Tag, Tooltip } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { listFeedback } from '../../api/feedback';
import type { FeedbackItemView } from '../../api/feedback';
import { useListResource } from '../../hooks/useListResource';
import { fmtDateTime } from '../../utils/datetime';

// kind 文案映射：⚠️ 后端 kind 是 **string 不是联合类型**（生成件 types/api/feedback.ts
// 的 kind: string）⇒ 未知值不许崩、也不许假装认识它 ⇒ 原样显示 kind。
const kindText = (k: string): string => (k === 'helpful' ? '有帮助' : k === 'issue' ? '有问题' : k);
const kindColor = (k: string): string => (k === 'issue' ? 'orange' : k === 'helpful' ? 'green' : 'default');

export function FeedbackView() {
  // 装载走 useListResource 单源（错误 toast / 401 静默口径与全仓列表页一致）。
  const { rows: items, loading } = useListResource<FeedbackItemView>(
    async () => (await listFeedback()).items ?? [],
    '反馈列表加载失败',
  );

  const columns: ColumnsType<FeedbackItemView> = [
    { title: '时间', dataIndex: 'created_at', width: 170, render: (v: string) => fmtDateTime(v, '—') },
    { title: '提交者', dataIndex: 'creator', width: 140, ellipsis: true },
    {
      title: '类型',
      dataIndex: 'kind',
      width: 100,
      render: (v: string) => <Tag color={kindColor(v)}>{kindText(v)}</Tag>,
    },
    { title: '备注', dataIndex: 'comment', width: 280, ellipsis: true },
    {
      title: '案例号',
      dataIndex: 'case_id',
      width: 140,
      ellipsis: true,
      // case_id 是后端回填的案例号（bq_case 侧）⇒ 与 session_id 并列，便于按案例溯源。
      render: (v: string) => (v ? <code>{v}</code> : '—'),
    },
    {
      title: '报告快照',
      dataIndex: 'report',
      width: 220,
      // report 是提交时的报告首段快照（可能很长）⇒ Tooltip 展示，不把整段铺开；
      // showTitle:false 关掉 antd 自带的 title，避免两层 tooltip 叠出。
      ellipsis: { showTitle: false },
      render: (v: string) =>
        v ? (
          <Tooltip title={v}>
            <span>{v}</span>
          </Tooltip>
        ) : (
          <span style={{ color: 'var(--text-tertiary, #999)' }}>—</span>
        ),
    },
    {
      title: '会话',
      dataIndex: 'session_id',
      width: 180,
      ellipsis: true,
      render: (v: string) => (v ? <code>{v}</code> : '—'),
    },
  ];

  return (
    <div className="page">
      {/* 上限提示（诚实面）：后端 limit 是**回落型**钳制（缺省 50；非正或 >200 回落 50）
          ⇒ 本页展示的是**最近 50 条**。不写这句，读者会把「50 条」当成「全部」。 */}
      <div style={{ color: 'var(--text-tertiary, #999)', fontSize: 12, marginBottom: 8 }}>
        仅显示最近 50 条反馈
      </div>
      <Table
        size="small"
        rowKey="id"
        loading={loading}
        columns={columns}
        dataSource={items}
        pagination={false}
        locale={{ emptyText: '暂无反馈' }}
        scroll={{ x: 1230 }}
      />
    </div>
  );
}
