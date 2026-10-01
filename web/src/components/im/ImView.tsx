// IM 通道页（批次八十二，platform/adminOnly）：通道卡片区 + 会话绑定表 + 回环调试
// 面（注入模拟 IM 发言 / 出站回执流）。真实通道（飞书 WS）经 conf im.channels 配置
// 拉起，本页只读状态；回环面仅回环通道启用时出现。
import { App as AntApp, Button, Card, Col, Flex, Input, Row, Space, Table, Tag, Typography } from 'antd';
import { ReloadOutlined } from '@ant-design/icons';
import type { ColumnsType } from 'antd/es/table';
import { useCallback, useEffect, useRef, useState } from 'react';
import { errMsg } from '../../api/client';
import { listImBindings, listImChannels, listLoopbackOutbox, loopbackInject } from '../../api/im';
import type { ImBindingItem, ImChannelStatus, LoopbackOutboxItem } from '../../api/im';
import { BianqueEmpty } from '../shared/BianqueEmpty';
import { fmtDateTime } from '../../utils/datetime';

const KIND_LABEL: Record<string, string> = {
  loopback: '回环（调试）',
  lark: '飞书',
};

// 区块卡右上角的计数角标（空态不显示，避免「共 0 条」噪音）
function CountExtra({ n }: { n: number }) {
  if (n <= 0) return null;
  return (
    <Typography.Text type="secondary" style={{ fontSize: 12 }}>
      共 {n} 条
    </Typography.Text>
  );
}

