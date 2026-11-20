// 终态处理报告：Markdown 渲染（remark-gfm 支持表格）+ 一键复制原文（IM 分享）。
// animate（缺省 true）：首次渲染该报告即打字机逐字揭示——实况与回放同一体验；
// 同文本二次渲染（视图切换/重开会话）经 revealed 缓存秒出，不再重播。
// 质量反馈（批次四十七，对标 ZCode feedback 现场预填）：卡片尾部「有帮助/有问题」
// 一键提交，问题反馈可附备注；会话/案例/报告快照由服务端补齐，可溯源。
// 受众分档+打印导出（批次一百四十四，对标行业 deep-research 报告双档）：完整/摘要
// Segmented 直连 store（仅当本卡展示的就是 store 权威报告时出现——live 流/回放拼接
// 文本无档位语义）；打印走 visibility 方案只出报告卡，浏览器另存 PDF 即存档路径。
// 报告净化（批次一百五十七）：多轮接力模型会把组装 prompt 脚手架（system-reminder
// 块/【调度上下文】等）复述进报告字段——打字机/复制/导出全走净化后文本；证据要点
// 段折叠默认收起（技术噪声墙不顶在主流里）。
import { App as AntApp, Button, Card, Collapse, Segmented, Space, Tag, Typography } from 'antd';
import { ApartmentOutlined, DownOutlined, FileSearchOutlined, ForkOutlined, PrinterOutlined, RightOutlined, ThunderboltOutlined } from '@ant-design/icons';
import { Sources } from '@ant-design/x';
import { Suspense, lazy, memo, useMemo, useState } from 'react';
import { useTypewriter } from '../../hooks/useTypewriter';
import { registerArtifact } from '../../api/artifacts';
import { errMsg } from '../../api/client';
import { useSessionStore } from '../../store/sessionStore';
import { VERDICT_STANCE_META } from '../../utils/vocab';
import { CopyButton } from '../shared/CopyButton';
import { sanitizeReportMd, splitEvidenceSection } from '../../utils/reportSanitize';
import { stabilizeStreamingMarkdown } from '../../utils/markdownStabilize';
import { parseEvidenceItems } from '../../utils/evidenceItems';
import { FeedbackBlock } from '../shared/FeedbackBlock';
import { ChartBlock } from '../charts/ChartBlock';
import type { ChartSpecVM } from '../../types/domain';

// react-markdown 生态经懒加载边界隔离（见 Markdown.tsx）：首屏不下载，报告到达时按需拉取。
const Markdown = lazy(() => import('./Markdown'));
// XMarkdown（批次一百六十八）：打字机揭示期的流式渲染器——逐字揭示的中间态是
// 「未闭合 markdown」（`**结论` / 半行表格），react-markdown 只能按字面闪现脚手架
// 待闭合才跳格式；XMarkdown 流式缓存对未闭合 token 优雅渲染。终态仍走 react-markdown
// （批一百五十七/一百五十九以生产报告实弹验证的净化+Setext 中和管线锚在该渲染器上）。
const XMarkdown = lazy(() => import('@ant-design/x-markdown'));

// 净化+证据切分一次算好：reveal 缓存键=净化后文本（同文二次渲染秒出不受净化影响）。
function useSanitizedReport(markdown: string) {
  const clean = useMemo(() => sanitizeReportMd(markdown), [markdown]);
  const split = useMemo(() => splitEvidenceSection(clean), [clean]);
  const main = split.evidence !== null ? `${split.pre}\n\n${split.post}`.trim() : clean;
  return { clean, main, evidence: split.evidence, evidenceCount: split.evidenceCount };
}

