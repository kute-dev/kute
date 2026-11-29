package browse

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/kute-dev/kute/internal/config"
	"github.com/kute-dev/kute/internal/kube"
	"github.com/kute-dev/kute/internal/tui"
	"github.com/kute-dev/kute/internal/tui/actions"
)

func deploymentObj(ns, name string) *appsv1.Deployment {
	replicas := int32(1)
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, Generation: 1},
		Spec: appsv1.DeploymentSpec{Replicas: &replicas, Template: corev1.PodTemplateSpec{
			Spec: corev1.PodSpec{Containers: []corev1.Container{{Image: "app:1.0"}}},
		}},
		Status: appsv1.DeploymentStatus{Replicas: 1, ReadyReplicas: 1, UpdatedReplicas: 1, AvailableReplicas: 1, ObservedGeneration: 1},
	}
}

func TestDeploymentColumnsRenderRolloutAndImage(t *testing.T) {
	lister := fakeLister{objs: map[kube.ResourceKind][]runtime.Object{
		kube.KindDeployment: {deploymentObj("default", "api")},
	}}
	session := newSession()
	session.Location.Kind = kube.KindDeployment
	m := New(Config{Session: session, Lister: lister})
	m.SetSize(120, 36)
	m = step(t, m, m.Init()())

	view := plain(m.Render())
	for _, want := range []string{"api", "ROLLOUT", "IMAGE", "stable", "app:1.0"} {
		if !strings.Contains(view, want) {
			t.Fatalf("deployment view missing %q:\n%s", want, view)
		}
	}
}

// TestDeploymentsKeybarPillIsShortForm pins 9a: the keybar pill reads
// "DEPLOY", not the plural "DEPLOYMENTS" the generic
// strings.ToUpper(desc.Display) path would otherwise produce.
func TestDeploymentsKeybarPillIsShortForm(t *testing.T) {
	lister := fakeLister{objs: map[kube.ResourceKind][]runtime.Object{
		kube.KindDeployment: {deploymentObj("default", "api")},
	}}
	session := newSession()
	session.Location.Kind = kube.KindDeployment
	m := New(Config{Session: session, Lister: lister})
	m.SetSize(120, 36)
	m = step(t, m, m.Init()())

	if got := m.Keybar().PillText; got != "DEPLOY" {
		t.Fatalf("Keybar().PillText = %q, want %q", got, "DEPLOY")
	}
}

// TestPlainRKeyDoesNotTouchDeploymentRollout pins RolloutRestart's move off
// bare 'r' (verbs.go's own doc comment on the move): 'r' is retry/re-probe
// vocabulary everywhere else in the app, so a Deployment row must ignore it
// entirely now — only ctrl-r reaches beginRolloutRestart.
func TestPlainRKeyDoesNotTouchDeploymentRollout(t *testing.T) {
	lister := fakeLister{objs: map[kube.ResourceKind][]runtime.Object{
		kube.KindDeployment: {deploymentObj("default", "api")},
	}}
	mut := &fakeMutator{}
	session := newSession()
	session.Location.Kind = kube.KindDeployment
	m := New(Config{Session: session, Lister: lister, Mutator: mut})
	m.SetSize(120, 36)
	m = step(t, m, m.Init()())

	m = step(t, m, tea.KeyPressMsg{Text: "r"})
	if m.actions.Active() {
		t.Fatal("plain 'r' should not open a confirm on a Deployment row")
	}
	if len(mut.restarted) != 0 {
		t.Fatalf("plain 'r' unexpectedly restarted the rollout: %v", mut.restarted)
	}
}

