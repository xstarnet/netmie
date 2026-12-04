package v2ray

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/xtls/xray-core/app/observatory"
	"github.com/xtls/xray-core/features/extension"
	"github.com/xtls/xray-core/features/routing"
)

// NodeSnapshot 只暴露用于展示的字段，不返回密码、UUID 或完整配置。
type NodeSnapshot struct {
	Available   bool         `json:"available"`
	SampledAt   int64        `json:"sampledAt"`
	SelectedTag string       `json:"selectedTag"`
	Nodes       []NodeStatus `json:"nodes"`
}
type NodeStatus struct {
	Tag         string `json:"tag"`
	Protocol    string `json:"protocol"`
	Address     string `json:"address"`
	Port        int    `json:"port"`
	Network     string `json:"network"`
	Security    string `json:"security"`
	State       string `json:"state"`
	Delay       int64  `json:"delay"`
	LastChecked int64  `json:"lastChecked"`
	Reason      string `json:"reason,omitempty"`
}

func snapshotNodes(raw []byte, observed []*observatory.OutboundStatus) ([]NodeStatus, error) {
	var config struct {
		Outbounds []struct {
			Tag      string `json:"tag"`
			Protocol string `json:"protocol"`
			Settings struct {
				Vnext []struct {
					Address string `json:"address"`
					Port    int    `json:"port"`
				} `json:"vnext"`
				Servers []struct {
					Address string `json:"address"`
					Port    int    `json:"port"`
				} `json:"servers"`
			} `json:"settings"`
			Stream struct {
				Network  string `json:"network"`
				Security string `json:"security"`
			} `json:"streamSettings"`
		} `json:"outbounds"`
	}
	if err := json.Unmarshal(raw, &config); err != nil {
		return nil, fmt.Errorf("读取节点配置失败")
	}
	states := map[string]*observatory.OutboundStatus{}
	for _, status := range observed {
		if status != nil {
			states[status.OutboundTag] = status
		}
	}
	nodes := make([]NodeStatus, 0)
	for _, out := range config.Outbounds {
		switch out.Protocol {
		case "", "freedom", "blackhole", "dns", "loopback":
			continue
		}
		node := NodeStatus{Tag: out.Tag, Protocol: out.Protocol, Network: out.Stream.Network, Security: out.Stream.Security, State: "pending"}
		if len(out.Settings.Vnext) > 0 {
			node.Address = out.Settings.Vnext[0].Address
			node.Port = out.Settings.Vnext[0].Port
		} else if len(out.Settings.Servers) > 0 {
			node.Address = out.Settings.Servers[0].Address
			node.Port = out.Settings.Servers[0].Port
		}
		if status := states[out.Tag]; status != nil && status.LastTryTime > 0 {
			node.LastChecked = status.LastTryTime
			if status.Alive {
				node.State = "alive"
				node.Delay = status.Delay
			} else {
				node.State = "dead"
				node.Reason = "连接或握手失败"
				reason := strings.ToLower(status.LastErrorReason)
				if strings.Contains(reason, "timeout") || strings.Contains(reason, "deadline exceeded") {
					node.Reason = "探测超时"
				}
			}
		}
		nodes = append(nodes, node)
	}
	return nodes, nil
}

func (xw *XrayWrapper) NodeSnapshot() (*NodeSnapshot, error) {
	xw.mu.RLock()
	defer xw.mu.RUnlock()
	if !xw.running || xw.instance == nil {
		return &NodeSnapshot{Nodes: []NodeStatus{}}, nil
	}
	var states []*observatory.OutboundStatus
	if observer, ok := xw.instance.GetFeature(extension.ObservatoryType()).(extension.Observatory); ok {
		message, err := observer.GetObservation(context.Background())
		if err != nil {
			return nil, fmt.Errorf("读取探测状态失败")
		}
		if result, ok := message.(*observatory.ObservationResult); ok {
			states = result.Status
		}
	}
	nodes, err := snapshotNodes(xw.rawJSON, states)
	if err != nil {
		return nil, err
	}
	result := &NodeSnapshot{Available: true, SampledAt: time.Now().Unix(), Nodes: nodes}
	if len(nodes) == 1 {
		result.SelectedTag = nodes[0].Tag
	} else if router, ok := xw.instance.GetFeature(routing.RouterType()).(routing.BalancerPrincipleTarget); ok {
		targets, err := router.GetPrincipleTarget("xnet-auto")
		if err != nil {
			return nil, fmt.Errorf("读取自动选择结果失败")
		}
		if len(targets) > 0 {
			result.SelectedTag = targets[0]
		}
	}
	return result, nil
}

func (e *Engine) NodeSnapshot() (*NodeSnapshot, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.xrayWrapper == nil {
		return &NodeSnapshot{Nodes: []NodeStatus{}}, nil
	}
	return e.xrayWrapper.NodeSnapshot()
}
