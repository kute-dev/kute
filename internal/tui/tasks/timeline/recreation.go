package timeline

import (
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/kute-dev/kute/internal/kube"
	"github.com/kute-dev/kute/internal/tui"
	"github.com/kute-dev/kute/internal/tui/components"
)

// recreationHorizon is how far back a recreation stays in the band when the
// feed's own window is shorter: "why are these pods an hour old?" is asked
// about the last day, and the default 30m window would otherwise hide the
// very recreation the user opened the timeline to explain. An "all time"
// window (0) or one longer than this shows every recreation.
const recreationHorizon = 24 * time.Hour

// maxRecreationOwners / maxRecreationNodes cap the band so a namespace-wide
// node replacement — every owner recreated at once — can't push the feed
// off the screen.
const (
	maxRecreationOwners = 3
	maxRecreationNodes  = 2
)

// shownRecreations picks the recreations worth a line, newest first, plus
// how many more qualified past the cap. Only those that add information
// are shown: a Deployment's pods younger than its current revision (a
// rollout already explains — and the feed/rail already show — the rest),
// or any owner's pods created next to a node transition. A StatefulSet pod
// with no node match says nothing the pod list's AGE doesn't.
func (m Model) shownRecreations() (shown []kube.Recreation, more int) {
	for _, r := range m.recreations {
		if r.Pods == 0 || r.Rollout {
			continue
		}
		if !r.RevisionKnown && len(r.Nodes) == 0 {
			continue
		}
		if m.window > 0 && m.window <= recreationHorizon && m.fetchedAt.Sub(r.Newest) > recreationHorizon {
			continue
		}
		if len(shown) == maxRecreationOwners {
			more++
			continue
		}
		shown = append(shown, r)
	}
	return shown, more
}

// recreationBand renders §16a/§16b's "why recreated" verdict under the
// summary strip — one line per owner, then the node transitions that line
// up with them. It reports co-occurrence, never a cause it can't see:
//
//	↺ deployment/api · 2 pods recreated 1h ago · no rollout (rev 7 since 12d)
//	   node aks-…vmss000000 registered 1h02m ago · Ready 1h01m ago
func (m Model) recreationBand(theme tui.Theme, width int) []string {
	shown, more := m.shownRecreations()
	if len(shown) == 0 {
		return nil
	}
	glyph := lipgloss.NewStyle().Foreground(theme.Warn)
	text := lipgloss.NewStyle().Foreground(theme.TextSecondary)
	dim := lipgloss.NewStyle().Foreground(theme.TextDim)
	name := lipgloss.NewStyle().Foreground(theme.TextPrimary)

	var lines []string
	var nodes []kube.RecreationNode
	seen := map[string]bool{}
	for _, r := range shown {
		head := ""
		if !m.objectScoped() || m.objectKind == kube.KindNode {
			kind, owner, _ := strings.Cut(r.Owner, "/")
			head = strings.ToLower(kind) + "/" + owner + " · "
		}
		head += recreatedCount(r) + " recreated " + clockAge(m.fetchedAt.Sub(r.Newest)) + " ago"
		line := glyph.Render(tui.GlyphRestarts) + " " + text.Render(head)
		if clause := recreationClause(m.fetchedAt, r); clause != "" {
			line += dim.Render(" · " + clause)
		}
		lines = append(lines, fillLine(components.Truncate(line, width), width, false, theme))
		for _, n := range r.Nodes {
			if !seen[n.Name] {
				seen[n.Name] = true
				nodes = append(nodes, n)
			}
		}
	}
	if more > 0 {
		lines = append(lines, fillLine(dim.Render(fmt.Sprintf("  + %d more recreated", more)), width, false, theme))
	}
	for i, n := range nodes {
		if i == maxRecreationNodes {
			lines = append(lines, fillLine(dim.Render(fmt.Sprintf("   + %d more nodes", len(nodes)-i)), width, false, theme))
			break
		}
		var facts []string
		if !n.Registered.IsZero() {
			facts = append(facts, "registered "+clockAge(m.fetchedAt.Sub(n.Registered))+" ago")
		}
		if !n.ReadySince.IsZero() {
			facts = append(facts, "Ready "+clockAge(m.fetchedAt.Sub(n.ReadySince))+" ago")
		}
		line := dim.Render("   node ") + name.Render(n.Name) + dim.Render(" "+strings.Join(facts, " · "))
		lines = append(lines, fillLine(components.Truncate(line, width), width, false, theme))
	}
	return lines
}

// recreatedCount is "2 pods" when every current pod was recreated, else
// "1 of 3 pods".
func recreatedCount(r kube.Recreation) string {
	if r.Pods < r.Total {
		return fmt.Sprintf("%d of %d %s", r.Pods, r.Total, pluralize(r.Total, "pod"))
	}
	return fmt.Sprintf("%d %s", r.Pods, pluralize(r.Pods, "pod"))
}

// recreationClause says what the cluster still holds about the cause: the
// revision the pods run under (and that it didn't roll out with them), or
// — when neither a rollout nor a node transition lines up and the Node
// cache was readable — that the cause is no longer retained. An unreadable
// Node cache leaves the clause unsaid rather than claiming nothing happened.
func recreationClause(now time.Time, r kube.Recreation) string {
	var parts []string
	switch {
	case r.RevisionReused:
		parts = append(parts, fmt.Sprintf("rev %d was reused by a rollback, which can't be ruled out", r.Revision))
	case r.RevisionKnown && r.Revision > 0:
		parts = append(parts, fmt.Sprintf("no rollout (rev %d since %s)", r.Revision, shortAge(now.Sub(r.RevisionSince))))
	case r.RevisionKnown:
		parts = append(parts, fmt.Sprintf("no rollout (current ReplicaSet since %s)", shortAge(now.Sub(r.RevisionSince))))
	}
	if !r.Explained() && r.NodesKnown {
		parts = append(parts, "cause not retained (events expire after 1h)")
	}
	return strings.Join(parts, " · ")
}

// railRecreation is the rail Deployment's recreation, when its pods are
// younger than its current revision — what keeps the current card from
// reading "stable 12d" over pods an hour old.
func (m Model) railRecreation() (kube.Recreation, bool) {
	for _, r := range m.recreations {
		if r.Owner == "Deployment/"+m.railDeployment && r.Pods > 0 && !r.Rollout {
			return r, true
		}
	}
	return kube.Recreation{}, false
}

// clockAge is shortAge with minutes kept under a day ("1h02m"), so a pod
// recreated at 1h00m and a node registered at 1h02m don't both read "1h".
func clockAge(d time.Duration) string {
	if d >= time.Hour && d < 24*time.Hour {
		return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
	}
	return shortAge(d)
}
