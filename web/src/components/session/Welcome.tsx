// 欢迎台（ChatGPT 式空态，无选中会话时）：居中品牌 + 大标题 + 入口 chips + 直发输入框。
// 直接回车即按当前入口创建会话（host 留空=本机自动路由，执行策略走服务端缺省档）；
// 需要指定主机/执行策略/专家时走「更多选项」完整创建弹窗（首公里表单）。
import { App as AntApp, Button } from 'antd';
import { Sender } from '@ant-design/x';
import { AlertOutlined, QuestionCircleOutlined, SafetyOutlined } from '@ant-design/icons';
import { useState } from 'react';
import { createSession } from '../../api/sessions';
import { errMsg } from '../../api/client';
import { BianqueEmpty } from '../shared/BianqueEmpty';

// 入口三型：值域与后端 entry 词表同源（同 CreateSessionModal）。
const ENTRIES = [
  { key: 'incident', label: '报障诊断', icon: <AlertOutlined />, placeholder: '描述故障现象，如：web-01 负载飙到 8，接口超时' },
  { key: 'patrol', label: '例行巡检', icon: <SafetyOutlined />, placeholder: '对目标机做一轮例行体检，输出健康结论' },
  { key: 'query', label: '运维问答', icon: <QuestionCircleOutlined />, placeholder: '问一个运维问题，直接给答案' },
] as const;

export function Welcome(props: {
  onCreated: (sessionId: string) => void;
  onAdvanced: () => void;
}) {
  const { onCreated, onAdvanced } = props;
  const { message } = AntApp.useApp();
  const [entry, setEntry] = useState<(typeof ENTRIES)[number]['key']>('incident');
  const [value, setValue] = useState('');
  const [busy, setBusy] = useState(false);

  const submit = () => {
    const text = value.trim();
    if (!text || busy) return;
    setBusy(true);
    void createSession(text, '', entry)
      .then((r) => {
        setValue('');
        onCreated(r.session_id);
      })
      .catch((e) => message.error(errMsg(e, '创建失败')))
      .finally(() => setBusy(false));
  };

  const active = ENTRIES.find((e) => e.key === entry) ?? ENTRIES[0];

  return (
    <div className="welcome">
      <BianqueEmpty />
      <h1 className="welcome-title">我能帮你做什么？</h1>
      <p className="welcome-sub">报障描述、巡检请求或运维问题，直接输入回车即发起诊断</p>
      <div className="welcome-box">
        <div className="welcome-chips">
          {ENTRIES.map((e) => (
            <Button
              key={e.key}
              shape="round"
              size="small"
              type={entry === e.key ? 'primary' : 'default'}
              icon={e.icon}
              onClick={() => setEntry(e.key)}
            >
              {e.label}
            </Button>
          ))}
          <Button type="link" size="small" style={{ marginLeft: 'auto' }} onClick={onAdvanced}>
            更多选项（主机 / 执行策略 / 指定专家）
          </Button>
        </div>
        <Sender
          value={value}
          onChange={setValue}
          onSubmit={() => submit()}
          loading={busy}
          placeholder={active.placeholder}
        />
      </div>
    </div>
  );
}
