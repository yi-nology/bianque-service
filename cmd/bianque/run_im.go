// run_im.go — IM 入站通道平面装配（自 run.go 拆出）：回环调试件走 conf/env，真实通道
// 以 bq_im_channel 表单源（yaml 一次性幂等 seed + 写后 Resync 动态生效）。
package main

import (
	"context"

	"github.com/oekit/bootstrap"
	"github.com/oekit/gormx/tenant"
	"github.com/oekit/logx"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/credentials"
	"git.enjoye.top/enjoydream/bianque/internal/im"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service"
	"github.com/yi-nology/goagent-kernel/eventbus"
)

// setupIMPlane IM 入站通道平面（批次八十二出站连接型；批次九十三 DB 化）：回环调试件走
// conf/env 装配（BQ_IM_LOOPBACK=1），真实通道（lark）以 bq_im_channel 表单源——
// 启动时 yaml im.channels 一次性幂等 seed（env 凭证顺手密封搬家），控制台 IM 页
// 增删改启停，写后 Resync 动态生效。装包≠开洞：全空时不拉起平面。
func setupIMPlane(rootCtx context.Context, cfg *conf.Config, app *bootstrap.App, db *gorm.DB,
	sessions *service.SessionSvc, attSvc *service.AttachmentSvc, credStore *credentials.Store,
	bus *eventbus.Bus, reqSvc *service.RequirementSvc, log logx.Logger) *service.ImSvc {
	var imLoop *im.LoopbackChannel
	var imMgr *im.Manager
	imSvc := service.NewImSvc(db, nil, nil, credStore, bus)
	imDBRows, _ := repo.ListImChannels(rootCtx, db)
	if cfg.IM.Loopback || cfg.IM.Enabled || cfg.IM.LoopbackMember || len(imDBRows) > 0 {
		api, reqHook := service.NewSessionAPIWithRequirements(sessions, db, attSvc, reqSvc)
		imMgr = im.NewManager(db, api)
		imMgr.SetRequirementHook(reqHook)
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
		// 入口准入闸（批次五百二十五，方案 §3.2）：缺省 legacy = 不装配（存量行为）。
		// observe/enforce 由 conf intake.mode 或 env BQ_INTAKE_MODE 显式开启。
		if g := service.NewIntakeGateFromConf(cfg, db); g != nil {
			imMgr.SetIntake(g)
			log.Infof("入口准入闸已启用（intake.mode=%s）：判定结果落 bq_admission", cfg.IntakeMode())
		}
		imSvc.SetResync(func() error {
			specs, err := imSvc.DesiredSpecs(rootCtx)
			if err != nil {
				return err
			}
			imMgr.Resync(rootCtx, specs)
			return nil
		})
		if err := imSvc.ResyncNow(); err != nil {
			log.Errorf("IM 通道首拉对账失败: %v", err)
		}
		app.GoBackground("im-channels", func(ctx context.Context) {
			ctx = tenant.WithoutScope(ctx) // 批733豁免：后台=跨用户治理面（sweep/恢复/自动化的受众是全库行）
			if err := imMgr.Run(ctx); err != nil && ctx.Err() == nil {
				log.Errorf("IM 通道平面退出: %v", err)
			}
		})
	}
	return imSvc
}
