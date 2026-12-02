package poddetail

import (
	"fmt"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/kute-dev/kute/internal/kube"
)

func renderTerminated(t *testing.T, term *corev1.ContainerStateTerminated) string {
	t.Helper()
	pod := runningPod("api-0", "default", "node-a")
	pod.Status.ContainerStatuses[0].RestartCount = 2
	pod.Status.ContainerStatuses[0].LastTerminationState = corev1.ContainerState{Terminated: term}
	lister := fakeLister{objs: map[kube.ResourceKind][]runtime.Object{kube.KindPod: {pod}}}
	m := New(Config{Session: newSession(), Lister: lister, Namespace: "default", Name: "api-0"})
	m.SetSize(120, 50)
	m = step(t, m, m.Init()())
	return plain(m.Render())
}

// Exit 139 is SIGSEGV: the banner names the signal and says in words what
// it means, and says how long the run lasted before it died.
func TestTerminationBannerNamesSignalAndRunDuration(t *testing.T) {
	finished := metav1.NewTime(time.Now().Add(-time.Hour))
	started := metav1.NewTime(finished.Add(-12 * time.Second))
	view := renderTerminated(t, &corev1.ContainerStateTerminated{
		ExitCode: 139, Reason: "Error", StartedAt: started, FinishedAt: finished,
	})
	for _, want := range []string{
		"exit 139 · Error · SIGSEGV · ran 12s · 1h ago",
		"was killed by SIGSEGV (segmentation fault).",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("banner missing %q:\n%s", want, view)
		}
	}
}

// An ordinary exit status is not a signal, and a run with no startedAt has
// no duration — neither is invented.
func TestTerminationBannerPlainExitHasNoSignalOrDuration(t *testing.T) {
	view := renderTerminated(t, &corev1.ContainerStateTerminated{
		ExitCode: 1, Reason: "Error", FinishedAt: metav1.NewTime(time.Now().Add(-time.Minute)),
	})
	if !strings.Contains(view, "exited with code 1.") {
		t.Errorf("banner missing plain exit line:\n%s", view)
	}
	for _, bad := range []string{"SIG", "ran "} {
		if strings.Contains(view, bad) {
			t.Errorf("banner renders %q for a plain exit without startedAt:\n%s", bad, view)
		}
	}
}

// The termination message is shown verbatim under the body line, and a long
// one keeps its tail — where a log-fallback message has the crash.
func TestTerminationBannerShowsMessageTail(t *testing.T) {
	var lines []string
	for i := 1; i <= 10; i++ {
		lines = append(lines, fmt.Sprintf("log line %02d", i))
	}
	lines[9] = "panic: runtime error: invalid memory address"
	view := renderTerminated(t, &corev1.ContainerStateTerminated{
		ExitCode: 2, Reason: "Error", FinishedAt: metav1.Now(), Message: strings.Join(lines, "\n") + "\n",
	})
	for _, want := range []string{"… 4 earlier lines of the termination message", "log line 05", "panic: runtime error: invalid memory address"} {
		if !strings.Contains(view, want) {
			t.Errorf("banner missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "log line 04") {
		t.Errorf("banner shows a line before the kept tail:\n%s", view)
	}
}

func TestExitSignal(t *testing.T) {
	for code, want := range map[int32]string{137: "SIGKILL", 139: "SIGSEGV", 143: "SIGTERM", 134: "SIGABRT"} {
		if got, _, ok := kube.ExitSignal(code); !ok || got != want {
			t.Errorf("ExitSignal(%d) = %q, %v; want %q", code, got, ok, want)
		}
	}
	for _, code := range []int32{0, 1, 127, 128, 255} {
		if _, _, ok := kube.ExitSignal(code); ok {
			t.Errorf("ExitSignal(%d) reported a signal", code)
		}
	}
}
