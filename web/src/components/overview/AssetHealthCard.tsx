// 总览资产健康卡（admin）：五张资产面小卡栅格，降级面计 ? 并标注，点击跳对应资产页。
import { Card, Col, Row, Typography } from 'antd';
import type { OverviewAssetsView } from '../../types/api';
import { ASSET_CARDS } from './overviewConstants';
import type { AssetNavView } from './overviewConstants';

// CARD_FLEX_BODY 等高卡的**内部对齐**（批次四百四五十）：root 纵向 flex + body
// `flex:1`（占满 head 之外的剩余高度）+ body 内 flex 列 ⇒ 子元素 `marginTop:'auto'`
// 贴底生效（数字同一线、说明同一底线）。
//
// ⚠️ body **不能**用 `height:100%`：Card 是 head+body 结构，body 占 100% 会连 head
// 一起超出卡体 ⇒ 内容被裁（实弹：说明文字直接消失）。
// ⚠️ antd Card 的语义插槽**没有 `root`**（见 antd/es/card/Card.d.ts）⇒ 根元素 flex
// 走 `style`，body 走 `styles.body`。
const CARD_FLEX_ROOT = { display: 'flex', flexDirection: 'column' } as const;
const CARD_FLEX_BODY = {
  body: { flex: 1, display: 'flex', flexDirection: 'column' },
} as const;

// 资产健康卡：degradedFaces=聚合失败的面（该面计 ?）；onOpenAsset 跳对应资产视图（tab=子页签）。
export function AssetHealthCard(props: { assets: OverviewAssetsView; degradedFaces: string[]; onOpenAsset: (view: AssetNavView, tab?: string) => void }) {
  const { assets: a, degradedFaces, onOpenAsset } = props;
  const degradedSet = new Set(degradedFaces);
  return (
    <Card size="small" title="资产健康" style={{ marginTop: 12 }}>
      {/* align="stretch"：antd Col 是 display:block ⇒ 不 stretch ⇒ 子卡高度随
          文案行数变化（高低不齐的根因，批次四百四五十）。 */}
      <Row gutter={[12, 12]} align="stretch">
        {ASSET_CARDS.map((c) => {
          const degraded = degradedSet.has(c.face);
          return (
            <Col xs={12} md={4} key={c.face}>
              {/* 等高 + 内部对齐（批次四百四五十）：卡体不撑满行高时，高度随文案
                  行数变化 ⇒ 五张子卡高低不齐（目视复核在案）。⇒ Card 撑满 + body
                  撑满 + flex 列布局：数字区顶部对齐、说明文字贴底（marginTop:auto），
                  ⇒ 数字在同一水平线、说明在同一底线。 */}
              <Card
                size="small"
                hoverable
                onClick={() => onOpenAsset(c.view, c.tab)}
                style={{ textAlign: 'center', height: '100%', ...CARD_FLEX_ROOT }}
                styles={CARD_FLEX_BODY}
              >
                <div style={{ fontSize: 18, marginBottom: 4 }}>
                  {c.icon} <b>{degraded ? '?' : c.total(a)}</b>
                </div>
                <Typography.Text type="secondary" style={{ fontSize: 12, marginTop: 'auto' }}>
                  {degraded ? `${c.label}（降级）` : `${c.label} · ${c.detail(a)}`}
                </Typography.Text>
              </Card>
            </Col>
          );
        })}
      </Row>
    </Card>
  );
}
