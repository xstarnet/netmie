package v2ray

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/xtls/xray-core/app/observatory"
)

func TestNodeSnapshotSanitizedAndStates(t *testing.T) {
	raw := []byte(`{"outbounds":[{"tag":"ss","protocol":"shadowsocks","settings":{"servers":[{"address":"ss.test","port":443,"password":"secret-password"}]}},{"tag":"vl","protocol":"vless","settings":{"vnext":[{"address":"vless.test","port":8443,"users":[{"id":"secret-uuid"}]}]},"streamSettings":{"network":"ws","security":"tls"}},{"tag":"wait","protocol":"trojan"},{"tag":"direct","protocol":"freedom"}]}`)
	nodes, err := snapshotNodes(raw, []*observatory.OutboundStatus{{OutboundTag: "ss", Alive: true, Delay: 42, LastTryTime: 100}, {OutboundTag: "vl", Alive: false, LastTryTime: 101, LastErrorReason: "timeout secret-password"}})
	require.NoError(t, err)
	require.Len(t, nodes, 3)
	require.Equal(t, "alive", nodes[0].State)
	require.EqualValues(t, 42, nodes[0].Delay)
	require.Equal(t, "vless.test", nodes[1].Address)
	require.Equal(t, 8443, nodes[1].Port)
	require.Equal(t, "探测超时", nodes[1].Reason)
	require.Equal(t, "tls", nodes[1].Security)
	require.Equal(t, "pending", nodes[2].State)
	encoded, err := json.Marshal(nodes)
	require.NoError(t, err)
	for _, secret := range []string{"secret-password", "secret-uuid", "users", "settings"} {
		require.False(t, strings.Contains(string(encoded), secret))
	}
}

func TestNodeSnapshotStopped(t *testing.T) {
	snapshot, err := NewXrayWrapper(nil).NodeSnapshot()
	require.NoError(t, err)
	require.False(t, snapshot.Available)
	require.Empty(t, snapshot.SelectedTag)
	require.Empty(t, snapshot.Nodes)
}
