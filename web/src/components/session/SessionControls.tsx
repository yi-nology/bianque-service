// 会话控制面（spec 2026-09-21-conversation-uplift 前端面）：排队队列抽屉（P2-3）/
// 会话级思考档位（P2-4）/ 目标驻留标签与取消（P3-1）。
// 排队气泡的时间线状态机在 utils/timeline.ts（已移除/已取消），这里管队列的管理操作。
import { App as AntApp, Badge, Button, Dropdown, Drawer, Input, List, Popconfirm, Tag, Tooltip, Typography } from 'antd';
import { AimOutlined, ApartmentOutlined, DeleteOutlined, FieldTimeOutlined, PlayCircleOutlined, ThunderboltOutlined } from '@ant-design/icons';
import { useEffect, useMemo, useState } from 'react';
import type { ModelOptionView, QueueItemView, SessionView } from '../../types/api';
import { useSessionStore } from '../../store/sessionStore';
import { pendingQueueCount } from '../../runtime/projections/queueState';
import {
  cancelSessionGoal,
  deleteQueueItem,
  listModels,
  listSessionQueue,
  promoteQueueItem,
  setSessionGoal,
  setSessionModel,
  setSessionThinking,
} from '../../api/sessions';
import { errMsg } from '../../api/client';
import { fmtClock } from '../../utils/datetime';

const THINKING_OPTIONS: { key: string; label: string }[] = [
  { key: 'auto', label: '自动' },
  { key: 'on', label: '深思' },
  { key: 'off', label: '速答' },
];

const THINKING_TIP: Record<string, string> = {
  auto: '按问题类型自动分配模型档（默认）',
  on: '本会话后续轮次恒用深度思考模型',
  off: '本会话后续轮次恒用快速模型（关深度思考）',
};

// 队列抽屉：admitted 条目列表 + 移除 / 立即执行。
function QueueDrawer({ sessionID, open, onClose }: { sessionID: string; open: boolean; onClose: () => void }) {
  const { message } = AntApp.useApp();
  const [items, setItems] = useState<QueueItemView[]>([]);
  const [loaded, setLoaded] = useState(false);
  const reload = () =>
    listSessionQueue(sessionID)
      .then((r) => setItems(r.items ?? []))
      .catch((e) => message.error(errMsg(e, '队列读取失败')))
      .finally(() => setLoaded(true));
  // 副作用进 useEffect：render 期发起请求在 StrictMode/并发渲染下会双发，卸载后回包
  // 还有 setState-after-unmount 风险。
  useEffect(() => {
    if (open && !loaded) void reload();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, loaded]);
  const close = () => {
    setLoaded(false);
    onClose();
  };
  const doDelete = async (id: number) => {
    try {
      await deleteQueueItem(sessionID, id);
      message.success('已移除');
      void reload();
    } catch (e) {
      message.error(errMsg(e, '移除失败'));
    }
  };
  const doPromote = async (id: number) => {
    try {
      const r = await promoteQueueItem(sessionID, id);
      message.success(r.degraded ? '已置顶（本轮结束后续跑）' : '已接管，正在以该输入重开编排');
      void reload();
    } catch (e) {
      message.error(errMsg(e, '执行失败'));
    }
  };
  return (
    <Drawer title="排队输入" width={420} open={open} onClose={close}>
      {!loaded ? null : items.length === 0 ? (
        <Typography.Text type="secondary">队列为空：编排运行中发送的补充输入会在这里排队，本轮结束后自动续跑。</Typography.Text>
      ) : (
        <List
          dataSource={items}
          renderItem={(it, i) => (
            <List.Item
              actions={[
                <Button key="run" size="small" icon={<PlayCircleOutlined />} onClick={() => void doPromote(it.input_id)}>
                  立即执行
                </Button>,
                <Popconfirm key="del" title="移除这条排队输入？" onConfirm={() => void doDelete(it.input_id)}>
                  <Button size="small" danger icon={<DeleteOutlined />} />
                </Popconfirm>,
              ]}
            >
              <List.Item.Meta
                title={
                  <Typography.Text style={{ fontSize: 13 }} ellipsis>
                    {i + 1}. {it.text}
                  </Typography.Text>
                }
                description={
                  `${it.takeover ? '接管输入（下一轮主语）' : '排队待续跑'}${it.created_at ? ` · ${fmtClock(it.created_at)}` : ''}`
                }
              />
            </List.Item>
          )}
        />
      )}
    </Drawer>
  );
}