// TestCtrlRShowsConfirmThenRestartsRolloutOnY pins RolloutRestart's new
// TierInline confirm (moved off TierNone's unconfirmed immediate fire):
// ctrl-r shows the will-run line and waits for 'y', mirroring
// TestCtrlDNonProdShowsInlinePromptAndDeletesOnY's shape for delete.
func TestCtrlRShowsConfirmThenRestartsRolloutOnY(t *testing.T) {
	lister := fakeLister{objs: map[kube.ResourceKind][]runtime.Object{
		kube.KindDeployment: {deploymentObj("default", "api")},
	}}
	mut := &fakeMutator{}
	session := newSession()
	session.Location.Kind = kube.KindDeployment
	m := New(Config{Session: session, Lister: lister, Mutator: mut})
	m.SetSize(120, 36)
	m = step(t, m, m.Init()())

	m = step(t, m, tea.KeyPressMsg{Text: "R"})
	if !m.actions.Active() || m.actions.Tier() != actions.TierInline {
		t.Fatalf("expected ctrl+r to open the inline prompt, tier=%v", m.actions.Tier())
	}
	kb := m.Keybar()
	if !strings.Contains(kb.RightNote, "kubectl rollout restart deploy/api -n default") {
		t.Fatalf("expected the will-run line in the confirm, got %q", kb.RightNote)
	}
	if len(mut.restarted) != 0 {
		t.Fatalf("expected no restart before 'y', got %v", mut.restarted)
	}

	m = step(t, m, tea.KeyPressMsg{Text: "y"})
	if len(mut.restarted) != 1 || mut.restarted[0] != "api" {
		t.Fatalf("restarted = %v, want [api]", mut.restarted)
	}
}

// TestCtrlRProdOpensTypeNameModal pins 9a/§419's PROD escalation for
// rollout-restart, mirroring browse_delete_test.go's
// TestCtrlDProdOpensTypeNameModal: a prod-tagged context must upgrade ctrl-r
// from the inline y/N prompt to the type-the-name modal, not fire on a bare
// 'y' and not restart before the deployment's name is typed.
func TestCtrlRProdOpensTypeNameModal(t *testing.T) {
	lister := fakeLister{objs: map[kube.ResourceKind][]runtime.Object{
		kube.KindDeployment: {deploymentObj("default", "api")},
	}}
	mut := &fakeMutator{}
	session := newSession()
	session.Location.Kind = kube.KindDeployment
	session.Config = config.Config{ProdContexts: []string{session.Location.Context}}
	m := New(Config{Session: session, Lister: lister, Mutator: mut})
	m.SetSize(120, 36)
	m = step(t, m, m.Init()())

	m = step(t, m, tea.KeyPressMsg{Text: "R"})
	if !m.actions.Active() || m.actions.Tier() != actions.TierModal {
		t.Fatalf("expected ctrl+r in a prod context to open the type-the-name modal, tier=%v", m.actions.Tier())
	}
	view := plain(m.Render())
	if !strings.Contains(view, "PROD CONTEXT") {
		t.Fatalf("expected the PROD CONTEXT tag in the modal:\n%s", view)
	}

	m = step(t, m, tea.KeyPressMsg{Text: "enter"})
	if len(mut.restarted) != 0 {
		t.Fatalf("expected enter to no-op before the name matches: %v", mut.restarted)
	}
	for _, r := range "api" {
		m = step(t, m, tea.KeyPressMsg{Text: string(r)})
	}
	m = step(t, m, tea.KeyPressMsg{Text: "enter"})
	if len(mut.restarted) != 1 || mut.restarted[0] != "api" {
		t.Fatalf("restarted = %v, want [api]", mut.restarted)
	}
}

// controlledBy marks obj's controller owner reference, the link
// kube.HelmReleasePodKeys follows from a workload to its Pods.
func controlledBy(obj metav1.Object, kind, name string) {
	controller := true
	obj.SetOwnerReferences([]metav1.OwnerReference{{Kind: kind, Name: name, Controller: &controller}})
}

// deploymentPod returns a Pod owned by deployment through a ReplicaSet
// named after it, plus that ReplicaSet.
func deploymentPod(ns, deployment, rsHash, podHash string) (*appsv1.ReplicaSet, *corev1.Pod) {
	rs := &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: deployment + "-" + rsHash}}
	controlledBy(rs, "Deployment", deployment)
	p := pod(ns, rs.Name+"-"+podHash)
	controlledBy(p, "ReplicaSet", rs.Name)
	return rs, p
}

