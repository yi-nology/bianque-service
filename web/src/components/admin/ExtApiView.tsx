// 外部接入页（管理员，批次四百五十四）：把「工作流 → 可嵌入小气泡」这条能力
// **在控制台里说清楚**，并给出可复制即用的接入物料。
//
// # 这一页解决什么
//
// 批次四百五十一把外部接入面做出来了（internal/extapi：REST + SSE + 挂件脚本 +
// 演示页 + Go SDK），但它**缺省硬关**、**零曝光** ⇒ 想接的人不知道它存在、不知道怎么
// 接、不知道 token 从哪来 ⇒ 能力等于没有。
//
// # 形态取舍（为什么这一页「没有 token 输入框、没有运行统计」）
//
// - **不显示 token**：token 是 bearer 凭据，在前端回显 = 进浏览器历史/日志/截图 ⇒
//   这一页只说「token 从哪来、怎么轮换」，不给它上镜。
// - **不做运行统计**：那要主服务面加一个聚合端点（改 IDL + 生成 wire 类型），而它
//   会把 token 明文与白名单全文带到前端——不该带。等真有接入方了再按需开。
// - **只做探活**：用公开静态件 HEAD 探一次（不惊动 401 登录框），回答「这个面开了没」。
//
// ⇒ 这一页的交付物是**接入物料**：conf 片段、来源登记口径、可复制的嵌入片段、
// 三步向导。拿到这页，管理员不需要看源码就能把接入方带起来。
import {
  Alert,
  App as AntApp,
  Button,
  Card,
  Descriptions,
  Space,
  Spin,
  Steps,
  Tag,
  Typography,
} from 'antd';
import { useEffect, useState } from 'react';
import {
  extapiBase,
  extapiDemoUrl,
  extapiEmbedSnippet,
  probeExtApi,
  type ExtApiProbe,
} from '../../api/extapi';

const { Paragraph, Text } = Typography;

const CONF_SNIPPET = `# 215 宿主：/opt/bianque/etc/config-prod.yaml
ext_api:
  enabled: true
  token: "<接入 token>"        # 或用环境变量 BQ_EXT_API_TOKEN（不要写进仓库）
  addr: "0.0.0.0:8990"        # ⚠️ 不能写 127.0.0.1：compose 发布了 8990 端口，
                              #    docker 的端口转发进的是容器网卡 ⇒ 绑回环会收不到
  allowed_origins:            # 接入方站点来源（逗号分隔）；同源部署可留空
    - "https://your-site.example.com"`;

const DATA_ATTRS: [string, string][] = [
  ['data-token', '接入 token（也可用 window.BIANQUE_WIDGET_CONFIG 统一配）'],
  ['data-api', '扁鹊挂件基址（省略时按脚本自身地址推导，一般不用填）'],
  ['data-workflow', '默认选中的工作流 slug（不填则由使用者在气泡里现选）'],
  ['data-title', '面板标题'],
  ['data-position', '"left" 贴到左侧（缺省 right）'],
  ['data-theme', '"light" / "dark" 强制主题（缺省跟随系统）'],
  ['data-greeting', '打开面板时的开场白'],
];

