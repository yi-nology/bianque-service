// 访问行为日志页（admin-only，spec 2026-09-21-identity-isolation-accesslog §6）：
// 时间/IP/身份/行为/状态/耗时五要素 + 身份/IP 筛选。数据面 /api/v1/access-logs。
import { Button, Input, Table, Tag, Space, App as AntApp } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { useEffect, useState } from 'react';
import { errMsg } from '../../api/client';
import { listAccessLogs } from '../../api/auth';
import type { AccessLogItemView } from '../../api/auth';
import { useAuthStore } from '../../store/authStore';
import { fmtDateTime } from '../../utils/datetime';

const STATUS_COLOR = (s: number) => (s < 400 ? 'green' : s < 500 ? 'orange' : 'red');

export function AccessLogsView() {
  const { message } = AntApp.useApp();
  const refresh = useAuthStore((s) => s.refresh);
  const [items, setItems] = useState<AccessLogItemView[]>([]);
  const [loading, setLoading] = useState(false);
  const [identity, setIdentity] = useState('');
  const [ip, setIp] = useState('');

  const load = async (qIdentity = identity, qIp = ip) => {
    setLoading(true);
    try {
      const res = await listAccessLogs({ identity: qIdentity, ip: qIp, limit: 100 });
      setItems(res.items ?? []);
    } catch (e) {
      // 故障如实显形：此前静默清空列表，服务不可达被伪装成「暂无记录」
      setItems([]);
      message.error(errMsg(e, '访问日志加载失败'));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const columns: ColumnsType<AccessLogItemView> = [
    { title: '时间', dataIndex: 'ts', width: 180, render: (v: string) => fmtDateTime(v) },
    { title: 'IP', dataIndex: 'ip', width: 130, render: (v: string, r) => (v === r.remote_ip ? v : `${v} (${r.remote_ip})`) },
    { title: '身份', dataIndex: 'identity', width: 180, ellipsis: true },
    { title: '角色', dataIndex: 'role', width: 90 },
    {
      // 列宽契约（批次四百七十二）：弹性列必须有显式 width，否则窄容器里被压成 0 宽。
      title: '行为',
      width: 280,
      ellipsis: true,
      render: (_, r) => (
        <span>
          <Tag style={{ marginRight: 6 }}>{r.method}</Tag>
          {r.path}
        </span>
      ),
    },
    { title: '状态', dataIndex: 'status', width: 80, render: (s: number) => <Tag color={STATUS_COLOR(s)}>{s}</Tag> },
    { title: '耗时', dataIndex: 'latency_ms', width: 90, render: (v: number) => `${v}ms` },
  ];

  return (
    <div className="page">
      <Space style={{ marginBottom: 12 }} wrap>
        <Input
          allowClear
          placeholder="按身份筛选（用户名 / anon:<id>）"
          style={{ width: 240 }}
          onChange={(e) => setIdentity(e.target.value)}
          onPressEnter={() => void load()}
        />
        <Input allowClear placeholder="按 IP 筛选" style={{ width: 160 }} onChange={(e) => setIp(e.target.value)} onPressEnter={() => void load()} />
        <Button type="primary" onClick={() => void load()}>
          查询
        </Button>
        <Button onClick={() => void refresh()}>刷新额度</Button>
      </Space>
      <Table
        size="small"
        rowKey="id"
        loading={loading}
        columns={columns}
        dataSource={items}
        pagination={{ pageSize: 50, showSizeChanger: false }}
        scroll={{ x: 1020 }}
        locale={{ emptyText: '暂无记录（行为日志在服务端开启 access_log 后开始采集）' }}
      />
    </div>
  );
}
