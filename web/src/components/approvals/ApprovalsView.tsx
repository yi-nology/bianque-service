// 审批中心页（对标 OpenOcta approvals view）：跨会话审批单集中浏览 + 行展开复用
// ApprovalCard 做决策（L4 双确认/倒计时/方案详情全在卡内，不重复实现）。
// 10s 轮询兜住卡内决策后的列表状态收敛；行点会话列跳会话时间线。
import { App as AntApp, Button, Table, Tabs, Tag, Tooltip, Typography } from 'antd';
import { ReloadOutlined } from '@ant-design/icons';
import { useEffect, useState } from 'react';
import { listApprovals } from '../../api/approvals';
import type { ApprovalView } from '../../types/api';
import { useAssetNav } from '../../store/assetNavStore';
import { useSessionStore } from '../../store/sessionStore';
import { ApprovalCard } from '../timeline/ApprovalCard';
import { RiskTag } from '../shared/RiskTag';
import { BianqueEmpty } from '../shared/BianqueEmpty';

const POLL_MS = 10_000;

const TABS: { key: string; label: string }[] = [
  { key: 'pending', label: '待审批' },
  { key: 'approved', label: '已批准' },
  { key: 'rejected', label: '已驳回' },
  { key: 'expired', label: '已过期' },
  { key: 'cancelled', label: '已取消' },
  { key: '', label: '全部' },
];

function fmtTime(s: string): string {
  const t = new Date(s).getTime();
  return Number.isNaN(t) ? s || '-' : new Date(t).toLocaleString();
}

