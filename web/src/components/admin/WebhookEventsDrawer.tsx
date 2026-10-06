// 触发留痕抽屉：事件行 state 与加载逻辑内聚；open/source/onClose/canReload 由主面传入（canReload=源仍在列表，平移原 items.find 守卫）。
import { App as AntApp, Button, Drawer, Space, Table, Tag, Tooltip, Typography } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { ReloadOutlined } from '@ant-design/icons';
import { useCallback, useEffect, useState } from 'react';
import { errMsg } from '../../api/client';
import { listWebhookEvents, type WebhookEventView } from '../../api/webhooks';
import { fmtDateTime } from '../../utils/datetime';
import { useAssetNav } from '../../store/assetNavStore';
import { endpointOf } from './webhookHelpers';

interface WebhookEventsDrawerProps {
  open: boolean;
  source: string;
  onClose: () => void;
  /** 源仍在主面列表时才允许刷新（原 items.find 守卫） */
  canReload: boolean;
}

export function WebhookEventsDrawer({ open, source, onClose, canReload }: WebhookEventsDrawerProps) {
  const { message } = AntApp.useApp();
  const openSession = useAssetNav((s) => s.openSession);
  const [rows, setRows] = useState<WebhookEventView[]>([]);

  const load = useCallback(async (name: string) => {
    try {
      const res = await listWebhookEvents(name);
      setRows(res.items ?? []);
    } catch (e) {
      message.error(errMsg(e, '触发留痕加载失败'));
    }
  }, [message]);

  // 打开即装载（原 openEvents 清空+拉取时序；关闭清空平移原 onClose 置空）
  useEffect(() => {
    if (open) {
      setRows([]);
      void load(source);
    } else {
      setRows([]);
    }
  }, [open, source, load]);

  const eventColumns: ColumnsType<WebhookEventView> = [
    { title: '时间', dataIndex: 'created_at', width: 150, render: (v: string) => fmtDateTime(v, '—') },
    {
      title: '结果',
      dataIndex: 'status',
      width: 120,
      render: (v: string, r) =>
        v === 'accepted'
          ? <Tag color="green" style={{ marginRight: 0 }}>已建会话</Tag>
          : <Tooltip title={r.reason}><Tag color="red" style={{ marginRight: 0 }}>拒绝</Tag></Tooltip>,
    },
    {
      title: '会话',
      dataIndex: 'session_id',
      width: 190,
      render: (v: string) =>
        v ? (
          <a onClick={() => openSession(v)} title="打开会话详情">
            <code style={{ fontSize: 12 }}>{v}</code>
          </a>
        ) : (
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>—</Typography.Text>
        ),
    },
    {
      title: '载荷',
      dataIndex: 'payload',
      ellipsis: true,
      render: (v: string) =>
        v ? (
          <Typography.Text style={{ fontSize: 12 }} ellipsis={{ tooltip: v }} copyable={{ text: v }}>
            {v}
          </Typography.Text>
        ) : (
          '—'
        ),
    },
  ];

  return (
    <Drawer
      title={
        <Space size={10}>
          <span>触发留痕：{source}</span>
          <code style={{ fontSize: 12, fontWeight: 400 }}>POST {endpointOf(source)}</code>
        </Space>
      }
      width={760}
      open={open}
      onClose={onClose}
      extra={
        <Button
          size="small"
          icon={<ReloadOutlined />}
          onClick={() => {
            if (canReload) {
              setRows([]);
              void load(source);
            }
          }}
        >
          刷新
        </Button>
      }
    >
      <Table
        size="small"
        rowKey="id"
        columns={eventColumns}
        dataSource={rows}
        pagination={{ pageSize: 20 }}
        locale={{ emptyText: '暂无触发记录——外部系统首次 POST 后这里会出现送达/建会话结果' }}
      />
    </Drawer>
  );
}