export function ExtApiView() {
  const { message } = AntApp.useApp();
  const [probe, setProbe] = useState<ExtApiProbe | null>(null);
  const [loading, setLoading] = useState(true);

  useEffect(() => {
    let alive = true;
    probeExtApi().then((r) => {
      if (alive) {
        setProbe(r);
        setLoading(false);
      }
    });
    return () => {
      alive = false;
    };
  }, []);

  const copy = async (text: string, label: string) => {
    try {
      await navigator.clipboard.writeText(text);
      message.success(`${label}已复制`);
    } catch {
      message.error('复制失败，请手动选中');
    }
  };

  const base = extapiBase();
  // 片段由 api 层生成（可测：判据钉在真正拼出来的字符串上，见 api/extapi.test.ts）。
  const snippet = extapiEmbedSnippet();

  const statusTag = () => {
    if (loading) return <Tag>探测中…</Tag>;
    if (!probe) return <Tag>未知</Tag>;
    if (probe.state === 'online') return <Tag color="green">已开启</Tag>;
    if (probe.state === 'forbidden') return <Tag color="orange">异常</Tag>;
    return <Tag color="default">未开启</Tag>;
  };

  return (
    <Space direction="vertical" size="middle" style={{ width: '100%' }}>
      <Card
        title={
          <Space>
            外部接入
            {statusTag()}
          </Space>
        }
        extra={
          <Space>
            <Button onClick={() => window.open(extapiDemoUrl(), '_blank', 'noopener')}>
              打开接入演示页
            </Button>
            <Button
              onClick={() => {
                setLoading(true);
                probeExtApi().then((r) => {
                  setProbe(r);
                  setLoading(false);
                });
              }}
            >
              重新探测
            </Button>
          </Space>
        }
      >
        <Paragraph type="secondary">
          把扁鹊的<strong>工作流</strong>以「右下角小气泡」的形式嵌进别的程序：宿主页面里
          选一条工作流、提一个问题，后续每条消息都在<strong>这次工作流的上下文</strong>里继续追问。
          对外是 <Text code>GET /v1/workflows</Text> / <Text code>POST /v1/runs</Text> /
          <Text code>GET /v1/runs/&#123;id&#125;/events</Text>（SSE）/
          <Text code>POST /v1/runs/&#123;id&#125;/questions</Text>（同工作流二次提问）。
        </Paragraph>
        <Descriptions size="small" column={1} bordered>
          <Descriptions.Item label="公开基址">
            <Text code>{base}</Text>
          </Descriptions.Item>
          <Descriptions.Item label="接入演示页">
            <Text code>{extapiDemoUrl()}</Text>
            <Text type="secondary" style={{ marginLeft: 8 }}>
              （公开：挂件外观 + 嵌入片段 + 工作流清单预览）
            </Text>
          </Descriptions.Item>
          <Descriptions.Item label="探活">
            {loading ? (
              <Spin size="small" />
            ) : probe?.state === 'online' ? (
              <Text type="success">服务在线（响应 {probe.ms}ms）</Text>
            ) : probe?.state === 'forbidden' ? (
              <Text type="warning">{probe.reason}</Text>
            ) : (
              <Text type="secondary">
                未开启或不可达{probe && 'state' in probe ? `：${probe.reason}` : ''}
              </Text>
            )}
          </Descriptions.Item>
        </Descriptions>
      </Card>

      <Card title="接入向导">
        <Alert
          type="info"
          showIcon
          style={{ marginBottom: 12 }}
          message="逐条工作流的嵌入入口在工作流页"
          description={
            <span style={{ fontSize: 13 }}>
              要把**某一条**工作流嵌给外部程序 ⇒ 走
              <Text strong>工作流 → 操作列 →「嵌入」</Text>：那里直接给出这条工作流的
              嵌入片段（已带 <Text code>data-workflow</Text>）、一键「试一试」，
              并会对**团队私有链**直接禁用（对外不可见，嵌了必然失败）。
              <br />
              本页管的是**全局面**：要不要开、token、来源登记。
            </span>
          }
        />
        <Steps
          direction="vertical"
          size="small"
          items={[
            {
              title: '① 服务端开启（缺省硬关）',
              description: (
                <Space direction="vertical" size="small" style={{ width: '100%' }}>
                  <Paragraph style={{ marginBottom: 0 }}>
                    外部接入面 <Text code>ext_api.enabled</Text> 缺省 <Text code>false</Text>（装包≠开洞
                    同纪律）。开启时 <Text code>token</Text> 必填——token 空则启动即失败，
                    不允许裸奔。
                  </Paragraph>
                  <pre
                    style={{
                      margin: 0,
                      padding: 12,
                      background: 'rgba(17,24,39,0.05)',
                      borderRadius: 8,
                      fontSize: 12.5,
                      whiteSpace: 'pre-wrap',
                    }}
                  >
                    {CONF_SNIPPET}
                  </pre>
                  <Button size="small" onClick={() => copy(CONF_SNIPPET, 'conf 片段')}>
                    复制 conf 片段
                  </Button>
                </Space>
              ),
            },
            {
              title: '② 登记来源（浏览器同源策略）',
              description: (
                <Paragraph style={{ marginBottom: 0 }}>
                  挂件页面在<strong>接入方的域名</strong>上，请求要发到扁鹊 ⇒ 平台侧必须登记
                  接入方的来源，否则浏览器会拦掉（表现为「气泡挂上了但发不出消息」）。
                  把接入方站点的 origin（形如 <Text code>https://your-site.example.com</Text>）
                  加进 <Text code>ext_api.allowed_origins</Text>。
                  <br />
                  <Text type="secondary">
                    挂件与扁鹊<strong>同源部署</strong>时无需登记；登记
                    <Text code>*</Text> 会把 token 的可达面扩到任意站点，慎用。
                  </Text>
                </Paragraph>
              ),
            },
            {
              title: '③ 贴片段',
              description: (
                <Paragraph style={{ marginBottom: 0 }}>
                  把下面这行贴进接入方页面 <Text code>&lt;/body&gt;</Text> 前即可——零构建、零依赖。
                </Paragraph>
              ),
            },
          ]}
        />
      </Card>

      <Card title="嵌入片段">
        <pre
          style={{
            margin: 0,
            padding: 14,
            background: 'rgba(17,24,39,0.05)',
            borderRadius: 10,
            fontSize: 12.5,
            whiteSpace: 'pre-wrap',
            wordBreak: 'break-all',
          }}
        >
          {snippet}
        </pre>
        <Space style={{ marginTop: 12 }} wrap>
          <Button size="small" onClick={() => copy(snippet, '嵌入片段')}>
            复制片段
          </Button>
        </Space>
        <Descriptions size="small" column={1} style={{ marginTop: 16 }}>
          {DATA_ATTRS.map(([k, v]) => (
            <Descriptions.Item key={k} label={<Text code>{k}</Text>}>
              {v}
            </Descriptions.Item>
          ))}
        </Descriptions>
      </Card>

      <Card title="接入方式">
        <Descriptions size="small" column={1} bordered>
          <Descriptions.Item label="网页挂件">
            上面那段 <Text code>&lt;script&gt;</Text>（本页与演示页均可复制）。
          </Descriptions.Item>
          <Descriptions.Item label="REST / SSE">
            <Text code>GET /v1/workflows</Text> · <Text code>POST /v1/runs</Text> ·
            <Text code>GET /v1/runs/&#123;id&#125;/events</Text>（SSE，带游标 after）·
            <Text code>POST /v1/runs/&#123;id&#125;/questions</Text>。
          </Descriptions.Item>
          <Descriptions.Item label="Go 程序">
            仓内零依赖 SDK：<Text code>sdk/bianque</Text>。
          </Descriptions.Item>
        </Descriptions>
      </Card>

      <Alert
        type="warning"
        showIcon
        message="治理与安全口径（接入前请读）"
        description={
          <Space direction="vertical" size={4}>
            <Text>
              · <strong>机器身份</strong>：外部调用以 <Text code>extapi:server</Text> 身份发起，
              不进配额、不触发目标反问——审计与审批分离不会被冒充的真人身份搞串。
            </Text>
            <Text>
              · <strong>钉在 plan 档</strong>：外部程序没有审批面 ⇒ 诊断照跑，
              <strong>改动类动作仍须人在控制台里批</strong>。
            </Text>
            <Text>
              · <strong>token 是 bearer 凭据</strong>：谁拿到就等于谁的身份，不要提交进仓库、
              不要贴进公开页面；当前是<strong>单一 token</strong>，无法单独吊销某个接入方——
              换发即全量换发。
            </Text>
            <Text>
              · <strong>本页不回显 token</strong>：回显即进浏览器历史/日志/截图。token 请从服务端
              配置面直接获取。
            </Text>
          </Space>
        }
      />
    </Space>
  );
}