// TestEnterOnWorkloadShowsOnlyOwnedPods pins that ↵ on a workload scopes its
// pods by owner reference, not by name: aim-bp-api's name fuzzy-matches
// aim-bp-integration-api's pods (and a StatefulSet "db" matches "db-backup-0"),
// which the old pre-filled filter listed as the workload's own.
func TestEnterOnWorkloadShowsOnlyOwnedPods(t *testing.T) {
	apiRS, apiPod := deploymentPod("default", "aim-bp-api", "5c4f775bf7", "lmbld")
	intRS, intPod := deploymentPod("default", "aim-bp-integration-api", "6dc86456b8", "dc866")
	dbPod, dbBackupPod := pod("default", "db-0"), pod("default", "db-backup-0")
	controlledBy(dbPod, "StatefulSet", "db")
	controlledBy(dbBackupPod, "StatefulSet", "db-backup")
	agentPod, agentExtraPod := pod("default", "agent-x7k2p"), pod("default", "agent-extra-q9w3r")
	controlledBy(agentPod, "DaemonSet", "agent")
	controlledBy(agentExtraPod, "DaemonSet", "agent-extra")
	pods := []runtime.Object{apiPod, intPod, dbPod, dbBackupPod, agentPod, agentExtraPod}

	for _, tc := range []struct {
		kind  kube.ResourceKind
		owner runtime.Object
		want  string
	}{
		{kube.KindDeployment, deploymentObj("default", "aim-bp-api"), apiPod.Name},
		{kube.KindStatefulSet, statefulSetObj("default", "db", 1, 1), dbPod.Name},
		{kube.KindDaemonSet, daemonSetObj("default", "agent", 1, 1), agentPod.Name},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			lister := fakeLister{objs: map[kube.ResourceKind][]runtime.Object{
				tc.kind:             {tc.owner},
				kube.KindReplicaSet: {apiRS, intRS},
				kube.KindPod:        pods,
			}}
			session := newSession()
			session.Location.Kind = tc.kind
			m := New(Config{Session: session, Lister: lister})
			m.SetSize(120, 36)
			m = step(t, m, m.Init()())

			m = step(t, m, tea.KeyPressMsg{Code: tea.KeyEnter, Text: "enter"})
			if m.kind != kube.KindPod {
				t.Fatalf("expected kind switched to Pod, got %s", m.kind)
			}
			if got := m.filterInput.Value(); got != "" {
				t.Fatalf("owner scope leaked into the user filter: %q", got)
			}
			if got := displayRowNames(m); !equalStrings(got, []string{tc.want}) {
				t.Fatalf("pods = %v, want [%s]", got, tc.want)
			}
		})
	}
}

// TestEnterOnScaledDownDeploymentSaysItOwnsNoPods pins that the
// owner-scoped Pods view's empty state answers for the owner: "no pods in
// default" would be false for a namespace whose other workloads have pods.
func TestEnterOnScaledDownDeploymentSaysItOwnsNoPods(t *testing.T) {
	_, otherPod := deploymentPod("default", "worker", "6dc86456b8", "dc866")
	lister := fakeLister{objs: map[kube.ResourceKind][]runtime.Object{
		kube.KindDeployment: {deploymentObjReplicas("default", "api", 0)},
		kube.KindPod:        {otherPod},
	}}
	session := newSession()
	session.Location.Kind = kube.KindDeployment
	m := New(Config{Session: session, Lister: lister})
	m.SetSize(120, 36)
	m = step(t, m, m.Init()())

	m = step(t, m, tea.KeyPressMsg{Code: tea.KeyEnter, Text: "enter"})
	view := plain(m.Render())
	if !strings.Contains(view, "no pods owned by api") {
		t.Fatalf("expected an owner-scoped empty state:\n%s", view)
	}
	if strings.Contains(view, "no pods in default") {
		t.Fatalf("empty state claims the whole namespace has no pods:\n%s", view)
	}
}

