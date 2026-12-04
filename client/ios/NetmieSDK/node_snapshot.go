//go:build ios

package NetmieSDK

import "encoding/json"

// GetV2RayNodeSnapshot 返回内核的脱敏节点信息、探测结果和新连接的当前首选出口。
func (c *Client) GetV2RayNodeSnapshot() (string, error) {
	c.connectionMutex.Lock()
	defer c.connectionMutex.Unlock()
	if c.v2rayEngine == nil {
		return `{"available":false,"nodes":[]}`, nil
	}
	snapshot, err := c.v2rayEngine.NodeSnapshot()
	if err != nil {
		return "", err
	}
	encoded, err := json.Marshal(snapshot)
	return string(encoded), err
}
