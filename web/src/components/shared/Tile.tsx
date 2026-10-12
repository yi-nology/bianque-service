// 名称色块瓦片（市场/事件源等资产卡共用）：按名称哈希取底色+首字母，深色主题友好。
const TILE_COLORS = ['var(--fn-color-brand)', '#13c2c2', '#722ed1', '#eb2f96', '#fa8c16', '#52c41a', '#2f54eb', '#faad14'];

function tileColor(name: string): string {
  let h = 0;
  for (let i = 0; i < name.length; i++) h = (h * 31 + name.charCodeAt(i)) >>> 0;
  return TILE_COLORS[h % TILE_COLORS.length];
}

export function Tile({ name, size = 44 }: { name: string; size?: number }) {
  const bg = tileColor(name);
  return (
    <div
      style={{
        width: size, height: size, borderRadius: 10, background: bg, color: '#fff',
        display: 'grid', placeItems: 'center', fontWeight: 700, fontSize: size * 0.42,
        flexShrink: 0, userSelect: 'none',
      }}
      aria-label={name}
    >
      {(name[0] ?? '?').toUpperCase()}
    </div>
  );
}