func TestEscFromDeploymentPodsReturnsToDeploymentAndSelectsRow(t *testing.T) {
	lister := fakeLister{objs: map[kube.ResourceKind][]runtime.Object{
		kube.KindDeployment: {
			deploymentObj("default", "api"),
			deploymentObj("default", "worker"),
		},
		kube.KindPod: {
			pod("default", "api-abc123"),
			pod("default", "worker-0"),
		},
	}}
	session := newSession()
	session.Location.Kind = kube.KindDeployment
	m := New(Config{Session: session, Lister: lister})
	m.SetSize(120, 36)
	m = step(t, m, m.Init()())
	// Select the second row ("worker") so esc-back is proven to restore the
	// specific origin row, not just any Deployments row.
	m.moveSelection(1)
	row, ok := m.selectedRow()
	if !ok || row.Name != "worker" {
		t.Fatalf("expected worker selected before opening its pods, got %+v (ok=%v)", row, ok)
	}

	m = step(t, m, tea.KeyPressMsg{Code: tea.KeyEnter, Text: "enter"})
	if m.kind != kube.KindPod || m.originName != "worker" {
		t.Fatalf("expected Pods filtered by worker, got kind=%s originName=%q", m.kind, m.originName)
	}

	m = step(t, m, tea.KeyPressMsg{Text: "esc"})
	if m.kind != kube.KindDeployment {
		t.Fatalf("expected esc to switch back to Deployments, got %s", m.kind)
	}
	if m.originName != "" {
		t.Fatalf("expected originName cleared after esc-back, got %q", m.originName)
	}
	selected, ok := m.selectedRow()
	if !ok || selected.Name != "worker" {
		t.Fatalf("expected worker re-selected on Deployments, got %+v (ok=%v)", selected, ok)
	}
}

func TestDeploymentOriginClearsOnUnrelatedNavigation(t *testing.T) {
	lister := fakeLister{objs: map[kube.ResourceKind][]runtime.Object{
		kube.KindDeployment: {deploymentObj("default", "api")},
		kube.KindPod: {
			pod("default", "api-abc123"),
			pod("staging", "api-xyz789"),
		},
		kube.KindNamespace: {namespace("default"), namespace("staging")},
	}}

	newAtDeploymentPods := func(t *testing.T) Model {
		t.Helper()
		session := newSession()
		session.Location.Kind = kube.KindDeployment
		m := New(Config{Session: session, Lister: lister})
		m.SetSize(120, 36)
		m = step(t, m, m.Init()())
		m = step(t, m, tea.KeyPressMsg{Code: tea.KeyEnter, Text: "enter"})
		if m.originName != "api" {
			t.Fatalf("setup: expected originName set, got %q", m.originName)
		}
		return m
	}

	t.Run("switchKind", func(t *testing.T) {
		m := newAtDeploymentPods(t)
		m = step(t, m, tui.GotoKindMsg{Kind: kube.KindNamespace})
		if m.originName != "" {
			t.Fatalf("expected originName cleared after switching kind, got %q", m.originName)
		}
	})

	t.Run("switchNamespace", func(t *testing.T) {
		m := newAtDeploymentPods(t)
		m = step(t, m, tui.SwitchNamespaceMsg{Namespace: "staging"})
		if m.originName != "" {
			t.Fatalf("expected originName cleared after switching namespace, got %q", m.originName)
		}
	})

	t.Run("freshGoToResource", func(t *testing.T) {
		m := newAtDeploymentPods(t)
		m = step(t, m, tui.GotoResourceMsg{Kind: kube.KindPod, Name: "api-abc123"})
		if m.originName != "" {
			t.Fatalf("expected originName cleared after a fresh goto, got %q", m.originName)
		}
	})

	t.Run("filterCleared", func(t *testing.T) {
		m := newAtDeploymentPods(t)
		m.filterActive = true
		m.filterInput.Focus()
		m = step(t, m, tea.KeyPressMsg{Text: "esc"})
		if m.originName != "" {
			t.Fatalf("expected originName cleared after clearing the filter, got %q", m.originName)
		}
	})

	t.Run("filterEdited", func(t *testing.T) {
		m := newAtDeploymentPods(t)
		m.filterActive = true
		m.filterInput.Focus()
		m = step(t, m, tea.KeyPressMsg{Text: "x"})
		if m.originName != "" {
			t.Fatalf("expected originName cleared after editing the filter, got %q", m.originName)
		}
	})
}

