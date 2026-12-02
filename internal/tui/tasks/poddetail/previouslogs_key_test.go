package poddetail

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/kute-dev/kute/internal/kube"
	"github.com/kute-dev/kute/internal/tui/verbs"
)

// crashedAppPod is multiContainerPod whose "app" container has a previous
// terminated run the kubelet still holds; "sidecar" has none.
func crashedAppPod() *corev1.Pod {
	pod := multiContainerPod("api-0", "default", "node-a")
	pod.Status.ContainerStatuses[0].RestartCount = 2
	pod.Status.ContainerStatuses[0].LastTerminationState = corev1.ContainerState{
		Terminated: &corev1.ContainerStateTerminated{ExitCode: 139, Reason: "Error", ContainerID: "containerd://old"},
	}
	return pod
}

func hasHint(m Model, key string) bool {
	for _, group := range m.Keybar().Groups {
		for _, hint := range group {
			if hint.Key == key {
				return true
			}
		}
	}
	return false
}

// 'L' opens the selected container's previous run, and is offered only on
// a container that has one — it follows the CONTAINERS selection.
func TestPreviousLogsKeyFollowsSelection(t *testing.T) {
	lister := fakeLister{objs: map[kube.ResourceKind][]runtime.Object{kube.KindPod: {crashedAppPod()}}}
	var opened string
	openPrevious := func(_ kube.Pod, container string, _, _ int) (tea.Model, tea.Cmd) {
		opened = container
		return sentinelTask{}, nil
	}
	m := New(Config{Session: newSession(), Lister: lister, OpenPreviousLogs: openPrevious, Namespace: "default", Name: "api-0"})
	m.SetSize(120, 40)
	m = step(t, m, m.Init()())

	if !hasHint(m, verbs.PreviousLogs.Key) {
		t.Fatalf("keybar lacks %q on a crashed container: %+v", verbs.PreviousLogs.Key, m.Keybar().Groups)
	}
	updated, _ := m.Update(tea.KeyPressMsg{Text: verbs.PreviousLogs.Key})
	if _, ok := updated.(sentinelTask); !ok || opened != "app" {
		t.Fatalf("L → %T for %q, want the previous-logs task for app", updated, opened)
	}

	// On sidecar, which never crashed, L is neither offered nor acted on.
	opened = ""
	m = step(t, m, tea.KeyPressMsg{Text: "down"})
	if hasHint(m, verbs.PreviousLogs.Key) {
		t.Fatalf("keybar offers %q on a container with no previous run", verbs.PreviousLogs.Key)
	}
	updated, _ = m.Update(tea.KeyPressMsg{Text: verbs.PreviousLogs.Key})
	if _, ok := updated.(sentinelTask); ok || opened != "" {
		t.Fatalf("L opened previous logs for %q, a container with no previous run", opened)
	}
}

// Without the seam wired, the verb doesn't exist on the screen.
func TestPreviousLogsHiddenWithoutSeam(t *testing.T) {
	lister := fakeLister{objs: map[kube.ResourceKind][]runtime.Object{kube.KindPod: {crashedAppPod()}}}
	m := New(Config{Session: newSession(), Lister: lister, Namespace: "default", Name: "api-0"})
	m.SetSize(120, 40)
	m = step(t, m, m.Init()())
	if hasHint(m, verbs.PreviousLogs.Key) {
		t.Fatal("keybar offers L with no OpenPreviousLogs wired")
	}
}
