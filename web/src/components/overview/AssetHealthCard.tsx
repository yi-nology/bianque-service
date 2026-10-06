// 总览资产健康卡（admin）：五张资产面小卡栅格，降级面计 ? 并标注，点击跳对应资产页。
import { Card, Col, Row, Typography } from 'antd';
import type { OverviewAssetsView } from '../../types/api';
import { ASSET_CARDS } from './overviewConstants';
import type { AssetNavView } from './overviewConstants';

// 资产健康卡：degradedFaces=聚合失败的面（该面计 ?）；onOpenAsset 跳对应资产视图（tab=子页签）。
export function AssetHealthCard(props: { assets: OverviewAssetsView; degradedFaces: string[]; onOpenAsset: (view: AssetNavView, tab?: string) => void }) {
  const { assets: a, degradedFaces, onOpenAsset } = props;
  const degradedSet = new Set(degradedFaces);
  return (
    <Card size="small" title="资产健康" style={{ marginTop: 12 }}>
      <Row gutter={[12, 12]}>
        {ASSET_CARDS.map((c) => {
          const degraded = degradedSet.has(c.face);
          return (
            <Col xs={12} md={4} key={c.face}>
              <Card size="small" hoverable onClick={() => onOpenAsset(c.view, c.tab)} style={{ textAlign: 'center' }}>
                <div style={{ fontSize: 18, marginBottom: 4 }}>
                  {c.icon} <b>{degraded ? '?' : c.total(a)}</b>
                </div>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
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