func TestBreadcrumbShowsOriginDeploymentName(t *testing.T) {
	lister := fakeLister{objs: map[kube.ResourceKind][]runtime.Object{
		kube.KindDeployment: {deploymentObj("default", "api")},
		kube.KindPod:        {pod("default", "api-abc123")},
	}}
	session := newSession()
	session.Location.Kind = kube.KindDeployment
	m := New(Config{Session: session, Lister: lister})
	m.SetSize(120, 36)
	m = step(t, m, m.Init()())

	header := m.Header()
	before := crumbText(header)
	if strings.Contains(before, "api › g Pods") {
		t.Fatalf("expected no deployment name in breadcrumb before opening pods:\n%s", before)
	}

	m = step(t, m, tea.KeyPressMsg{Code: tea.KeyEnter, Text: "enter"})
	after := crumbText(m.Header())
	if !strings.Contains(after, "api › g Pods") {
		t.Fatalf("expected breadcrumb to include %q, got:\n%s", "api › g Pods", after)
	}
}

func crumbText(h tui.HeaderState) string {
	var b strings.Builder
	for _, c := range h.Crumbs {
		b.WriteString(c.Text)
	}
	return b.String()
}

func TestEKeyOpensNamespaceScopedEvents(t *testing.T) {
	lister := fakeLister{objs: map[kube.ResourceKind][]runtime.Object{
		kube.KindPod: {pod("default", "api-1")},
	}}
	var openedNamespace string
	session := newSession()
	m := New(Config{
		Session: session, Lister: lister,
		OpenEvents: func(namespace string, w, h int) (tea.Model, tea.Cmd) {
			openedNamespace = namespace
			return stubTask{}, nil
		},
	})
	m.SetSize(120, 36)
	m = step(t, m, m.Init()())

	updated, _ := m.Update(tea.KeyPressMsg{Text: "e"})
	if openedNamespace != "default" {
		t.Fatalf("expected events opened for namespace default, got %q", openedNamespace)
	}
	if _, ok := updated.(stubTask); !ok {
		t.Fatalf("expected Update to return the pushed stub task, got %T", updated)
	}
}

// TestTKeyOpensObjectScopedTimelineOnDeploymentRow covers 16b's newly-added
// direct entry point from browse: pressing 't' with the cursor on a
// Deployment row must push 16b object-scoped to that Deployment (the
// mockup's own "t on a selected deployment" caption, docs/design
// README.md §16b) rather than 16a namespace-scoped.
func TestTKeyOpensObjectScopedTimelineOnDeploymentRow(t *testing.T) {
	lister := fakeLister{objs: map[kube.ResourceKind][]runtime.Object{
		kube.KindDeployment: {deploymentObj("default", "api")},
	}}
	var gotKind kube.ResourceKind
	var gotNamespace, gotName string
	session := newSession()
	session.Location.Kind = kube.KindDeployment
	m := New(Config{
		Session: session, Lister: lister,
		OpenTimeline: func(namespace string, w, h int) (tea.Model, tea.Cmd) {
			t.Fatal("expected the object-scoped opener, not the namespace-scoped one")
			return nil, nil
		},
		OpenObjectTimeline: func(kind kube.ResourceKind, namespace, name string, w, h int) (tea.Model, tea.Cmd) {
			gotKind, gotNamespace, gotName = kind, namespace, name
			return stubTask{}, nil
		},
	})
	m.SetSize(120, 36)
	m = step(t, m, m.Init()())

	updated, _ := m.Update(tea.KeyPressMsg{Text: "t"})
	if gotKind != kube.KindDeployment || gotNamespace != "default" || gotName != "api" {
		t.Fatalf("expected object-scoped timeline for Deployment/default/api, got kind=%q namespace=%q name=%q", gotKind, gotNamespace, gotName)
	}
	if _, ok := updated.(stubTask); !ok {
		t.Fatalf("expected Update to return the pushed stub task, got %T", updated)
	}
}

