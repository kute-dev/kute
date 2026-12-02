package fake

import (
	"context"
	"fmt"

	"github.com/kute-dev/kute/internal/kube"
)

// TerminatedLogTail is kube.Cluster.TerminatedLogTail for --demo and
// tests: the last kube.CrashLogTailLines of the container's seeded previous
// run (SeedPreviousLogs) for a previous read, so the banner's tail and 5b's
// previous-run view show the same crash; otherwise the seeded lines for the
// container (else the pod). A demo crash-looping container's seeded lines
// are its crashed run's output, which is what the kubelet serves for both a
// previous and a current-terminated read. Nothing seeded answers the way a
// kubelet that no longer holds the run does.
func (c *Cluster) TerminatedLogTail(_ context.Context, namespace, pod, container string, previous bool) ([]string, error) {
	c.mu.Lock()
	lines, ok := []string(nil), false
	if previous {
		lines, ok = c.logs[previousLogsPrefix+namespace+"/"+pod+"/"+container]
	}
	if !ok {
		lines, ok = c.logs[namespace+"/"+pod+"/"+container]
	}
	if !ok {
		lines = c.logs[namespace+"/"+pod]
	}
	lines = append([]string(nil), lines...)
	c.mu.Unlock()
	if len(lines) == 0 {
		if previous {
			return nil, fmt.Errorf("previous terminated container %q in pod %q not found", container, pod)
		}
		return nil, nil
	}
	if n := int64(len(lines)); n > kube.CrashLogTailLines {
		lines = lines[n-kube.CrashLogTailLines:]
	}
	return lines, nil
}
