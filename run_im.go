// run_im.go — IM 入站通道平面装配（自 run.go 拆出）：回环调试件走 conf/env，真实通道
// 以 bq_im_channel 表单源（yaml 一次性幂等 seed + 写后 Resync 动态生效）。
package main

import (
	"context"

	"git.enjoye.top/enjoydream/ekit/bootstrap"
	"git.enjoye.top/enjoydream/ekit/observability/logx"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/credentials"
	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/im"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service"
)

// setupIMPlane IM 入站通道平面（批次八十二出站连接型；批次九十三 DB 化）：回环调试件走
// conf/env 装配（BQ_IM_LOOPBACK=1），真实通道（lark）以 bq_im_channel 表单源——
// 启动时 yaml im.channels 一次性幂等 seed（env 凭证顺手密封搬家），控制台 IM 页
// 增删改启停，写后 Resync 动态生效。装包≠开洞：全空时不拉起平面。
func setupIMPlane(rootCtx context.Context, cfg *conf.Config, app *bootstrap.App, db *gorm.DB,
	sessions *service.SessionSvc, attSvc *service.AttachmentSvc, credStore *credentials.Store,
	bus *eventbus.Bus, log logx.Logger) *service.ImSvc {
	var imLoop *im.LoopbackChannel
	var imMgr *im.Manager
	imSvc := service.NewImSvc(db, nil, nil, credStore, bus)
	imDBRows, _ := repo.ListImChannels(rootCtx, db)
	if cfg.IM.Loopback || cfg.IM.Enabled || cfg.IM.LoopbackMember || len(cfg.IM.Channels) > 0 || len(imDBRows) > 0 {
		imMgr = im.NewManager(db, service.NewSessionAPI(sessions, db, attSvc))
		if cfg.IM.Loopback {
			imLoop = im.NewLoopback("loopback")
			imMgr.Register(imLoop, im.ChannelDefaults{Entry: "incident", Host: "localhost"})
			log.Infof("IM 回环通道已启用（im.loopback）：POST /api/v1/im/loopback/inject")
		}
		if cfg.IM.LoopbackMember {
			// 群路由 member 档回环（批次八十五）：与 loopback 同实例并存，e2e 双态验证。
			imLoopM := im.NewLoopback("loopback-m")
			imMgr.Register(imLoopM, im.ChannelDefaults{Entry: "incident", Host: "localhost", GroupRouting: "member"})
			log.Infof("IM 回环通道（member 档）已启用：通道 loopback-m")
		}
		imSvc = service.NewImSvc(db, imMgr, imLoop, credStore, bus)
		for _, imch := range cfg.IM.Channels {
			switch imch.Kind {
			case "loopback":
				if !imch.Enabled {
					continue
				}
				imMgr.Register(im.NewLoopback(imch.ID), im.ChannelDefaults{
					Entry: imch.Entry, Host: imch.Host, Expert: imch.Expert,
					GroupRouting: imch.GroupRouting,
				})
				log.Infof("IM 回环通道（配置驱动）已装配: %s（群路由 %s）", imch.ID, imch.GroupRouting)
			default:
				// lark 等真实通道走 DB seed+Resync（下方）；其余 kind 由 DesiredSpecs
				// 以占位失败通道显形，不再 conf 直装配（批次九十三）。
			}
		}
		imSvc.SetResync(func() error {
			specs, err := imSvc.DesiredSpecs(rootCtx)
			if err != nil {
				return err
			}
			imMgr.Resync(rootCtx, specs)
			return nil
		})
		if len(cfg.IM.Channels) > 0 {
			imSvc.SyncFromConf(rootCtx, cfg.IM.Channels) // yaml 一次性 seed（幂等）
		}
		if err := imSvc.ResyncNow(); err != nil {
			log.Errorf("IM 通道首拉对账失败: %v", err)
		}
		app.GoBackground("im-channels", func(ctx context.Context) {
			if err := imMgr.Run(ctx); err != nil && ctx.Err() == nil {
				log.Errorf("IM 通道平面退出: %v", err)
			}
		})
	}
	return imSvc
}