// 模型选择下拉（批次二百五十二，spec dialog-zcode-alignment §3 全量开放）：候选=已装配
// 档案链清单（/models 单源，选中即可用；悬空由服务端写面 400 当场拒）。「平台缺省」=
// 清除回落角色路由（thinking/前缀规则继续生效）。清单空=本站未配多档案（或匿名被锁）
// →整体隐藏零噪音。与思考档位同族语义：下一轮生效，进行中轮不动。
function ModelDropdown({ session, modelLocal, setModelLocal, compact = false }: {
  session: SessionView;
  modelLocal: string | null;
  setModelLocal: (p: string) => void;
  compact?: boolean;
}) {
  const { message } = AntApp.useApp();
  const [options, setOptions] = useState<ModelOptionView[] | null>(null);
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    let alive = true;
    listModels()
      .then((r) => { if (alive) setOptions(r.anon_locked ? [] : (r.items ?? [])); })
      .catch(() => { if (alive) setOptions([]); });
    return () => { alive = false; };
  }, []);
  if (!options || options.length === 0) return null;
  const cur = modelLocal ?? (session.model_profile || '');
  const pick = async (profile: string) => {
    setBusy(true);
    try {
      await setSessionModel(session.session_id, profile);
      setModelLocal(profile);
      message.success(profile ? `已选模型档案「${profile}」（下一轮生效）` : '已回落平台缺省模型（下一轮生效）');
    } catch (e) {
      message.error(errMsg(e, '切换失败'));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dropdown
      menu={{
        items: [
          { key: '', label: '平台缺省（自动分档）' },
          // cred: 前缀条目=自带端点凭证（批次二百五十七）：展示剥前缀补「自带」标注，
          // 选中值仍传完整 "cred:<实例名>"（会话 model_profile 存的形态）。
          ...options.map((o) => {
            const byo = o.name.startsWith('cred:');
            const label = byo ? `${o.name.slice(5)}（自带）` : o.name;
            return { key: o.name, label: o.model ? `${label} · ${o.model}` : label };
          }),
        ],
        selectable: true,
        selectedKeys: [cur],
        onClick: ({ key }) => void pick(String(key)),
      }}
    >
      <Tooltip title={`模型：${cur ? `档案「${cur}」` : '平台缺省（按问题自动分档）'}——全量可选平台档案与自带端点凭证（llm_api 凭证页维护）；下一轮生效`}>
        {compact ? (
          <button type="button" className="composer-mode-btn" aria-label={`模型：${cur || '自动'}`} disabled={busy}>
            <ApartmentOutlined />
          </button>
        ) : (
          <Button size="small" loading={busy} icon={<ApartmentOutlined />}>
            {cur ? cur : '模型·自动'}
          </Button>
        )}
      </Tooltip>
    </Dropdown>
  );
}

// 会话控制面按「变化时机」拆三块（批次623）：
// ① QueueControl / GoalControl = 会话即时操作，留顶栏；
// ② SessionTuners = 思考档位 + 模型档案，与输入台的对话模式/执行策略同属「下一轮生效」，
//    统一收进输入台动作行（顶栏此前两套同类控件并排，且各占一个按钮位）。
export function QueueControl({ sessionID }: { sessionID: string }) {
  const [queueOpen, setQueueOpen] = useState(false);
  // 排队徽标真值（批三百）：事件派生的在排数（queued 且未续跑/未移除/未作废）——
  // 与时间线气泡状态同源 queueState.ts，SSE 实时性即徽标实时性；此前硬编码 0。
  const events = useSessionStore((s) => s.events);
  const queueCount = useMemo(() => pendingQueueCount(events), [events]);
  return (
    <>
      <Tooltip title={queueCount > 0 ? `${queueCount} 条输入排队中；编排运行中发送的补充输入在此排队，可移除或立即执行` : '编排运行中发送的补充输入在此排队；可移除或立即执行'}>
        <Badge count={queueCount} size="small">
          <Button size="small" icon={<FieldTimeOutlined />} onClick={() => setQueueOpen(true)}>
            队列
          </Button>
        </Badge>
      </Tooltip>
      <QueueDrawer sessionID={sessionID} open={queueOpen} onClose={() => setQueueOpen(false)} />
    </>
  );
}

