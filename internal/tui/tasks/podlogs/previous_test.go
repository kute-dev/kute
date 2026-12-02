package podlogs

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/kute-dev/kute/internal/kube"
	"github.com/kute-dev/kute/internal/tui"
	"github.com/kute-dev/kute/internal/tui/verbs"
)

// previousModel is testModel with a streamer, a session, and "app" marked
// as having a previous run.
func previousModel(streamer *fakeStreamer) Model {
	m := New(Config{
		Session: &tui.Session{Theme: tui.Dark(), Location: tui.Location{Context: "ctx"}},
		Pod: SelectedPod{
			Context: "ctx", Namespace: "default", Name: "api",
			Containers:   []string{"app", "sidecar"},
			PreviousRuns: map[string]bool{"app": true},
		},
		Streamer: streamer,
	})
	m.SetSize(100, 24)
	return m
}

func keybarHints(m Model) map[string]string {
	out := map[string]string{}
	for _, group := range m.Keybar().Groups {
		for _, hint := range group {
			out[hint.Key] = hint.Label
		}
	}
	return out
}

func pressCmd(t *testing.T, m *Model, key string) tea.Cmd {
	t.Helper()
	_, cmd := m.Update(tea.KeyPressMsg{Text: key, Code: rune(key[0])})
	return cmd
}

// A previous-run read is one finished request — previous=true, never
// follow, no since-window — and ends as a closed stream, not a reconnect.
func TestRunStreamPreviousReadsFinishedRunOnce(t *testing.T) {
	t.Parallel()
	streamer := &fakeStreamer{connects: map[string][]string{
		"app": {"2026-12-02T10:00:00Z INF starting\n2026-12-02T10:00:04Z ERR segmentation fault\n"},
	}}
	m := previousModel(streamer)
	m.previous = true

	msgs := collectRunStream(m)
	var lines []string
	for _, msg := range msgs {
		if line, ok := msg.(logLineMsg); ok {
			lines = append(lines, line.entry.Message)
		}
	}
	if len(lines) != 2 || !strings.Contains(lines[1], "segmentation fault") {
		t.Fatalf("lines = %q, want the run's two lines", lines)
	}
	if _, ok := msgs[len(msgs)-1].(streamClosedMsg); !ok {
		t.Fatalf("last message = %#v, want streamClosedMsg", msgs[len(msgs)-1])
	}
	if len(streamer.requests) != 1 {
		t.Fatalf("requests = %+v, want exactly one", streamer.requests)
	}
	req := streamer.requests[0]
	if !req.Previous || req.Follow || req.SinceSeconds != 0 || req.Container != "app" {
		t.Fatalf("request = %+v, want previous, no follow, no since-window", req)
	}
}

// When the kubelet no longer has the run, its own error is the screen —
// never an empty "no logs".
func TestPreviousRunGoneShowsServerError(t *testing.T) {
	t.Parallel()
	streamer := &fakeStreamer{err: errors.New(`previous terminated container "app" in pod "api" not found`)}
	m := previousModel(streamer)
	m.previous = true
	m.streamID = 1 // collectRunStream's stream

	msgs := collectRunStream(m)
	if _, ok := msgs[0].(streamErrorMsg); !ok {
		t.Fatalf("msgs = %#v, want streamErrorMsg", msgs)
	}
	m.Update(msgs[0])
	view := ansi.Strip(m.Render())
	if !strings.Contains(view, `previous terminated container "app" in pod "api" not found`) {
		t.Fatalf("error state missing the server's text:\n%s", view)
	}
	if strings.Contains(view, "No logs found") {
		t.Fatalf("a missing previous run rendered as empty logs:\n%s", view)
	}
	// The way back stays offered on the error state.
	if got := keybarHints(m)[verbs.LogCurrentRun.Key]; got != verbs.LogCurrentRun.Label {
		t.Fatalf("keybar %v lacks %q", keybarHints(m), verbs.LogCurrentRun.Label)
	}
}

