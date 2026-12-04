package observatory

import (
	"context"
	"fmt"
	"sync"
	"testing"
)

func TestObservationSnapshotIndependent(t *testing.T) {
	o := &Observer{}
	o.updateStatusForResult("proxy", &ProbeResult{Alive: true, Delay: 12})
	message, err := o.GetObservation(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	snapshot := message.(*ObservationResult)
	o.updateStatusForResult("proxy", &ProbeResult{Alive: false, LastErrorReason: "offline"})
	if !snapshot.Status[0].Alive || snapshot.Status[0].Delay != 12 || snapshot.Status[0].LastErrorReason != "" {
		t.Fatal("后续探测修改了已经返回的快照")
	}
	snapshot.Status[0].OutboundTag = "caller-modified"
	fresh, _ := o.GetObservation(context.Background())
	if fresh.(*ObservationResult).Status[0].OutboundTag != "proxy" {
		t.Fatal("调用方修改了内部状态")
	}
	o.clearRemovedOutbounds(nil)
	if len(snapshot.Status) != 1 {
		t.Fatal("移除节点修改了旧快照")
	}
}

func TestObservationConcurrentSnapshots(t *testing.T) {
	o := &Observer{}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for worker := 0; worker < 6; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			<-start
			for i := 0; i < 500; i++ {
				switch worker {
				case 0, 1:
					o.updateStatusForResult(fmt.Sprintf("proxy-%d", worker), &ProbeResult{Alive: i%2 == 0, Delay: int64(i), LastErrorReason: "offline"})
				case 2:
					o.clearRemovedOutbounds([]string{"proxy-0"})
				default:
					message, err := o.GetObservation(context.Background())
					if err != nil {
						t.Error(err)
						return
					}
					for _, status := range message.(*ObservationResult).Status {
						// 模拟路由与 RPC 消费者；允许调用方持有、修改自己的快照。
						if status.OutboundTag == "" {
							t.Error("读到尚未初始化的节点")
						}
						if status.Alive && status.LastErrorReason != "" {
							t.Error("读到混合状态")
						}
						status.Delay = -1
					}
				}
			}
		}(worker)
	}
	close(start)
	wg.Wait()
}
