package poddetail

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/kute-dev/kute/internal/tui"
	"github.com/kute-dev/kute/internal/tui/components"
)

// CrashLogReader reads the tail of a terminated container run's log — the
// crashed run behind 5a's last-termination banner. previous selects the
// container's previous run (it has restarted since) over its current,
// already-terminated one. Satisfied by *kube.Cluster and *fake.Cluster.
type CrashLogReader interface {
	TerminatedLogTail(ctx context.Context, namespace, pod, container string, previous bool) ([]string, error)
}

// crashLogKey identifies one terminated run. The tail is fetched once per
// key — on open, and again only when the pod's LastTermination names a
// different run (a new crash, a sibling move) — never per watch event.
type crashLogKey struct {
	namespace, pod, container string
	finishedAt                time.Time
	previous                  bool
}

// crashLogsMsg carries one TerminatedLogTail read for key; a reply whose
// key is no longer m.crashKey is dropped.
type crashLogsMsg struct {
	key   crashLogKey
	lines []string
	err   error
}

// crashLogMaxLines is how many lines of the crashed run the banner shows.
const crashLogMaxLines = 5

// wantCrashKey is the run whose tail the banner should show for the loaded
// pod, and whether there is one worth reading at all: a termination with a
// container ID (the kubelet holds a run to read) and a reader to ask.
func (m Model) wantCrashKey() (crashLogKey, bool) {
	lt := m.pod.LastTermination
	if m.crashLogs == nil || !m.found || m.gone || lt == nil || !lt.LogsReadable {
		return crashLogKey{}, false
	}
	return crashLogKey{
		namespace:  m.pod.Namespace,
		pod:        m.pod.Name,
		container:  lt.Container,
		finishedAt: lt.FinishedAt,
		previous:   !lt.Current,
	}, true
}

// syncCrashLogs starts the tail read when the loaded pod's terminated run
// differs from the one already read (or being read). Offline, it leaves the
// key unset so the reconnect's reload reads it.
func (m *Model) syncCrashLogs() tea.Cmd {
	key, ok := m.wantCrashKey()
	if !ok {
		m.crashKey, m.crashLoaded, m.crashLines, m.crashErr = crashLogKey{}, false, nil, nil
		return nil
	}
	if key == m.crashKey || m.conn.Offline() {
		return nil
	}
	m.crashKey, m.crashLoaded, m.crashLines, m.crashErr = key, false, nil, nil
	reader := m.crashLogs
	timeout := m.timeout
	parent := m.session.ClusterContext()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, timeout)
		defer cancel()
		lines, err := reader.TerminatedLogTail(ctx, key.namespace, key.pod, key.container, key.previous)
		return crashLogsMsg{key: key, lines: lines, err: err}
	}
}

func (m *Model) applyCrashLogs(msg crashLogsMsg) {
	if msg.key != m.crashKey {
		return
	}
	m.crashLoaded, m.crashLines, m.crashErr = true, msg.lines, msg.err
}

var (
	// reCrashSeverity matches the warning/error vocabulary 5b's severity
	// parser reads (podlogs/parse.go — a task package, so not importable),
	// JSON and level= forms included, plus crash words those don't cover.
	reCrashSeverity = regexp.MustCompile(`(?i)("level"\s*:\s*"(error|err|fatal|panic|warn|warning|crit|critical)")|(\blevel=(error|err|fatal|panic|warn|warning|crit|critical)\b)`)
	reCrashToken    = regexp.MustCompile(`\b(ERROR|ERR|FATAL|PANIC|CRIT|CRITICAL|WARN|WARNING|WRN|fail|Fatal|Error|Warning)\b|panic:|Exception\b|Traceback|[Ss]egmentation fault|core dumped|SIGSEGV|SIGABRT|fatal error:`)
	// reLevelPrefix is a level word leading the line with a colon — .NET's
	// console logger ("warn:", "fail:", "crit:") and the many loggers that
	// copy it.
	reLevelPrefix = regexp.MustCompile(`(?i)^\s*(warn|warning|fail|crit|error|fatal|panic):`)
	// reStackFrame is a stack trace's continuation line — Go, JVM/.NET,
	// Python, Node — which carries the crash's location.
	reStackFrame = regexp.MustCompile(`^(\s+at\s|\s+File\s"|\t/|goroutine \d+ \[|\s+---\s)`)
)

// crashLineNotable reports whether a log line looks like part of the crash:
// a warning/error-level line or a stack-trace line.
func crashLineNotable(line string) bool {
	return reCrashSeverity.MatchString(line) || reLevelPrefix.MatchString(line) ||
		reCrashToken.MatchString(line) || reStackFrame.MatchString(line)
}

// pickCrashLines chooses what the banner shows from a crashed run's tail:
// the last crashLogMaxLines notable lines, else the plain last lines. Lines
// the termination message already shows (a FallbackToLogsOnError message is
// the same log) are skipped, and so are blank ones.
func pickCrashLines(lines []string, message string) []string {
	shown := map[string]bool{}
	for _, l := range strings.Split(message, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			shown[l] = true
		}
	}
	var candidates []string
	for _, l := range lines {
		if t := strings.TrimSpace(l); t != "" && !shown[t] {
			candidates = append(candidates, l)
		}
	}
	var notable []string
	for _, l := range candidates {
		if crashLineNotable(l) {
			notable = append(notable, l)
		}
	}
	if len(notable) == 0 {
		notable = candidates
	}
	if len(notable) > crashLogMaxLines {
		notable = notable[len(notable)-crashLogMaxLines:]
	}
	return notable
}

// crashLogLines renders the crashed run's tail inside the termination
// banner, under the termination message: a heading and up to
// crashLogMaxLines lines, each truncated to the banner's text width. Nothing
// while the read is in flight (the banner already answers "why" without it)
// and nothing when the run logged nothing new; a failed read is one line
// saying so — the kubelet keeps only one previous run, so "not found" is a
// normal answer for a container that has restarted past it.
func (m Model) crashLogLines(theme tui.Theme, width int) []string {
	if !m.crashLoaded {
		return nil
	}
	if key, ok := m.wantCrashKey(); !ok || key != m.crashKey {
		return nil
	}
	headStyle := lipgloss.NewStyle().Foreground(theme.BadMuted).Background(theme.ErrBannerBg).Bold(true)
	lineStyle := lipgloss.NewStyle().Foreground(theme.BadMuted).Background(theme.ErrBannerBg)
	textWidth := max(width-5, 10)
	if m.crashErr != nil {
		note := "crashed run logs unavailable · " + m.crashErr.Error()
		return []string{lineStyle.Render(components.Truncate(note, max(width-3, 10)))}
	}
	picked := pickCrashLines(m.crashLines, m.pod.LastTermination.Message)
	if len(picked) == 0 {
		return nil
	}
	out := []string{headStyle.Render("crashed run · last " + plural(len(picked), "line"))}
	for _, l := range picked {
		l = strings.ReplaceAll(l, "\t", "    ")
		out = append(out, lineStyle.Render("  "+components.Truncate(l, textWidth)))
	}
	return out
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return fmt.Sprintf("%d %ss", n, word)
}