// TestTKeyOpensNamespaceScopedTimelineOnOtherKinds covers the fallback:
// browse's 't' stays 16a namespace-scoped for kinds tasks/timeline's own
// load.go has no object-scope concept for (docs/design README.md §16a) —
// Service here, mirroring the existing namespace-scoped 'e' behavior.
func TestTKeyOpensNamespaceScopedTimelineOnOtherKinds(t *testing.T) {
	lister := fakeLister{objs: map[kube.ResourceKind][]runtime.Object{
		kube.KindService: {},
	}}
	var openedNamespace string
	session := newSession()
	session.Location.Kind = kube.KindService
	m := New(Config{
		Session: session, Lister: lister,
		OpenTimeline: func(namespace string, w, h int) (tea.Model, tea.Cmd) {
			openedNamespace = namespace
			return stubTask{}, nil
		},
		OpenObjectTimeline: func(kind kube.ResourceKind, namespace, name string, w, h int) (tea.Model, tea.Cmd) {
			t.Fatal("expected the namespace-scoped opener for a Service row, not object-scoped")
			return nil, nil
		},
	})
	m.SetSize(120, 36)
	m = step(t, m, m.Init()())

	updated, _ := m.Update(tea.KeyPressMsg{Text: "t"})
	if openedNamespace != "default" {
		t.Fatalf("expected namespace-scoped timeline for default, got %q", openedNamespace)
	}
	if _, ok := updated.(stubTask); !ok {
		t.Fatalf("expected Update to return the pushed stub task, got %T", updated)
	}
}

// TestGotoKindMsgEventPushesEventsTask covers the goto palette's Events
// entry (kind alias "e", internal/tui/goto.go's gotoAliases): unlike
// KindWhoCan/KindOverview, Event has a real resources.Descriptor and could
// list as a stock browse table, but 9b (tasks/events) is the curated
// experience for it, so GotoKindMsg{Kind: KindEvent} must redirect there
// the same way the 'e' key already does (TestEKeyOpensNamespaceScopedEvents
// above), not fall through to switchKind.
func TestGotoKindMsgEventPushesEventsTask(t *testing.T) {
	lister := fakeLister{objs: map[kube.ResourceKind][]runtime.Object{
		kube.KindPod: {pod("default", "api-1")},
	}}
	var openedNamespace string
	session := newSession()
	m := New(Config{
		Session: session, Lister: lister,
		OpenEvents: func(namespace string, w, h int) (tea.Model, tea.Cmd) {
			openedNamespace = namespace
			return stubTask{}, nil
		},
	})
	m.SetSize(120, 36)
	m = step(t, m, m.Init()())

	updated, _ := m.Update(tui.GotoKindMsg{Kind: kube.KindEvent})
	if openedNamespace != "default" {
		t.Fatalf("expected events opened for namespace default, got %q", openedNamespace)
	}
	if _, ok := updated.(stubTask); !ok {
		t.Fatalf("expected GotoKindMsg{KindEvent} to push tasks/events, got %T", updated)
	}
}

