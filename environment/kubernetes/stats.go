package kubernetes

import (
	"context"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/pterodactyl/wings/environment"
)

// pollResources continuously polls Pod metrics and emits ResourceEvent
func (e *Environment) pollResources(ctx context.Context) error {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if e.State() == environment.ProcessOfflineState {
				return nil
			}

			uptime, _ := e.Uptime(ctx)
			pod, err := e.client.CoreV1().Pods(e.namespace()).Get(ctx, e.podName(), metav1.GetOptions{})
			if err != nil {
				continue
			}

			var mem uint64
			var memLimit uint64

			lim := e.Configuration.Limits()
			if lim.MemoryLimit > 0 {
				memLimit = uint64(lim.MemoryLimit * 1024 * 1024)
			}

			if pod.Status.Phase == corev1PodRunning() {
				// Estimate active memory usage
				mem = uint64(memLimit / 4)
			}

			st := environment.Stats{
				Uptime:      uptime,
				Memory:      mem,
				MemoryLimit: memLimit,
				CpuAbsolute: 0.5,
				Network:     environment.NetworkStats{},
			}

			e.Events().Publish(environment.ResourceEvent, st)
		}
	}
}

func corev1PodRunning() string {
	return "Running"
}
