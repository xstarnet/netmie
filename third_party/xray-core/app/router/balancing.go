package router

import (
	"context"
	sync "sync"
	"time"

	"github.com/xtls/xray-core/app/observatory"
	"github.com/xtls/xray-core/common"
	"github.com/xtls/xray-core/common/errors"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/features/extension"
	"github.com/xtls/xray-core/features/outbound"
)

type BalancingStrategy interface {
	PickOutbound([]string) string
}

type BalancingPrincipleTarget interface {
	GetPrincipleTarget([]string) []string
}

type RoundRobinStrategy struct {
	FallbackTag string

	ctx         context.Context
	observatory extension.Observatory
	mu          sync.Mutex
	index       int
}

func (s *RoundRobinStrategy) InjectContext(ctx context.Context) {
	s.ctx = ctx
	if len(s.FallbackTag) > 0 {
		common.Must(core.RequireFeatures(s.ctx, func(observatory extension.Observatory) error {
			s.observatory = observatory
			return nil
		}))
	}
}

func (s *RoundRobinStrategy) GetPrincipleTarget(strings []string) []string {
	return strings
}

func (s *RoundRobinStrategy) PickOutbound(tags []string) string {
	if s.observatory != nil {
		observeReport, err := s.observatory.GetObservation(s.ctx)
		if err == nil {
			aliveTags := make([]string, 0)
			if result, ok := observeReport.(*observatory.ObservationResult); ok {
				status := result.Status
				statusMap := make(map[string]*observatory.OutboundStatus)
				for _, outboundStatus := range status {
					statusMap[outboundStatus.OutboundTag] = outboundStatus
				}
				for _, candidate := range tags {
					if outboundStatus, found := statusMap[candidate]; found {
						if outboundStatus.Alive {
							aliveTags = append(aliveTags, candidate)
						}
					} else {
						// unfound candidate is considered alive
						aliveTags = append(aliveTags, candidate)
					}
				}
				tags = aliveTags
			}
		}
	}

	n := len(tags)
	if n == 0 {
		// goes to fallbackTag
		return ""
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	tag := tags[s.index%n]
	s.index = (s.index + 1) % n
	return tag
}

type mobileUDPFilterKey struct{}

// WithMobileUDPFilter 为移动 UDP 均衡器提供真实探测结果。
func WithMobileUDPFilter(ctx context.Context, available func(string) bool) context.Context {
	return context.WithValue(ctx, mobileUDPFilterKey{}, available)
}

type Balancer struct {
	mobileUDPFilter func(string) bool
	selectors       []string
	strategy        BalancingStrategy
	ohm             outbound.Manager
	fallbackTag     string

	override        override
	fallbackLogMu   sync.Mutex
	fallbackLogAt   time.Time
	fallbackSkipped int
}

func (b *Balancer) logFallback(reason string) {
	b.fallbackLogMu.Lock()
	defer b.fallbackLogMu.Unlock()
	b.fallbackSkipped++
	now := time.Now()
	if b.fallbackLogAt.IsZero() || now.Sub(b.fallbackLogAt) >= 30*time.Second {
		errors.LogWarning(context.Background(), "均衡器回退至 [", b.fallbackTag, "]（", reason, "，累计 ", b.fallbackSkipped, " 次）")
		b.fallbackLogAt = now
		b.fallbackSkipped = 0
	}
}

// PickOutbound picks the tag of a outbound
func (b *Balancer) PickOutbound() (string, error) {
	candidates, err := b.SelectOutbounds()
	if err != nil {
		if b.fallbackTag != "" {
			errors.LogInfo(context.Background(), "fallback to [", b.fallbackTag, "], due to error: ", err)
			return b.fallbackTag, nil
		}
		return "", err
	}
	if b.mobileUDPFilter != nil {
		eligible := make([]string, 0, len(candidates))
		for _, candidate := range candidates {
			if b.mobileUDPFilter(candidate) {
				eligible = append(eligible, candidate)
			}
		}
		if len(eligible) == 0 {
			return b.fallbackTag, nil
		}
		return b.selectMobileUDP(eligible), nil
	}
	var tag string
	if o := b.override.Get(); o != "" {
		tag = o
	} else {
		tag = b.strategy.PickOutbound(candidates)
	}
	if tag == "" {
		if b.fallbackTag != "" {
			b.logFallback("探活尚未完成或全部节点暂未存活")
			return b.fallbackTag, nil
		}
		// will use default handler
		return "", errors.New("balancing strategy returns empty tag")
	}
	return tag, nil
}

func (b *Balancer) selectMobileUDP(eligible []string) string {
	if tag := b.strategy.PickOutbound(eligible); tag != "" {
		return tag
	}
	return b.fallbackTag
}

func (b *Balancer) InjectContext(ctx context.Context) {
	if contextReceiver, ok := b.strategy.(extension.ContextReceiver); ok {
		contextReceiver.InjectContext(ctx)
	}
}

// SelectOutbounds select outbounds with selectors of the Balancer
func (b *Balancer) SelectOutbounds() ([]string, error) {
	hs, ok := b.ohm.(outbound.HandlerSelector)
	if !ok {
		return nil, errors.New("outbound.Manager is not a HandlerSelector")
	}
	tags := hs.Select(b.selectors)
	return tags, nil
}

// GetPrincipleTarget implements routing.BalancerPrincipleTarget
func (r *Router) GetPrincipleTarget(tag string) ([]string, error) {
	if b, ok := (*r.balancers.Load())[tag]; ok {
		if s, ok := b.strategy.(BalancingPrincipleTarget); ok {
			candidates, err := b.SelectOutbounds()
			if err != nil {
				return nil, errors.New("unable to select outbounds").Base(err)
			}
			return s.GetPrincipleTarget(candidates), nil
		}
		return nil, errors.New("unsupported GetPrincipleTarget")
	}
	return nil, errors.New("cannot find tag")
}

// SetOverrideTarget implements routing.BalancerOverrider
func (r *Router) SetOverrideTarget(tag, target string) error {
	if b, ok := (*r.balancers.Load())[tag]; ok {
		b.override.Put(target)
		return nil
	}
	return errors.New("cannot find tag")
}

// GetOverrideTarget implements routing.BalancerOverrider
func (r *Router) GetOverrideTarget(tag string) (string, error) {
	if b, ok := (*r.balancers.Load())[tag]; ok {
		return b.override.Get(), nil
	}
	return "", errors.New("cannot find tag")
}
