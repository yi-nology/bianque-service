// Markdown 渲染器的懒加载边界：react-markdown 生态（unified/remark/micromark）较重，
// 动态 import 使其独立成异步 chunk——会话列表等首屏不下载，仅报告首次渲染时拉取。
import ReactMarkdown from 'react-markdown';
import remarkGfm from 'remark-gfm';

export default function Markdown({ text }: { text: string }) {
  return <ReactMarkdown remarkPlugins={[remarkGfm]}>{text}</ReactMarkdown>;
}
