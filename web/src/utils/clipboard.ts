// 剪贴板单源：navigator.clipboard 在非 secure context（本项目明确支持的麒麟/局域网
// http 部署）下是 undefined，直接调用会同步抛 TypeError——降级 execCommand 兜底。
// 此前 ReportCard 有健壮实现、ShareButton 裸调（http 内网复制必炸且无提示）。
export async function copyText(text: string): Promise<void> {
  try {
    await navigator.clipboard.writeText(text);
  } catch {
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.style.position = 'fixed';
    ta.style.opacity = '0';
    document.body.appendChild(ta);
    ta.select();
    document.execCommand('copy');
    document.body.removeChild(ta);
  }
}
