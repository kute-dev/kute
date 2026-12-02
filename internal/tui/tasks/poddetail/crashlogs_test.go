package poddetail

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/kute-dev/kute/internal/kube"
)

type crashLogCall struct {
	container string
	previous  bool
}

type fakeCrashLogs struct {
	lines []string
	err   error
	calls []crashLogCall
}

func (f *fakeCrashLogs) TerminatedLogTail(_ context.Context, _, _, container string, previous bool) ([]string, error) {
	f.calls = append(f.calls, crashLogCall{container, previous})
	return f.lines, f.err
}

// restartedPod is a Running container whose previous run segfaulted — the
// shape behind the user's "exit 139" banner.
func restartedPod(finished time.Time) *corev1.Pod {
	pod := runningPod("api-0", "default", "node-a")
	pod.Status.ContainerStatuses[0].RestartCount = 2
	pod.Status.ContainerStatuses[0].LastTerminationState = corev1.ContainerState{
		Terminated: &corev1.ContainerStateTerminated{
			ExitCode: 139, Reason: "Error",
			FinishedAt:  metav1.NewTime(finished),
			ContainerID: "containerd://abc",
		},
	}
	return pod
}

func openWithCrashLogs(t *testing.T, pod *corev1.Pod, reader *fakeCrashLogs) Model {
	t.Helper()
	lister := fakeLister{objs: map[kube.ResourceKind][]runtime.Object{kube.KindPod: {pod}}}
	m := New(Config{Session: newSession(), Lister: lister, CrashLogs: reader, Namespace: "default", Name: "api-0"})
	m.SetSize(120, 50)
	return step(t, m, m.load()())
}

func reload(t *testing.T, m Model) Model {
	t.Helper()
	updated, cmd := m.Update(kube.ResourceChangedMsg{Kind: kube.KindPod})
	m = *updated.(*Model)
	if cmd != nil {
		m = step(t, m, cmd())
	}
	return m
}

// The banner shows the crashed run's last notable lines — warnings, errors
// and the stack — read from the previous run, under a heading.
func TestTerminationBannerShowsCrashedRunTail(t *testing.T) {
	reader := &fakeCrashLogs{lines: []string{
		"info: Microsoft.Hosting.Lifetime[0] Application started",
		"info: request served in 3ms",
		"warn: Npgsql pool exhausted, waiting",
		"fail: Npgsql.NpgsqlConnector[0] Breaking connector",
		"info: shutting down",
		"Segmentation fault (core dumped)",
	}}
	m := openWithCrashLogs(t, restartedPod(time.Now().Add(-time.Hour)), reader)
	if len(reader.calls) != 1 || !reader.calls[0].previous || reader.calls[0].container != "app" {
		t.Fatalf("calls = %+v, want one previous-run read for container app", reader.calls)
	}
	view := plain(m.Render())
	for _, want := range []string{
		"crashed run · last 3 lines",
		"warn: Npgsql pool exhausted",
		"fail: Npgsql.NpgsqlConnector[0] Breaking connector",
		"Segmentation fault (core dumped)",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("banner missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "request served") {
		t.Errorf("banner shows an info line when notable ones exist:\n%s", view)
	}
}

// A read that fails — the kubelet no longer holds the run, or Forbidden —
// says so in one line rather than leaving the banner silently incomplete.
func TestTerminationBannerShowsCrashLogError(t *testing.T) {
	reader := &fakeCrashLogs{err: errors.New(`previous terminated container "app" in pod "api-0" not found`)}
	view := plain(openWithCrashLogs(t, restartedPod(time.Now().Add(-time.Hour)), reader).Render())
	if !strings.Contains(view, `crashed run logs unavailable · previous terminated container "app"`) {
		t.Fatalf("banner missing the unavailable line:\n%s", view)
	}
}

// Watch reloads that don't change the terminated run read nothing; a new
// crash (a later finishedAt) reads its tail once.
func TestCrashLogTailReadOncePerTermination(t *testing.T) {
	pod := restartedPod(time.Now().Add(-time.Hour))
	reader := &fakeCrashLogs{lines: []string{"ERR boom"}}
	m := openWithCrashLogs(t, pod, reader)
	for range 3 {
		m = reload(t, m)
	}
	if len(reader.calls) != 1 {
		t.Fatalf("unrelated reloads re-read the tail: %d calls, want 1", len(reader.calls))
	}

	pod.Status.ContainerStatuses[0].LastTerminationState.Terminated.FinishedAt = metav1.Now()
	reader.lines = []string{"ERR second boom"}
	m = reload(t, m)
	if len(reader.calls) != 2 {
		t.Fatalf("a new termination was not read: %d calls, want 2", len(reader.calls))
	}
	if view := plain(m.Render()); !strings.Contains(view, "ERR second boom") {
		t.Fatalf("banner still shows the old run's tail:\n%s", view)
	}
}

// A container that crashed and never restarted is read as its current run,
// and one with no container ID (never created) isn't read at all.
func TestCrashLogTailCurrentRunAndUnreadableRun(t *testing.T) {
	pod := runningPod("api-0", "default", "node-a")
	pod.Status.ContainerStatuses[0].State = corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{
		ExitCode: 1, Reason: "Error", FinishedAt: metav1.Now(), ContainerID: "containerd://job",
	}}
	reader := &fakeCrashLogs{lines: []string{"ERR job failed"}}
	openWithCrashLogs(t, pod, reader)
	if len(reader.calls) != 1 || reader.calls[0].previous {
		t.Fatalf("calls = %+v, want one current-run read", reader.calls)
	}

	lost := restartedPod(time.Now())
	lost.Status.ContainerStatuses[0].LastTerminationState.Terminated.ContainerID = ""
	reader = &fakeCrashLogs{}
	openWithCrashLogs(t, lost, reader)
	if len(reader.calls) != 0 {
		t.Fatalf("read logs for a run with no container ID: %+v", reader.calls)
	}
}

func TestPickCrashLines(t *testing.T) {
	// No notable line: the plain tail, blanks dropped.
	got := pickCrashLines([]string{"a", "", "b", "c", "d", "e", "f"}, "")
	if strings.Join(got, ",") != "b,c,d,e,f" {
		t.Errorf("plain tail = %q", got)
	}
	// Lines the termination message already shows are not repeated.
	got = pickCrashLines([]string{"ERR one", "ERR two"}, "ERR two\n")
	if strings.Join(got, ",") != "ERR one" {
		t.Errorf("deduped = %q", got)
	}
	// A Go panic's stack frames count as part of the crash.
	got = pickCrashLines([]string{"INF ok", "panic: nil map", "goroutine 1 [running]:", "\t/src/main.go:12 +0x1"}, "")
	if len(got) != 3 || got[0] != "panic: nil map" {
		t.Errorf("stack = %q", got)
	}
}