// 'p' is offered and works only for a container with a previous run, and
// toggles back; in previous mode follow/pause and since give way.
func TestPreviousRunToggle(t *testing.T) {
	t.Parallel()
	m := previousModel(&fakeStreamer{})

	if got := keybarHints(m)["p"]; got != verbs.LogPreviousRun.Label {
		t.Fatalf("keybar %v: want p → %q", keybarHints(m), verbs.LogPreviousRun.Label)
	}
	if cmd := pressCmd(t, &m, "p"); cmd == nil || !m.previous {
		t.Fatalf("p did not switch to the previous run (previous=%v)", m.previous)
	}
	hints := keybarHints(m)
	if hints["p"] != verbs.LogCurrentRun.Label {
		t.Fatalf("keybar %v: want p → %q", hints, verbs.LogCurrentRun.Label)
	}
	for _, gone := range []string{verbs.LogPause.Key, verbs.LogCycleSince.Key} {
		if _, ok := hints[gone]; ok {
			t.Fatalf("keybar %v offers %q on a finished run", hints, gone)
		}
	}
	// 's' changes nothing on a finished run.
	since := m.sinceIdx
	if pressCmd(t, &m, "s"); m.sinceIdx != since {
		t.Fatalf("s cycled the since-window in previous mode")
	}
	if pressCmd(t, &m, "p"); m.previous {
		t.Fatalf("second p did not return to the current run")
	}
}

func TestPreviousRunKeyIgnoredWithoutPreviousInstance(t *testing.T) {
	t.Parallel()
	m := previousModel(&fakeStreamer{})
	m.pod.PreviousRuns = map[string]bool{}

	if _, ok := keybarHints(m)["p"]; ok {
		t.Fatalf("keybar offers p with no previous run: %v", keybarHints(m))
	}
	if cmd := pressCmd(t, &m, "p"); cmd != nil || m.previous {
		t.Fatalf("p acted with no previous run (previous=%v)", m.previous)
	}
}

// tab onto a container that never crashed leaves previous mode rather
// than reading a run that can't exist.
func TestCycleContainerLeavesPreviousModeWithoutPreviousRun(t *testing.T) {
	t.Parallel()
	m := previousModel(&fakeStreamer{})
	m.previous = true
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	if c, _ := m.activeContainer(); c != "sidecar" || m.previous {
		t.Fatalf("after tab: container %q previous=%v, want sidecar and false", c, m.previous)
	}
}

// A restart seen while streaming makes the run before it readable.
func TestRestartBoundaryOffersPreviousRun(t *testing.T) {
	t.Parallel()
	m := previousModel(&fakeStreamer{})
	m.pod.PreviousRuns = map[string]bool{}
	m.appendEntry(LogEntry{Container: "app", Boundary: true, Message: "container restarted · restart 1"})
	if !m.hasPreviousRun() {
		t.Fatal("restart boundary did not mark app as having a previous run")
	}
}

// The toolbar says, first, that the lines are a finished run.
func TestPreviousRunToolbarAndStatus(t *testing.T) {
	t.Parallel()
	m := previousModel(&fakeStreamer{})
	m.previous = true
	m.appendEntry(LogEntry{Container: "app", Message: "panic: boom", Severity: SeverityErr})
	m.Update(streamClosedMsg{streamID: m.streamID})

	view := ansi.Strip(m.Render())
	for _, want := range []string{"previous run  ·  container app", "previous run of app · ended", "1 lines"} {
		if !strings.Contains(view, want) {
			t.Fatalf("view missing %q:\n%s", want, view)
		}
	}
	for _, bad := range []string{"since 15m", "live ·", "following"} {
		if strings.Contains(view, bad) {
			t.Fatalf("previous-run view shows %q:\n%s", bad, view)
		}
	}
}

func TestFromPodPreviousOpensOnPreviousRun(t *testing.T) {
	t.Parallel()
	pod := kube.Pod{
		Namespace: "default", Name: "api",
		ContainerInfos: []kube.ContainerInfo{
			{Name: "api", HasPreviousInstance: true},
			{Name: "sidecar"},
		},
	}
	m := FromPodPrevious(nil, nil, pod, "api", nil)
	if !m.previous || !m.hasPreviousRun() {
		t.Fatalf("previous=%v hasPreviousRun=%v, want both true", m.previous, m.hasPreviousRun())
	}
	if m.pod.PreviousRuns["sidecar"] {
		t.Fatal("sidecar marked as having a previous run")
	}
	if FromPod(nil, nil, pod, "api", nil).previous {
		t.Fatal("FromPod opened in previous mode")
	}
}
