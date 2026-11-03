// IM 通道页（批次八十二；批次九十三 DB 化管理面）：真实通道（lark）卡片增删改启停
// （写后服务端 Resync 动态生效），回环等 fixed 常驻件只读；会话绑定表 + 回环调试
// 面（注入模拟 IM 发言 / 出站回执流，仅回环通道启用时出现）。
import { App as AntApp, Alert, Button, Card, Col, Flex, Input, Row, Select, Space, Switch, Table, Tag, Tooltip, Typography } from 'antd';
import { DeleteOutlined, EditOutlined, PlusOutlined, ReloadOutlined, ThunderboltOutlined } from '@ant-design/icons';
import type { ColumnsType } from 'antd/es/table';
import { useEffect, useRef, useState } from 'react';
import { errMsg } from '../../api/client';
import { listCredentials } from '../../api/credentials';
import {
  createImChannel, deleteImChannel, listImBindings, listImChannels,
  listLoopbackOutbox, loopbackInject, setImChannelEnabled, testImChannel, updateImChannel,
} from '../../api/im';
import type { ImBindingItemView, ImChannelStatusView, ImChannelSaveReq, LoopbackInjectReq } from '../../api/im';
import type { CredentialView } from '../../types/api';
import { BianqueEmpty } from '../shared/BianqueEmpty';
import { ImChannelFormModal } from './ImChannelFormModal';
import { fmtDateTime } from '../../utils/datetime';
import { useAuthStore } from '../../store/authStore';
import { useTeamInfos } from '../../hooks/useTeamInfos';
import { useAsyncResource } from '../../hooks/useListResource';

const KIND_LABEL: Record<string, string> = {
  loopback: '回环（调试）',
  lark: '飞书',
  dingtalk: '钉钉',
  wecom: '企业微信',
  qq: 'QQ 机器人',
  wecom_aibot: '企微智能机器人',
};