export function ApprovalsView() {
  const { message } = AntApp.useApp();
  const navigate = useAssetNav((s) => s.navigate);
  const selectSession = useSessionStore((s) => s.selectSession);
  const [tab, setTab] = useState('pending');
  const [rows, setRows] = useState<ApprovalView[]>([]);
  const [total, setTotal] = useState(0);
  const [loading, setLoading] = useState(false);

  const fetchList = (status = tab) => {
    setLoading(true);
    void listApprovals(status)
      .then((r) => {
        setRows(r.items ?? []);
        setTotal(r.total ?? 0);
      })
      .catch((e) => message.error(e instanceof Error ? e.message : '审批单加载失败'))
      .finally(() => setLoading(false));
  };

  useEffect(() => {
    fetchList(tab);
    const timer = setInterval(() => {
      if (!document.hidden) fetchList(tab);
    }, POLL_MS);
    return () => clearInterval(timer);
  }, [tab]); // eslint-disable-line react-hooks/exhaustive-deps

  const gotoSession = (sessionID: string) => {
    if (!sessionID) return;
    navigate('sessions');
    void selectSession(sessionID);
  };

  return (
    <div style={{ flex: 1, overflowY: 'auto', padding: 16 }}>
      <Tabs
        activeKey={tab}
        onChange={(k) => setTab(k)}
        tabBarExtraContent={
          <Button size="small" icon={<ReloadOutlined />} onClick={() => fetchList(tab)} loading={loading}>
            刷新
          </Button>
        }
        items={TABS.map((t) => ({ key: t.key, label: t.label }))}
      />
      <Table<ApprovalView>
        size="small"
        rowKey="approval_id"
        loading={loading}
        dataSource={rows}
        locale={{
          emptyText: (
            <div style={{ padding: '24px 0' }}>
              <BianqueEmpty />
              <Typography.Text type="secondary">
                {tab === 'pending' ? '当前没有待审批的高危操作' : '暂无记录'}
              </Typography.Text>
            </div>
          ),
        }}
        pagination={{ pageSize: 20, total, showSizeChanger: false, showTotal: (n) => `共 ${n} 单` }}
        expandable={{
          expandedRowRender: (r) => (
            <ApprovalCard
              approval={r}
              onDecided={(fresh) => {
                // 决策即时收敛：pending Tab 下该行语义已离开（移除+总数递减），其余 Tab 原位替换
                if (tab === 'pending' && fresh.status !== 'pending') {
                  setRows((rs) => rs.filter((x) => x.approval_id !== fresh.approval_id));
                  setTotal((t) => Math.max(0, t - 1));
                } else {
                  setRows((rs) => rs.map((x) => (x.approval_id === fresh.approval_id ? fresh : x)));
                }
              }}
            />
          ),
          rowExpandable: () => true,
        }}
        onRow={(r) => ({ style: { cursor: r.session_id ? 'default' : undefined } })}
        columns={[
          {
            title: '创建时间',
            dataIndex: 'created_at',
            key: 'created',
            width: 150,
            render: (v: string) => <span className="mono" style={{ fontSize: 12 }}>{fmtTime(v)}</span>,
          },
          {
            title: '操作类型',
            dataIndex: 'request_type',
            key: 'request_type',
            width: 130,
            render: (v: string) => (v ? <Tag style={{ marginRight: 0 }}>{v}</Tag> : '-'),
          },
          { title: '风险', dataIndex: 'risk_level', key: 'risk', width: 100, render: (v: number) => <RiskTag level={v} /> },
          {
            title: '审批单号',
            dataIndex: 'approval_id',
            key: 'approval_id',
            width: 220,
            render: (v: string) => (
              <Typography.Text copyable={{ tooltips: ['复制', '已复制'] }} className="mono" style={{ fontSize: 12 }}>
                {v}
              </Typography.Text>
            ),
          },
          {
            title: '会话',
            key: 'session',
            width: 180,
            // 全站会话口径 = case 短码（与会话列表一致）；跳转仍按 session_id
            render: (_, r) => {
              const label = r.case_id || r.session_id;
              if (!r.session_id) return '-';
              return (
                <Tooltip title={r.session_id}>
                  <Button type="link" size="small" style={{ padding: 0 }} onClick={() => gotoSession(r.session_id)}>
                    <span className="mono" style={{ fontSize: 12 }}>
                      {label}
                    </span>
                  </Button>
                </Tooltip>
              );
            },
          },
          {
            title: '状态',
            dataIndex: 'status',
            key: 'status',
            width: 110,
            render: (v: string, r) => {
              if (v === 'pending' && r.l4_first_at) {
                return (
                  <Tooltip title="L4 首次批准已受理，展开行完成第二次确认">
                    <Tag color="orange" style={{ marginRight: 0 }}>
                      待二次确认
                    </Tag>
                  </Tooltip>
                );
              }
              const map: Record<string, { color: string; text: string }> = {
                pending: { color: 'warning', text: '待审批' },
                approved: { color: 'success', text: '已批准' },
                rejected: { color: 'error', text: '已驳回' },
                expired: { color: 'default', text: '已过期' },
                cancelled: { color: 'default', text: '已取消' },
              };
              const st = map[v] ?? { color: 'default', text: v };
              return <Tag color={st.color} style={{ marginRight: 0 }}>{st.text}</Tag>;
            },
          },
          {
            title: '决策',
            key: 'decision',
            render: (_, r) =>
              r.decided_by ? (
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {r.decided_by === 'system_policy' ? (
                    <Tooltip title="操作审计门策略代批（auto/full 模式矩阵放行）：审批单/凭据与人工决策同一语义">
                      <Tag color="blue" style={{ marginRight: 4 }}>
                        系统代批
                      </Tag>
                    </Tooltip>
                  ) : (
                    r.decided_by
                  )}
                  {r.decision_note ? ` · ${r.decision_note}` : ''}
                </Typography.Text>
              ) : (
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {r.status === 'pending' ? '展开行进行批准/驳回' : '-'}
                </Typography.Text>
              ),
          },
        ]}
      />
      <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block', marginTop: 8 }}>
        超时未批的审批单自动驳回（默认拒绝，宁可不执行也不乱执行）；L4 高危需短语二次确认。展开任意行查看方案详情与决策操作。
      </Typography.Text>
    </div>
  );
}
