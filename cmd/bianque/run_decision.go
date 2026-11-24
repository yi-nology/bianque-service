package main

// 决策模型快路径的装配（自 run.go 拆出，理由同 run_services/run_chains：
// 主装配文件已近阈值，每批新装配面单开文件，避免它继续膨胀）。

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/oekit/logx"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"github.com/oagentkit/llm/decision"
	ekitretry "github.com/oekit/concurrency/retry"
)

// setDecisionFace 装配决策模型快路径（System One 协议：Jev 托管 / Laya 自托管）。
//
// 三态模式（conf decision.mode，缺省 off）：off=不调用；shadow=调用但只记不采
// （行为面零变更，用于上线前测一致率与延迟）；active=达门槛即采纳。
//
// 纪律：装配失败**只 WARN 不阻断**——决策面是加速件，端点没起来时整条路由链
// 照旧走 LLM 面（fail-open）。但**不静默**：gauge 落 unconfigured，值班一眼能看出
// 「模式开了却没端点」与「有意关掉」的区别。
func setDecisionFace(intent *scheduler.IntentRouter, cfg *conf.Config, log logx.Logger) {
	mode := cfg.Decision.DecisionMode()
	if !cfg.Decision.DecisionOn() {
		metrics.SetDecisionState("off")
		return
	}
	if !cfg.Decision.DecisionConfigured() {
		log.Warnf("决策面 mode=%s 但 decision.base_url 未配——决策快路径不生效（路由照旧走 LLM 面）", mode)
		metrics.SetDecisionState("unconfigured")
		return
	}
	// 超时口径单源：客户端的 http 超时与快路径的 ctx 超时**必须同源**——客户端
	// 超时更小的话，ctx 给的窗口形同虚设（真机实弹踩过：ctx 5s / http 10s 时，
	// 端点冷加载的等待被 http 层先砍断）。
	timeout := time.Duration(cfg.Decision.Timeout)
	if timeout <= 0 {
		timeout = scheduler.DefaultDecisionTimeout
	}
	client, err := decision.New(decision.Config{
		BaseURL: cfg.Decision.BaseURL,
		APIKey:  os.Getenv(cfg.Decision.DecisionAPIKeyEnv()),
		Model:   cfg.Decision.Model,
		Timeout: timeout,
	})
	if err != nil {
		log.Warnf("决策面客户端装配失败（回落 LLM 面）: %v", err)
		metrics.SetDecisionState("unconfigured")
		return
	}
	spec := scheduler.DecisionFaceSpec{
		Client:        client,
		Mode:          mode,
		MinConfidence: cfg.Decision.MinConfidence,
		Timeout:       timeout,
	}
	if err := intent.SetDecisionFace(spec); err != nil {
		log.Warnf("决策面装配失败（回落 LLM 面）: %v", err)
		metrics.SetDecisionState("unconfigured")
		return
	}
	log.Infof("决策面已装配: mode=%s base_url=%s model=%s min_confidence=%.2f timeout=%v", mode,
		cfg.Decision.BaseURL, orDefault(cfg.Decision.Model, "服务端自选"), cfg.Decision.MinConfidence, timeout)
	// 异步预热端点（**不阻断启动**）：决策端点首次调用要加载检查点（自托管 Laya
	// 实测几十秒），不预热则首个用户请求必然撞超时 ⇒ 表现为「配了但路由一点没变」
	// 的静默假生效。预热用独立的长超时客户端（冷加载可能超过快路径的 30s 窗口）。
	go warmupDecisionFace(client, cfg, log)
}

// warmupDecisionFace 后台预热决策端点（尽力而为，失败只记指标与 WARN）。
func warmupDecisionFace(client *decision.Client, cfg *conf.Config, log logx.Logger) {
	warm, err := decision.New(decision.Config{
		BaseURL: cfg.Decision.BaseURL,
		APIKey:  os.Getenv(cfg.Decision.DecisionAPIKeyEnv()),
		Model:   cfg.Decision.Model,
		Timeout: 3 * time.Minute, // 冷加载窗口（端点要下/加载检查点）
	})
	if err != nil {
		return
	}
	// 预热**要重试**：决策端点可能正在启动（自托管 Laya 首次启动要加载检查点，
	// 实测数十秒~数分钟；此时端点未就绪，首个请求必然失败）。一次失败就放弃会让
	// 「后启动的端点」永远配不上——故退避重试几次。退避骨架走 oekit/concurrency/retry
	// （run.go 装配面同一纪律，批次四百八十二收编：本文件是仓内第五份手写循环残部；
	// 固定 5s 间隔语义不变；ctx 仍 Background——预热本就是 fire-and-forget，无人 join）。
	const tries = 3
	start := time.Now()
	lastErr := ekitretry.Do(context.Background(), ekitretry.Config{
		Attempts: tries,
		Delay:    5 * time.Second,
	}, func(attempt int) error {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		err := warm.Warmup(ctx)
		if err == nil {
			metrics.ObserveDecision("warmup", time.Since(start).Seconds())
			log.Infof("决策端点预热完成（%v，第 %d 次尝试）", time.Since(start).Round(time.Millisecond), attempt)
		}
		return err
	})
	if lastErr != nil {
		metrics.ObserveDecision("warmup_error", time.Since(start).Seconds())
		log.Warnf("决策端点预热失败（%d 次尝试，不影响启动：请求侧 fail-open 回落 LLM 面）: %v", tries, lastErr)
	}
}

// orDefault 空串兜底（展示用）。
func orDefault(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}