const SOURCE_LABEL: Record<string, string> = {
  conf: '来自配置文件（已接管）',
  user: '页面创建',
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
  const { message, modal } = AntApp.useApp();
  // 三面（通道/绑定/回环出站）聚合装载走 useAsyncResource 单源（2026-10-04 收敛：
  // 「loopback 存在才拉出站」的分支留在 apiFn 闭包里；refetch 别名 load 调用点零改动）。
  const { data: im, loading, refetch: load } = useAsyncResource(
    async () => {
      const [ch, bd] = await Promise.all([listImChannels(), listImBindings()]);
      const hasLoopbackNow = (ch.items ?? []).some((c) => c.kind === 'loopback');
      const ob = hasLoopbackNow ? await listLoopbackOutbox() : null;
      return { channels: ch.items ?? [], bindings: bd.items ?? [], outbox: ob?.items ?? [] };
    },
    'IM 通道状态加载失败',
  );
  const channels = im?.channels ?? [];
  const bindings = im?.bindings ?? [];
  const outbox = im?.outbox ?? [];
  const [subject, setSubject] = useState('');
  const [text, setText] = useState('');
  const [busy, setBusy] = useState(false);
  // 群态注入（批次八十五）：chat_type=group 时 subject=群 id、sender=成员标识；
  // 附件名逗号分隔，合成同名附件走真实附件管线。
  const [chatType, setChatType] = useState<'p2p' | 'group'>('p2p');
  const [sender, setSender] = useState('');
  const [attNames, setAttNames] = useState('');
  // 回环通道：空=缺省 loopback 档；loopback-m=成员路由档（需实例开 IM.loopback_member/BQ_IM_LOOPBACK_MEMBER，未开时后端 404 显形）。
  const [loopChannel, setLoopChannel] = useState('');
  // 通道管理（批次九十三）：表单 Modal 态 + IM 通道凭证候选（批次一百四十六起
  // 覆盖五 kind：lark/dingtalk/wecom/qq/wecom_aibot；按 kind 过滤在表单 Modal 内
  // 做）。行级 busy。
  const [formOpen, setFormOpen] = useState(false);
  const [editing, setEditing] = useState<ImChannelStatusView | undefined>(undefined);
  const [credOptions, setCredOptions] = useState<CredentialView[]>([]);
  // 团队候选按角色分源走 useTeamInfos 单源 hook（TeamInfo={slug,name} 与
  // ImChannelFormModal 的 TeamOption 同构，标签格式在该组件内映射，原样不动）。
  const teamInfos = useTeamInfos(true);
  const [submitting, setSubmitting] = useState(false);
  const isAdmin = useAuthStore((s) => s.role) === 'admin';
  // 注入后延迟刷新的定时器（卸载即清，防已卸载组件 setState/迟到 toast——评审 P2）。
  const reloadTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  useEffect(() => () => { if (reloadTimer.current) clearTimeout(reloadTimer.current); }, []);
  const hasLoopback = channels.some((c) => c.kind === 'loopback');

  // 凭证候选只在打开表单时拉一次（低频操作，不值得常驻轮询）。
  const openForm = async (ch?: ImChannelStatusView) => {
    setEditing(ch);
    setFormOpen(true);
    try {
      const res = await listCredentials();
      setCredOptions((res.credentials ?? []).filter(
        (c) => ['lark', 'dingtalk', 'wecom', 'qq', 'wecom_aibot'].includes(c.type) && c.enabled,
      ));
    } catch {
      setCredOptions([]); // 凭证面不可达：下拉空态引导文案兜底
    }
  };

  const submitForm = async (values: ImChannelSaveReq) => {
    setSubmitting(true);
    try {
      if (editing) {
        await updateImChannel(values);
        message.success('通道已更新并动态生效');
      } else {
        await createImChannel(values);
        message.success('通道已创建并动态生效');
      }
      setFormOpen(false);
      await load();
    } catch (e) {
      message.error(errMsg(e, editing ? '通道更新失败' : '通道创建失败'));
    } finally {
      setSubmitting(false);
    }
  };

  const toggleChannel = async (ch: ImChannelStatusView, next: boolean) => {
    const doToggle = async () => {
      try {
        await setImChannelEnabled(ch.id, next);
        message.success(next ? '通道已启用' : '通道已停用（长连接已断开）');
        await load();
      } catch (e) {
        message.error(errMsg(e, '启停失败'));
      }
    };
    if (next) {
      await doToggle();
      return;
    }
    modal.confirm({
      title: `停用通道 ${ch.id}？`,
      content: '停用将立即断开长连接，IM 用户消息不再进入扁鹊；可随时重新启用。',
      okText: '停用',
      okButtonProps: { danger: true },
      onOk: doToggle,
    });
  };

  const removeChannel = (ch: ImChannelStatusView) => {
    modal.confirm({
      title: `删除通道 ${ch.id}？`,
      content: '删除后长连接立即断开；既有 IM 会话绑定保留为历史留痕（不再命中）。同 ID 可重建。',
      okText: '删除',
      okButtonProps: { danger: true },
      onOk: async () => {
        try {
          await deleteImChannel(ch.id);
          message.success('通道已删除');
          await load();
        } catch (e) {
          message.error(errMsg(e, '删除失败'));
        }
      },
    });
  };

  const testChannel = async (ch: ImChannelStatusView) => {
    message.loading({ content: `正在探测 ${ch.id} …`, key: `im-test-${ch.id}`, duration: 0 });
    try {
      const r = await testImChannel(ch.id);
      message.destroy(`im-test-${ch.id}`);
      if (r.ok) message.success(`${ch.id} 凭证探活通过（${r.detail}）`);
      else message.warning(`${ch.id} 探测失败：${r.detail}`);
      await load();
    } catch (e) {
      message.destroy(`im-test-${ch.id}`);
      message.error(errMsg(e, '探测失败'));
    }
  };

  const inject = async () => {
    if (!subject.trim() || !text.trim()) {
      message.warning('subject 与发言内容都必填');
      return;
    }
    if (chatType === 'group' && !sender.trim()) {
      message.warning('群注入需填成员标识（sender）');
      return;
    }
    setBusy(true);
    try {
      // LoopbackInjectReq 全键形状：channel 空=缺省回环档（loopback-m=member 路由档）。
      const req: LoopbackInjectReq = {
        subject: subject.trim(),
        text: text.trim(),
        chat_type: chatType,
        sender: chatType === 'group' ? sender.trim() : '',
        attachment_names: attNames.trim()
          ? attNames.split(/[,，]/).map((s) => s.trim()).filter(Boolean)
          : [],
        channel: loopChannel,
      };
      await loopbackInject(req);
      message.success('已注入（诊断异步进行，回执稍后出现在下方）');
      setText('');
      setAttNames('');
      reloadTimer.current = setTimeout(() => void load(), 3000);
    } catch (e) {
      message.error(errMsg(e, '注入失败'));
    } finally {
      setBusy(false);
    }
  };

  const bindColumns: ColumnsType<ImBindingItemView> = [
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
    {
      title: '群态',
      dataIndex: 'routing_mode',
      width: 150,
      render: (_, r) =>
        r.routing_mode === 'shared' ? (
          <Tag color="blue">群·共享</Tag>
        ) : r.routing_mode === 'member' ? (
          <Tag color="purple">群·按成员{r.sender_id ? `·${r.sender_id.slice(0, 8)}` : ''}</Tag>
        ) : (
          <Tag>私聊</Tag>
        ),
    },
    { title: '扁鹊会话', dataIndex: 'session_id', width: 180, ellipsis: true, render: (v: string) => <Typography.Text code>{v}</Typography.Text> },
    { title: '身份', dataIndex: 'creator', width: 130 },
    { title: '最近活跃', dataIndex: 'updated_at', width: 160, render: (v: string) => fmtDateTime(v) },
  ];

  return (
    <div className="page">
      <Flex justify="space-between" align="center" gap={12} style={{ marginBottom: 12 }}>
        <Typography.Text type="secondary" style={{ fontSize: 13 }}>
          通道全部以长连接主动连出（无公网回调面）；增删改启停动态生效，无需重启。装包≠开洞。
        </Typography.Text>
        <Space>
          <Button icon={<PlusOutlined />} onClick={() => void openForm()}>
            新建通道
          </Button>
          <Button icon={<ReloadOutlined />} onClick={() => void load()} loading={loading}>
            刷新
          </Button>
        </Space>
      </Flex>

      <Space direction="vertical" size={12} style={{ width: '100%' }}>
        <Card size="small" title="通道" extra={<CountExtra n={channels.length} />}>
          {channels.length === 0 ? (
            // 空态不放插画：下方会话绑定卡已有一个葫芦，同屏双插画重复；此卡主角是指引文案。
            <div style={{ display: 'flex', flexDirection: 'column', alignItems: 'center', gap: 4, padding: '16px 0' }}>
              <Typography.Text style={{ fontSize: 13 }}>未配置通道</Typography.Text>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                点右上「新建通道」接入飞书（需先在「凭证」页创建飞书自建应用凭证实例）；本机调试可设环境变量{' '}
                <Typography.Text code>BQ_IM_LOOPBACK=1</Typography.Text> 启用回环通道。
              </Typography.Text>
            </div>
          ) : (
            <Row gutter={[12, 12]}>
              {channels.map((c) => (
                <Col key={c.id}>
                  <Card
                    size="small"
                    style={{ minWidth: 320 }}
                    title={
                      <Space>
                        <Tag color={c.error ? 'red' : c.running ? 'green' : 'default'}>
                          {c.error ? '失败' : c.running ? '运行中' : '未运行'}
                        </Tag>
                        <span>
                          {c.id} · {KIND_LABEL[c.kind] ?? c.kind}
                        </span>
                        {c.source ? <Tooltip title={SOURCE_LABEL[c.source] ?? c.source}><Tag>{c.source}</Tag></Tooltip> : null}
                        {c.team_id ? <Tooltip title="团队通道：成员可管理本队通道，IM 产出会话归属该团队"><Tag color="geekblue">团队 {c.team_id}</Tag></Tooltip> : !c.fixed ? <Tooltip title="全局通道：仅管理员可管理"><Tag>全局</Tag></Tooltip> : null}
                      </Space>
                    }
                    extra={
                      c.fixed ? null : (
                        <Space size={4}>
                          <Switch
                            size="small"
                            checked={c.enabled}
                            checkedChildren="启用"
                            unCheckedChildren="停用"
                            onChange={(v) => void toggleChannel(c, v)}
                          />
                          <Tooltip title="编辑">
                            <Button size="small" type="text" icon={<EditOutlined />} onClick={() => void openForm(c)} />
                          </Tooltip>
                          <Tooltip title="凭证探活">
                            <Button size="small" type="text" icon={<ThunderboltOutlined />} onClick={() => void testChannel(c)} />
                          </Tooltip>
                          <Tooltip title="删除">
                            <Button size="small" type="text" danger icon={<DeleteOutlined />} onClick={() => removeChannel(c)} />
                          </Tooltip>
                        </Space>
                      )
                    }
                  >
                    <Card.Meta
                      description={
                        <Space direction="vertical" size={2}>
                          <span>
                            {`入口 ${c.entry || 'incident'} · 主机 ${c.host || 'localhost'}${c.expert ? ` · 专家 ${c.expert}` : ' · 自动路由'}`}
                            {c.kind === 'lark' || c.group_routing === 'member'
                              ? ` · 群${c.group_routing === 'member' ? '按成员' : '共享'}`
                              : ''}
                          </span>
                          <span style={{ fontSize: 12 }}>
                            {c.credential_ref ? `凭证 ${c.credential_ref}` : c.fixed ? '内置调试件' : '未绑定凭证'}
                          </span>
                        </Space>
                      }
                    />
                    {c.error ? (
                      <Alert
                        type="error"
                        showIcon
                        style={{ marginTop: 8 }}
                        message="最近启动失败"
                        description={c.error}
                      />
                    ) : null}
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
            scroll={{ x: 760 }}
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
              <Select
                value={chatType}
                onChange={(v) => setChatType(v)}
                style={{ width: 96 }}
                options={[
                  { value: 'p2p', label: '私聊' },
                  { value: 'group', label: '群聊' },
                ]}
              />
              <Select
                value={loopChannel}
                onChange={(v) => setLoopChannel(v)}
                style={{ width: 150 }}
                options={[
                  { value: '', label: '缺省（loopback）' },
                  { value: 'loopback-m', label: 'loopback-m（成员档）' },
                ]}
              />
              <Input
                style={{ maxWidth: 200 }}
                placeholder={chatType === 'group' ? '群 id（chat_id）' : '模拟用户标识（subject）'}
                value={subject}
                onChange={(e) => setSubject(e.target.value)}
              />
              {chatType === 'group' && (
                <Input
                  style={{ maxWidth: 160 }}
                  placeholder="成员标识（sender）"
                  value={sender}
                  onChange={(e) => setSender(e.target.value)}
                />
              )}
              <Input placeholder="发言内容（走诊断全链）" value={text} onChange={(e) => setText(e.target.value)} onPressEnter={() => void inject()} />
              <Button type="primary" loading={busy} onClick={() => void inject()}>
                注入
              </Button>
            </Space.Compact>
            {chatType === 'group' && (
              <Input
                style={{ maxWidth: 480, marginBottom: 8 }}
                placeholder="附件名（逗号分隔，可选；合成同名附件走真实附件管线，如 run.log,img.png）"
                value={attNames}
                onChange={(e) => setAttNames(e.target.value)}
              />
            )}
            <Table
              size="small"
              scroll={{ x: 560 }}
              rowKey={(r) => `${r.at}-${r.subject}`}
              columns={[
                { title: '时间', dataIndex: 'at', width: 160, render: (v: string) => fmtDateTime(v) },
                { title: '对象', dataIndex: 'subject', width: 140 },
                { title: '回投内容', dataIndex: 'text', width: 260, ellipsis: true },
              ]}
              dataSource={outbox}
              pagination={{ pageSize: 10, showSizeChanger: false }}
              locale={{ emptyText: '暂无回执' }}
            />
          </Card>
        )}
      </Space>

      <ImChannelFormModal
        open={formOpen}
        initial={editing}
        credOptions={credOptions}
        teamOptions={teamInfos}
        isAdmin={isAdmin}
        submitting={submitting}
        onOk={(v) => void submitForm(v)}
        onCancel={() => setFormOpen(false)}
      />
    </div>
  );
}