export const ReportCard = memo(function ReportCard({
  sessionID,
  markdown,
  animate,
  verdicts,
  charts,
  promotable,
  promoting,
  onPromote,
  draftable,
  drafting,
  onDraft,
  adviceHandoff,
  handoffLabel,
  handoffLoading,
  onAdviceHandoff,
}: {
  sessionID?: string;
  markdown: string;
  animate?: boolean;
  verdicts?: { agent: string; stance: string; reason?: string }[]; // 合议裁决（verdict_judged 留痕，无则不出区块）
  charts?: ChartSpecVM[]; // 关键图表（执行过程 plan_report.charts 聚合；空=不出区块）
  // 会话沉淀（批次二百零三）：入口由 EventTimeline 按「终报卡+非只读」下发，资格窄口径
  // （succeeded/非模板来源/人工身份）在服务端判定——点了不可沉淀会回显原因清单。
  promotable?: boolean;
  promoting?: boolean;
  onPromote?: () => void;
  // 生成工作流草稿（批三百零四，R7「交接」件）：评估报告改法建议→nl-draft 预填→
  // DAG 编辑器人工修剪确认→回流确定性轨。与「沉淀为工作流」（环节序列抽取）语义
  // 三分：本按钮固化的是**建议**（LLM 起草+ValidateSpec 兜底），沉淀抽取的是**环节**。
  draftable?: boolean;
  drafting?: boolean;
  onDraft?: () => void;
  // 通用执行交接（批次二百零七）：通用顾问评估报告的「按建议发起审批」——点击注入
  // 确认话术，引擎确定性进唯一治理管线（方案→审批→受审执行）；通用轨产物永远以待
  // 确认件形态存在（spec §3.3）。plan 档执行出口（批次二百五十）复用同组 props，
  // 标签换「按计划执行」（话术与构式清单由调用方按档形派发）。
  adviceHandoff?: boolean;
  handoffLabel?: string;
  handoffLoading?: boolean;
  onAdviceHandoff?: () => void;
}) {
  const { message } = AntApp.useApp();
  const { clean, main, evidence, evidenceCount } = useSanitizedReport(markdown);
  const { text, typing } = useTypewriter(main, animate !== false);
  // 证据要点 X Sources 化（批次一百六十七）：契约行结构化为来源卡列表（工具图标+
  // 编号+关键行），自由文本形态解析失败回落原 markdown 渲染不丢信息。
  const evidenceItems = useMemo(() => parseEvidenceItems(evidence), [evidence]);
  // 受众分档（批次一百四十四）：直连 store；仅当本卡展示的就是 store 权威报告时出开关
  //（live 增量流/回放拼接文本没有档位语义，切了也不作用于本卡）。
  const storeReport = useSessionStore((s) => s.report);
  const reportView = useSessionStore((s) => s.reportView);
  const setReportView = useSessionStore((s) => s.setReportView);
  const showViewToggle = markdown !== null && markdown === storeReport;

  // 导出为会话产物（批次八十六）：报告 Markdown 版本化入库（同标题重复导出=新版本），
  // 时间线出产物卡、可下载、可被 IM/webhook 链路引用。
  const [exporting, setExporting] = useState(false);
  // 关键图表折叠（批次623/628）：多图报告里每张 ~220px 高，3 张以上会把结论/证据
  // 推远——>2 张时默认收起（null=未手动操作，按数量决定；数据晚到也能正确取默认）。
  const [chartsOpen, setChartsOpen] = useState<boolean | null>(null);
  const chartsExpanded = chartsOpen ?? (charts?.length ?? 0) <= 2;
  const exportArtifact = () => {
    if (!sessionID) return;
    setExporting(true);
    void registerArtifact({
      session_id: sessionID,
      kind: 'report',
      title: '诊断报告',
      content: clean,
      mime_type: 'text/markdown',
      reason: 'export',
    })
      .then((r) => message.success(`已导出为会话产物（v${r.seq}，时间线可见可下载）`))
      .catch((e) => message.error(errMsg(e, '导出失败')))
      .finally(() => setExporting(false));
  };

  return (
    <Card
      size="small"
      title="处理报告"
      className="report-print-area report-octop"
      extra={
        <Space size={6}>
          {showViewToggle && (
            <Segmented
              size="small"
              value={reportView}
              options={[
                { label: '完整', value: 'full' },
                { label: '摘要', value: 'summary' },
              ]}
              onChange={(v) => setReportView(v as 'full' | 'summary')}
            />
          )}
          {sessionID && (
            <Button size="small" loading={exporting} onClick={exportArtifact}>
              导出为产物
            </Button>
          )}
          {draftable && onDraft && (
            <Button size="small" icon={<ForkOutlined />} loading={drafting} onClick={onDraft}>
              生成工作流草稿
            </Button>
          )}
          {promotable && onPromote && (
            <Button size="small" icon={<ApartmentOutlined />} loading={promoting} onClick={onPromote}>
              沉淀为工作流
            </Button>
          )}
          {adviceHandoff && onAdviceHandoff && (
            <Button size="small" icon={<ThunderboltOutlined />} loading={handoffLoading} onClick={onAdviceHandoff}>
              {handoffLabel ?? '按建议发起审批'}
            </Button>
          )}
          <Button size="small" icon={<PrinterOutlined />} onClick={() => window.print()}>
            打印/PDF
          </Button>
          <CopyButton text={clean} tip="复制报告 Markdown">
            复制
          </CopyButton>
        </Space>
      }
    >
      {/* 复制永远给全文；揭示中容器挂 typing 类，行尾光标由 CSS ::after 接管。
          揭示期渲染器= XMarkdown 流式（未闭合 markdown 不闪字面脚手架，批次一百六十八）；
          chunk 加载窗口内的 fallback 用等宽明文占位，容器与类名不变。揭示完成切回
          react-markdown 终态渲染（净化管线锚点），两者同挂 .report-md 排版零跳变。 */}
      <div className={typing ? 'report-md report-md-typing' : 'report-md'}>
        {typing ? (
          <Suspense fallback={<div style={{ whiteSpace: 'pre-wrap' }}>{text}</div>}>
            <XMarkdown content={stabilizeStreamingMarkdown(text)} streaming={{ hasNextChunk: true }} escapeRawHtml disableDefaultStyles />
          </Suspense>
        ) : (
          <Suspense fallback={<div style={{ whiteSpace: 'pre-wrap' }}>{text}</div>}>
            <Markdown text={text} />
          </Suspense>
        )}
      </div>
      {/* 证据要点折叠（批次一百五十七）：证据编号是结论引用的锚（批一百三十八），保留
          可查但默认收起——20 行「[工具]（关键行：…）（编号：…）」不顶在结论与影响范围之间。
          批次一百六十七：契约行接 X Sources 来源卡（默认收起），非契约形态回落 markdown。 */}
      {evidence !== null &&
        (evidenceItems ? (
          <Sources
            className="report-evidence-sources"
            defaultExpanded={false}
            title={
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                证据要点（{evidenceCount} 条，点击展开）
              </Typography.Text>
            }
            items={evidenceItems.map((it) => ({
              key: it.ref ?? it.key,
              icon: <FileSearchOutlined style={{ color: 'var(--fn-color-brand)' }} />,
              // Sources 列表形态只渲染 icon+title（description 仅 inline popover 用）——
              // 关键行并进 title 双行节点，信息不落空。
              title: (
                <span style={{ display: 'inline-flex', flexDirection: 'column', gap: 1, verticalAlign: 'top' }}>
                  <span style={{ fontSize: 12 }}>
                    {it.tool}
                    <span className="mono" style={{ marginLeft: 8, color: 'var(--text-secondary)', fontSize: 11 }}>
                      {it.ref}
                    </span>
                  </span>
                  {it.detail && (
                    <span className="mono" style={{ fontSize: 11, color: 'var(--text-secondary)' }}>
                      {it.detail}
                    </span>
                  )}
                </span>
              ),
              description: it.detail,
            }))}
          />
        ) : (
          <Collapse
            ghost
            size="small"
            items={[
              {
                key: 'evidence',
                label: (
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    证据要点（{evidenceCount} 条，点击展开）
                  </Typography.Text>
                ),
                children: (
                  <div className="report-md">
                    <Suspense fallback={<div style={{ whiteSpace: 'pre-wrap' }}>{evidence}</div>}>
                      <Markdown text={evidence} />
                    </Suspense>
                  </div>
                ),
              },
            ]}
          />
        ))}
      {/* 关键图表（来自执行过程各环节 plan_report.charts 聚合）：终态报告是纯 Markdown，
          图表此前只能钻执行过程才看得到——汇总到答案面，读报告即见数据面。 */}
      {charts && charts.length > 0 && (
        <div className="report-charts report-charts--compact" style={{ marginTop: 10 }}>
          <button
            type="button"
            className="report-charts-toggle"
            aria-expanded={chartsExpanded}
            onClick={() => setChartsOpen(!chartsExpanded)}
          >
            {chartsExpanded ? <DownOutlined style={{ fontSize: 10 }} /> : <RightOutlined style={{ fontSize: 10 }} />}
            <Typography.Text type="secondary" style={{ fontSize: 11 }}>
              关键图表（{charts.length}，来自执行过程）
            </Typography.Text>
          </button>
          {chartsExpanded && (
            <div className="report-charts-grid">
              {charts.map((c, i) => (
                <ChartBlock key={`${c.kind}-${c.title ?? i}`} spec={c} />
              ))}
            </div>
          )}
        </div>
      )}
      {Array.isArray(verdicts) && verdicts.length > 0 && (
        <div style={{ marginTop: 8 }}>
          <Typography.Text type="secondary">专家交叉复核：</Typography.Text>
          {verdicts.map((v, i) => {
            const meta = VERDICT_STANCE_META[v.stance] ?? { color: 'default', label: v.stance };
            return (
              <Tag key={i} color={meta.color} title={v.reason}>
                {meta.label}·{v.agent}
              </Tag>
            );
          })}
        </div>
      )}
      {/* 质量反馈（打字机揭示完成后才出现——报告没读完时不催促评价） */}
      {!typing && sessionID && <FeedbackBlock sessionId={sessionID} />}
    </Card>
  );
});
