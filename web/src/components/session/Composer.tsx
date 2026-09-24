// 底部输入条：@ant-design/x Sender（Enter 提交 / Shift+Enter 换行）。
// 终态会话的注入重开一轮编排；运行中注入自动排队、本轮成功收尾后续跑（后端消费）；
// 运行中另有「接管并重启」（takeover：中断当前轮立即开新一轮）与「停止」（取消编排）。
// onSubmit/onTakeover 返回 false（注入失败）时保留输入——长故障描述打两遍是真痛苦。
// composerDraftStore 外部预填（澄清快捷应答）：draft 变化即并入输入框，确认权在用户。
// 模式切换器（批次三十九，对标 ZCode composer 左下模式簇）：auto 智能分诊 / quick 快答 /
// deep 深诊——会话级档位即时生效，下一轮编排走对应流程。
import { PauseCircleOutlined } from '@ant-design/icons';
import { Sender } from '@ant-design/x';
import { App as AntApp, Button, Popconfirm, Segmented, Space, Tooltip } from 'antd';
import { useEffect, useState } from 'react';
import { setSessionMode } from '../../api/sessions';
import { errMsg } from '../../api/client';
import { useComposerDraftStore } from '../../store/composerDraftStore';
import { useSessionStore } from '../../store/sessionStore';

type ConvMode = 'auto' | 'quick' | 'deep';

export function Composer(props: {
  sessionID?: string;
  convMode?: ConvMode;
  terminal?: boolean;
  running?: boolean;
  targetPending?: boolean;
  onSubmit: (text: string) => Promise<boolean> | boolean | void;
  onTakeover?: (text: string) => Promise<boolean> | boolean | void;
  onStop?: () => void;
}) {
  const { sessionID, convMode, terminal, running, targetPending, onSubmit, onTakeover, onStop } = props;
  const { message } = AntApp.useApp();
  const retryDetail = useSessionStore((s) => s.retryDetail);
  const [value, setValue] = useState('');
  const [switching, setSwitching] = useState(false);
  const draft = useComposerDraftStore((s) => s.draft);
  const seq = useComposerDraftStore((s) => s.seq);
  const consume = useComposerDraftStore((s) => s.consume);

  useEffect(() => {
    if (seq > 0 && draft) {
      setValue(draft);
      consume();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [seq]);

  const takeoverSend = () => {
    const text = value.trim();
    if (!text || !onTakeover) return;
    setValue('');
    void Promise.resolve(onTakeover(text)).then((ok) => {
      if (ok === false) setValue(text);
    });
  };

  // 模式切换：会话级档位即时生效（进行中的轮按已读模式跑完，下一轮走新流程）
  const switchMode = (m: ConvMode) => {
    if (!sessionID || m === (convMode ?? 'auto')) return;
    setSwitching(true);
    void setSessionMode(sessionID, m)
      .then(() => {
        message.success(
          m === 'quick'
            ? '已切快速咨询：跳过分诊直派问答'
            : m === 'deep'
              ? '已切深度诊断：强制完整深诊'
              : '已切回智能分诊',
        );
        retryDetail();
      })
      .catch((e) => message.error(errMsg(e, '切换失败')))
      .finally(() => setSwitching(false));
  };

  return (
    <div className="composer-dock">
      <Sender
        placeholder={
          targetPending
            ? '回复选项序号，或直接输入目标（主机名 / IP / 集群名）'
            : terminal
              ? '这台机器有新问题？直接输入，重新发起一轮诊断'
              : '随时补充信息（如日志片段、复现步骤），本轮结束后自动接着查'
        }
        value={value}
        onChange={setValue}
        onSubmit={(text) => {
          void Promise.resolve(onSubmit(text)).then((ok) => {
            if (ok !== false) setValue('');
          });
        }}
      />
      <Space size={8} style={{ marginTop: 6 }} align="center">
        <Tooltip
          title="对话模式：智能分诊=词表+意图分类自动选流；快答=跳过分诊直派问答专家（秒级）；深诊=绑定链>绑定专家>强制故障链。切换即时生效，下一轮编排走新流程。"
        >
          <Segmented
            size="small"
            value={convMode ?? 'auto'}
            onChange={(v) => switchMode(v as ConvMode)}
            disabled={switching}
            options={[
              { label: '智能分诊', value: 'auto' },
              { label: '快答', value: 'quick' },
              { label: '深诊', value: 'deep' },
            ]}
          />
        </Tooltip>
        {running && (
          <>
            <Popconfirm
              title="停止当前编排？"
              description="进行中的编排将被中断并落 cancelled 终态"
              okText="停止"
              cancelText="继续跑"
              onConfirm={() => onStop?.()}
            >
              <Button size="small" danger icon={<PauseCircleOutlined />}>
                停止
              </Button>
            </Popconfirm>
            <Tooltip title="中断当前编排，立即以这条消息开新一轮（已完成环节的摘要会带入下一轮）">
              <Button size="small" type="primary" ghost disabled={!value.trim()} onClick={takeoverSend}>
                接管并重启
              </Button>
            </Tooltip>
          </>
        )}
      </Space>
    </div>
  );
}