export function GoalControl({ session }: { session: SessionView }) {
  const { message, modal } = AntApp.useApp();
  const [goalLocal, setGoalLocal] = useState<{ status: string; iteration: number } | null>(null);

  const doCancelGoal = () => {
    modal.confirm({
      title: '取消会话目标？',
      content: '取消后不再自动续跑该目标；已完成的排查结论保留在会话报告中。',
      onOk: async () => {
        try {
          await cancelSessionGoal(session.session_id);
          setGoalLocal(null);
          message.success('目标已取消');
        } catch (e) {
          message.error(errMsg(e, '取消失败'));
        }
      },
    });
  };

  const doSetGoal = () => {
    let value = '';
    modal.confirm({
      title: '设定会话目标',
      content: (
        <div>
          <Typography.Paragraph type="secondary" style={{ fontSize: 12 }}>
            目标会驻留本会话：每轮结束后由验证器裁决是否达成，未达成且预算未尽时自动续跑推进。
          </Typography.Paragraph>
          <Input.TextArea
            rows={3}
            placeholder="例：把 web-1 的负载升高根因查清，并给出已验证的修复方案"
            onChange={(e) => (value = e.target.value)}
          />
        </div>
      ),
      onOk: async () => {
        if (!value.trim()) {
          message.warning('目标内容必填');
          return;
        }
        try {
          await setSessionGoal(session.session_id, value.trim());
          setGoalLocal({ status: 'active', iteration: 0 });
          message.success('目标已绑定');
        } catch (e) {
          message.error(errMsg(e, '绑定失败'));
        }
      },
    });
  };

  const goalStatus = goalLocal?.status ?? (session.goal_status === 'active' || session.goal_status === 'paused' ? session.goal_status : '');
  const goalIteration = goalLocal?.iteration ?? session.goal_iteration ?? 0;
  const hasGoal = !!goalStatus;

  return hasGoal ? (
    <Popconfirm
      title="取消会话目标？"
      description="取消后不再自动续跑该目标。"
      onConfirm={() => doCancelGoal()}
    >
      <Tooltip title={`目标驻留中（${goalStatus === 'paused' ? '已暂停' : '进行中'}，已续跑 ${goalIteration} 轮）${session.goal_next_action ? `；下一步：${session.goal_next_action}` : ''}。点击取消目标`}>
        <Tag color={goalStatus === 'paused' ? 'default' : 'purple'} style={{ cursor: 'pointer' }} icon={<AimOutlined />}>
          目标 · 第 {goalIteration} 轮
        </Tag>
      </Tooltip>
    </Popconfirm>
  ) : (
    <Tooltip title="给会话绑定一个长期目标：每轮结束由验证器裁决，未达成自动续跑推进">
      <Button size="small" icon={<AimOutlined />} onClick={doSetGoal}>
        设目标
      </Button>
    </Tooltip>
  );
}

export function SessionTuners({ session, compact = false }: { session: SessionView; compact?: boolean }) {
  const { message } = AntApp.useApp();
  const [busy, setBusy] = useState(false);
  const [thinkingLocal, setThinkingLocal] = useState<string | null>(null);
  const [modelLocal, setModelLocal] = useState<string | null>(null);

  const doSetThinking = async (mode: 'auto' | 'on' | 'off') => {
    setBusy(true);
    try {
      await setSessionThinking(session.session_id, mode);
      setThinkingLocal(mode);
      message.success(`思考档位已切为${mode === 'on' ? '深思' : mode === 'off' ? '速答' : '自动'}（下一轮生效）`);
    } catch (e) {
      message.error(errMsg(e, '设置失败'));
    } finally {
      setBusy(false);
    }
  };

  const thinkingCur = thinkingLocal ?? (session.thinking || 'auto');
  const thinkingLabel = thinkingCur === 'on' ? '深思' : thinkingCur === 'off' ? '速答' : '自动';
  return (
    <>
      <Dropdown
        menu={{
          items: THINKING_OPTIONS,
          selectable: true,
          selectedKeys: [thinkingCur],
          onClick: ({ key }) => void doSetThinking(key as 'auto' | 'on' | 'off'),
        }}
      >
        <Tooltip title={THINKING_TIP[thinkingCur]}>
          {compact ? (
            <button type="button" className="composer-mode-btn" aria-label={`思考档位：${thinkingLabel}`} disabled={busy}>
              <ThunderboltOutlined />
            </button>
          ) : (
            <Button size="small" loading={busy} icon={<ThunderboltOutlined />}>
              {thinkingLabel}
            </Button>
          )}
        </Tooltip>
      </Dropdown>
      <ModelDropdown session={session} modelLocal={modelLocal} setModelLocal={setModelLocal} compact={compact} />
    </>
  );
}
