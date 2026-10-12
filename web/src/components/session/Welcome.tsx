// 欢迎台（ChatGPT 式空态，无选中会话时）：居中品牌 + 大标题 + 场景建议卡 + 直发输入框。
// 直接回车即创建会话——业务类型（报障/巡检/问答）由意图识别从描述里自动确认，
// 诊断目标（本机/远程主机/K8s 集群）同样自动识别、识别不出时系统在会话里主动反问；
// 需要指定执行策略/专家时走「更多选项」弹窗。
// 场景建议卡（批次一百六十六）：@ant-design/x Prompts——四类高频入口样例，
// 点击即以该描述直发建会话（一键直达，描述仍可在会话里补充）。
import { App as AntApp, Button } from 'antd';
import { Prompts, Sender } from '@ant-design/x';
import {
  BugOutlined,
  QuestionCircleOutlined,
  SafetyCertificateOutlined,
  ScanOutlined,
} from '@ant-design/icons';
import { useState } from 'react';
import { createSession } from '../../api/sessions';
import { errMsg } from '../../api/client';
import { BianqueEmpty } from '../shared/BianqueEmpty';

// 样例描述与 e2e/评测用例同源的表达习惯——点卡片等同于一次真实提问。
const PROMPT_ITEMS = [
  {
    key: 'incident',
    icon: <BugOutlined style={{ color: '#ff4d4f' }} />,
    label: '排查线上故障',
    description: 'web-01 负载飙到 8，接口大量超时，帮忙排查',
  },
  {
    key: 'patrol',
    icon: <ScanOutlined style={{ color: 'var(--fn-color-brand)' }} />,
    label: '变更前巡检',
    description: '变更前巡检，检查系统健康状态并输出风险清单',
  },
  {
    key: 'security',
    icon: <SafetyCertificateOutlined style={{ color: '#d48806' }} />,
    label: '安全基线审计',
    description: '帮我审计一下这台机器的安全配置',
  },
  {
    key: 'qa',
    icon: <QuestionCircleOutlined style={{ color: '#52c41a' }} />,
    label: '运维问答',
    description: 'K8s Pod 频繁重启一般是什么原因？',
  },
];

export function Welcome(props: {
  onCreated: (sessionId: string) => void;
  onAdvanced: () => void;
}) {
  const { onCreated, onAdvanced } = props;
  const { message } = AntApp.useApp();
  const [value, setValue] = useState('');
  const [busy, setBusy] = useState(false);

  const submit = (textArg?: string) => {
    const text = (textArg ?? value).trim();
    if (!text || busy) return;
    setBusy(true);
    void createSession(text, '', '')
      .then((r) => {
        setValue('');
        onCreated(r.session_id);
      })
      .catch((e) => message.error(errMsg(e, '创建失败')))
      .finally(() => setBusy(false));
  };

  return (
    <div className="welcome">
      <BianqueEmpty />
      <h1 className="welcome-title">我能帮你做什么？</h1>
      <p className="welcome-sub">报障描述、巡检请求、运维问题或通用任务，直接输入回车即发起对话</p>
      <Prompts
        className="welcome-prompts"
        wrap
        items={PROMPT_ITEMS}
        onItemClick={({ data }) => submit(String(data.description ?? ''))}
      />
      <div className="welcome-box">
        <div className="welcome-chips">
          <Button type="link" size="small" style={{ marginLeft: 'auto' }} onClick={onAdvanced}>
            更多选项（执行策略 / 指定专家）
          </Button>
        </div>
        <Sender
          value={value}
          onChange={setValue}
          onSubmit={() => submit()}
          loading={busy}
          placeholder="描述问题即可，如：web-01 负载飙到 8，接口超时"
        />
      </div>
    </div>
  );
}