// TestEKeyOpensEventsFromEmptyState is a live-cluster regression: a
// namespace can easily have events tied to some other kind (10c's own hint
// line says as much — "g other kinds — this namespace has N pods...") even
// when the browsed kind has zero rows here. 'e' is namespace-scoped and
// needs no selected row, so it must work from TaskStateEmpty exactly like
// it does from TaskStateReady — before this fix, openSelectedEvents gated
// on TaskStateReady only, silently eating the keypress (and the equivalent
// goto-palette jump to Events, which redirects through the same gate) from
// an empty-state screen.
func TestEKeyOpensEventsFromEmptyState(t *testing.T) {
	lister := fakeLister{objs: map[kube.ResourceKind][]runtime.Object{}}
	var openedNamespace string
	session := newSession()
	m := New(Config{
		Session: session, Lister: lister,
		OpenEvents: func(namespace string, w, h int) (tea.Model, tea.Cmd) {
			openedNamespace = namespace
			return stubTask{}, nil
		},
	})
	m.SetSize(120, 36)
	m = step(t, m, m.Init()())
	if m.state != tui.TaskStateEmpty {
		t.Fatalf("state = %s, want empty (no pods seeded)", m.state)
	}

	updated, _ := m.Update(tea.KeyPressMsg{Text: "e"})

	if openedNamespace != "default" {
		t.Fatalf("expected events opened for namespace default from an empty-state screen, got %q", openedNamespace)
	}
	if _, ok := updated.(stubTask); !ok {
		t.Fatalf("expected 'e' from TaskStateEmpty to push tasks/events, got %T", updated)
	}
}

// TestNewFallsBackToPodWhenRestoredKindIsEvent is a restart-persistence
// regression: every live path to Events (the 'e' key, the goto palette)
// redirects to tasks/events (9b) rather than ever calling
// switchKind(KindEvent), so browse's own stock Events table should be
// unreachable — but the root shell's GotoKindMsg handler sets
// Session.Location.Kind = KindEvent before forwarding that redirect, and 9b
// never corrects it back while active. If the user quits from 9b,
// PerContext persists "Event" verbatim, and the next launch's
// buildBrowseTask built browse directly against it — rendering the
// never-meant-to-be-seen stock list (KindEvent has a real Descriptor,
// unlike KindWhoCan/KindOverview, so it slipped past the existing
// unknown-kind fallback) instead of bouncing back to 9b. New must reset to
// Pod, and correct Location.Kind too so quitting again doesn't just
// re-persist "Event".
func TestNewFallsBackToPodWhenRestoredKindIsEvent(t *testing.T) {
	lister := fakeLister{objs: map[kube.ResourceKind][]runtime.Object{
		kube.KindPod: {pod("default", "api-1")},
	}}
	session := newSession()
	session.Location.Kind = kube.KindEvent

	m := New(Config{Session: session, Lister: lister})
	m.SetSize(120, 36)
	m = step(t, m, m.Init()())

	if m.kind != kube.KindPod {
		t.Fatalf("kind = %s, want Pod fallback instead of rendering the stock Events table", m.kind)
	}
	if session.Location.Kind != kube.KindPod {
		t.Fatalf("Session.Location.Kind = %s, want corrected to Pod (else quitting again re-persists Event)", session.Location.Kind)
	}
	view := plain(m.Render())
	if !strings.Contains(view, "Pods") {
		t.Fatalf("expected the Pods breadcrumb, got:\n%s", view)
	}
}

// Session.Location is the authoritative answer to "where is the user", and
// a first launch has nothing persisted to restore. New has to mirror the
// kind it resolved for itself, or Location says "(none)" while the screen
// shows Pods — which is what the crash report used to record.
func TestNewMirrorsTheDefaultKindIntoLocation(t *testing.T) {
	lister := fakeLister{objs: map[kube.ResourceKind][]runtime.Object{
		kube.KindPod: {pod("default", "api-1")},
	}}
	session := newSession()
	session.Location.Kind = ""

	m := New(Config{Session: session, Lister: lister})
	m.SetSize(120, 36)

	if session.Location.Kind != kube.KindPod {
		t.Fatalf("Session.Location.Kind = %q, want Pod — the kind browse actually rendered", session.Location.Kind)
	}
}