export function ImView() {
  const { message } = AntApp.useApp();
  const [channels, setChannels] = useState<ImChannelStatus[]>([]);
  const [bindings, setBindings] = useState<ImBindingItem[]>([]);
  const [outbox, setOutbox] = useState<LoopbackOutboxItem[]>([]);
  const [loading, setLoading] = useState(false);
  const [subject, setSubject] = useState('');
  const [text, setText] = useState('');
  const [busy, setBusy] = useState(false);
  // 注入后延迟刷新的定时器（卸载即清，防已卸载组件 setState/迟到 toast——评审 P2）。
  const reloadTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  useEffect(() => () => { if (reloadTimer.current) clearTimeout(reloadTimer.current); }, []);
  const hasLoopback = channels.some((c) => c.kind === 'loopback');

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const [ch, bd] = await Promise.all([listImChannels(), listImBindings()]);
      setChannels(ch.items ?? []);
      setBindings(bd.items ?? []);
      if ((ch.items ?? []).some((c) => c.kind === 'loopback')) {
        const ob = await listLoopbackOutbox();
        setOutbox(ob.items ?? []);
      }
    } catch (e) {
      message.error(errMsg(e, 'IM 通道状态加载失败'));
    } finally {
      setLoading(false);
    }
  }, [message]);

  useEffect(() => {
    void load();
  }, [load]);

  const inject = async () => {
    if (!subject.trim() || !text.trim()) {
      message.warning('subject 与发言内容都必填');
      return;
    }
    setBusy(true);
    try {
      await loopbackInject(subject.trim(), text.trim());
      message.success('已注入（诊断异步进行，回执稍后出现在下方）');
      setText('');
      reloadTimer.current = setTimeout(() => void load(), 3000);
    } catch (e) {
      message.error(errMsg(e, '注入失败'));
    } finally {
      setBusy(false);
    }
  };

  const bindColumns: ColumnsType<ImBindingItem> = [
    {
      title: '会话锚点',
      dataIndex: 'bind_key',
      ellipsis: true,
      render: (v: string) => {
        const parts = v.split(':');
        return (
          <Space size={4}>
            <Tag>{KIND_LABEL[parts[0]] ?? parts[0]}</Tag>
            <span>{parts.slice(1).join(':')}</span>
          </Space>
        );
      },
    },
    { title: '扁鹊会话', dataIndex: 'session_id', ellipsis: true, render: (v: string) => <Typography.Text code>{v}</Typography.Text> },
    { title: '身份', dataIndex: 'creator', width: 130 },
    { title: '最近活跃', dataIndex: 'updated_at', width: 160, render: (v: string) => fmtDateTime(v) },
  ];

  return (
    <div className="page">
      <Flex justify="space-between" align="center" gap={12} style={{ marginBottom: 12 }}>
        <Typography.Text type="secondary" style={{ fontSize: 13 }}>
          通道全部以长连接主动连出（无公网回调面），由服务端配置拉起；装包≠开洞。
        </Typography.Text>
        <Button icon={<ReloadOutlined />} onClick={() => void load()} loading={loading}>
          刷新
        </Button>
      </Flex>

      <Space direction="vertical" size={12} style={{ width: '100%' }}>
        <Card size="small" title="通道" extra={<CountExtra n={channels.length} />}>
          {channels.length === 0 ? (
            // 空态不放插画：下方会话绑定卡已有一个葫芦，同屏双插画重复；此卡主角是指引文案。
            <div style={{ display: 'flex', flexDirection: 'column', alignItems: 'center', gap: 4, padding: '16px 0' }}>
              <Typography.Text style={{ fontSize: 13 }}>未配置通道</Typography.Text>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                真实通道在配置文件 <Typography.Text code>im.channels</Typography.Text> 声明后由服务端拉起；本机调试可设环境
                变量 <Typography.Text code>BQ_IM_LOOPBACK=1</Typography.Text> 启用回环通道。
              </Typography.Text>
            </div>
          ) : (
            <Row gutter={[12, 12]}>
              {channels.map((c) => (
                <Col key={c.id}>
                  <Card size="small" style={{ minWidth: 240 }}>
                    <Card.Meta
                      title={
                        <Space>
                          <Tag color={c.running ? 'green' : 'default'}>{c.running ? '运行中' : '未运行'}</Tag>
                          <span>
                            {c.id} · {KIND_LABEL[c.kind] ?? c.kind}
                          </span>
                        </Space>
                      }
                      description={`入口 ${c.entry || 'incident'} · 主机 ${c.host || 'localhost'}${c.expert ? ` · 专家 ${c.expert}` : ' · 自动路由'}`}
                    />
                  </Card>
                </Col>
              ))}
            </Row>
          )}
        </Card>

        <Card size="small" title="会话绑定" extra={<CountExtra n={bindings.length} />}>
          <Table
            size="small"
            rowKey="id"
            columns={bindColumns}
            dataSource={bindings}
            pagination={{ pageSize: 20, showSizeChanger: false, hideOnSinglePage: true }}
            locale={{
              emptyText: (
                <div style={{ display: 'grid', placeItems: 'center', padding: '20px 0' }}>
                  <BianqueEmpty />
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    暂无 IM 会话——用户经通道发言后在此出现
                  </Typography.Text>
                </div>
              ),
            }}
          />
        </Card>

        {hasLoopback && (
          <Card size="small" title="回环调试（模拟 IM 发言 → 诊断 → 回执）">
            <Space.Compact style={{ width: '100%', marginBottom: 8 }}>
              <Input
                style={{ maxWidth: 200 }}
                placeholder="模拟用户标识（subject）"
                value={subject}
                onChange={(e) => setSubject(e.target.value)}
              />
              <Input placeholder="发言内容（走诊断全链）" value={text} onChange={(e) => setText(e.target.value)} onPressEnter={() => void inject()} />
              <Button type="primary" loading={busy} onClick={() => void inject()}>
                注入
              </Button>
            </Space.Compact>
            <Table
              size="small"
              rowKey={(r) => `${r.at}-${r.subject}`}
              columns={[
                { title: '时间', dataIndex: 'at', width: 160, render: (v: string) => fmtDateTime(v) },
                { title: '对象', dataIndex: 'subject', width: 140 },
                { title: '回投内容', dataIndex: 'text', ellipsis: true },
              ]}
              dataSource={outbox}
              pagination={{ pageSize: 10, showSizeChanger: false }}
              locale={{ emptyText: '暂无回执' }}
            />
          </Card>
        )}
      </Space>
    </div>
  );
}
