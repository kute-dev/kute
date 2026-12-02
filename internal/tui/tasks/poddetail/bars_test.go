package poddetail

import (
	"strings"
	"testing"

	"github.com/kute-dev/kute/internal/kube"
	"github.com/kute-dev/kute/internal/tui"
)

// A pod with no limits (BestEffort) still has live usage: the bars line must
// show it as the line's number, say there's no limit, and never draw the
// "–" bar MiniBar uses for metrics that haven't loaded.
func TestBarsLineWithoutLimitsShowsUsageAndNoLimit(t *testing.T) {
	m := Model{pod: kube.Pod{CPU: "4m", CPUMilli: 4, MEM: "219Mi", MEMBytes: 219 << 20}}
	got := plain(m.barsLine(tui.Dark()))
	for _, want := range []string{"CPU 4m · no limit", "MEM 219Mi · no limit"} {
		if !strings.Contains(got, want) {
			t.Errorf("bars line %q missing %q", got, want)
		}
	}
	if strings.Contains(got, "–") {
		t.Errorf("bars line %q renders the metrics-unavailable dash for a limitless pod", got)
	}
}

func TestBarsLineWithLimitsDrawsUsedOverLimit(t *testing.T) {
	m := Model{pod: kube.Pod{
		CPU: "4m", CPUMilli: 4, CPULimitMilli: 500,
		MEM: "246Mi", MEMBytes: 246 << 20, MEMLimitBytes: 256 << 20,
	}}
	got := plain(m.barsLine(tui.Dark()))
	for _, want := range []string{"4m / 500m", "246Mi / 256Mi", "▮"} {
		if !strings.Contains(got, want) {
			t.Errorf("bars line %q missing %q", got, want)
		}
	}
	if strings.Contains(got, "no limit") {
		t.Errorf("bars line %q says no limit for a limited pod", got)
	}
}
