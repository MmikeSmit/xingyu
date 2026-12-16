package security

import (
	"context"
	"fmt"
	"time"

	"shier-cdk/internal/config"
	"shier-cdk/internal/store"
)

type BreakerStats struct {
	Tripped       bool               `json:"tripped"`
	TripReason    string             `json:"trip_reason"`
	WindowSize    int                `json:"window_size"`
	MaxRatio      float64            `json:"max_ratio"`
	TotalSample   int                `json:"total_sample"`
	DeclineCount  int                `json:"decline_count"`
	DeclineRatio  float64            `json:"decline_ratio"`
	TrippedBINs   map[string]float64 `json:"tripped_bins"`
}

// DeclineCircuitBreaker protects the upstream Virtual Card Platform (VCC) OpenAPI account
// from malicious competitor attacks that intentionally submit blacklisted/locked accounts or abandon 3DS
// to push the merchant's card decline ratio over the platform's 15% suspension threshold.
type DeclineCircuitBreaker struct {
	cfg   *config.Config
	state *store.StateStore
}

func NewDeclineCircuitBreaker(cfg *config.Config, state *store.StateStore) *DeclineCircuitBreaker {
	return &DeclineCircuitBreaker{cfg: cfg, state: state}
}

// CheckActorAllowed verifies whether a client IP or device fingerprint is temporarily blocked
// due to repeated card declines or intentional 3DS challenge timeouts.
func (b *DeclineCircuitBreaker) CheckActorAllowed(ctx context.Context, ip, deviceID string) (bool, string) {
	if reason, banned := b.state.Get(ctx, "cb:ban:ip:"+ip); banned {
		return false, reason
	}
	if deviceID != "" {
		if reason, banned := b.state.Get(ctx, "cb:ban:dev:"+deviceID); banned {
			return false, reason
		}
	}
	return true, ""
}

// IsGlobalOrBINTripped checks whether global card issuance or a specific BIN is tripped into protective hold.
func (b *DeclineCircuitBreaker) IsGlobalOrBINTripped(ctx context.Context, bin string) (bool, string) {
	if reason, tripped := b.state.Get(ctx, "cb:tripped:global"); tripped {
		return true, reason
	}
	if bin != "" {
		if reason, tripped := b.state.Get(ctx, "cb:tripped:bin:"+bin); tripped {
			return true, reason
		}
	}
	return false, ""
}

// RecordOutcome records a card transaction outcome ("ok" or "decline") and trips the breaker if threshold exceeded.
func (b *DeclineCircuitBreaker) RecordOutcome(ctx context.Context, bin, ip, deviceID string, success bool) (trippedNow bool, reason string) {
	tag := "ok"
	if !success {
		tag = "decline"
	}

	// 1. Global sliding window
	globalWin := b.state.PushBoundedWindow(ctx, "cb:win:global", tag, b.cfg.CircuitBreakerWindow)
	gTotal, gDeclines, gRatio := calcRatio(globalWin)
	if !success && gTotal >= b.cfg.CircuitBreakerMinTx && gRatio >= b.cfg.CircuitBreakerMaxRatio {
		msg := fmt.Sprintf("全局虚拟卡拒付率触发保护熔断 (近 %d 笔拒付 %d 笔, 拒付率 %.1f%% >= 阈值 %.1f%%)",
			gTotal, gDeclines, gRatio*100, b.cfg.CircuitBreakerMaxRatio*100)
		_ = b.state.Set(ctx, "cb:tripped:global", msg, 2*time.Hour)
		trippedNow = true
		reason = msg
	}

	// 2. Per-BIN sliding window
	if bin != "" {
		binWin := b.state.PushBoundedWindow(ctx, "cb:win:bin:"+bin, tag, b.cfg.CircuitBreakerWindow)
		bTotal, bDeclines, bRatio := calcRatio(binWin)
		if !success && bTotal >= b.cfg.CircuitBreakerMinTx && bRatio >= b.cfg.CircuitBreakerMaxRatio {
			msg := fmt.Sprintf("卡段 BIN %s 拒付率触发保护熔断 (%d/%d = %.1f%%)", bin, bDeclines, bTotal, bRatio*100)
			_ = b.state.Set(ctx, "cb:tripped:bin:"+bin, msg, 2*time.Hour)
			if !trippedNow {
				trippedNow = true
				reason = msg
			}
		}
	}

	// 3. Per-Actor (IP / Device) rapid decline protection: 3 failures in 30 mins -> 1h cooldown ban
	if !success {
		if ip != "" {
			ipFails := b.state.IncrWindow(ctx, "cb:actor_fail:ip:"+ip, 30*time.Minute)
			if ipFails >= 3 {
				_ = b.state.Set(ctx, "cb:ban:ip:"+ip, "当前网络连续多次触发支付拒付或验证超时，系统已临时启动风控保护 (冷却 60 分钟)", time.Hour)
			}
		}
		if deviceID != "" {
			devFails := b.state.IncrWindow(ctx, "cb:actor_fail:dev:"+deviceID, 30*time.Minute)
			if devFails >= 3 {
				_ = b.state.Set(ctx, "cb:ban:dev:"+deviceID, "当前设备连续多次触发支付拒付或验证超时，系统已临时启动风控保护 (冷却 60 分钟)", time.Hour)
			}
		}
	}

	return trippedNow, reason
}

func (b *DeclineCircuitBreaker) Snapshot(ctx context.Context, trackedBINs []string) BreakerStats {
	globalWin := b.state.GetBoundedWindow(ctx, "cb:win:global", b.cfg.CircuitBreakerWindow)
	total, declines, ratio := calcRatio(globalWin)
	reason, tripped := b.state.Get(ctx, "cb:tripped:global")

	trippedBINs := make(map[string]float64)
	for _, bin := range trackedBINs {
		if _, ok := b.state.Get(ctx, "cb:tripped:bin:"+bin); ok {
			_, _, br := calcRatio(b.state.GetBoundedWindow(ctx, "cb:win:bin:"+bin, b.cfg.CircuitBreakerWindow))
			trippedBINs[bin] = br
		}
	}

	return BreakerStats{
		Tripped:      tripped,
		TripReason:   reason,
		WindowSize:   b.cfg.CircuitBreakerWindow,
		MaxRatio:     b.cfg.CircuitBreakerMaxRatio,
		TotalSample:  total,
		DeclineCount: declines,
		DeclineRatio: ratio,
		TrippedBINs:  trippedBINs,
	}
}

func (b *DeclineCircuitBreaker) Reset(ctx context.Context, trackedBINs []string) {
	keys := []string{"cb:tripped:global", "cb:win:global"}
	for _, bin := range trackedBINs {
		keys = append(keys, "cb:tripped:bin:"+bin, "cb:win:bin:"+bin)
	}
	b.state.Del(ctx, keys...)
}

func calcRatio(win []string) (total int, declines int, ratio float64) {
	total = len(win)
	if total == 0 {
		return 0, 0, 0
	}
	for _, v := range win {
		if v == "decline" {
			declines++
		}
	}
	return total, declines, float64(declines) / float64(total)
}
