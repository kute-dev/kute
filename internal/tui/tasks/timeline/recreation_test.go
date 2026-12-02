package timeline

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/kute-dev/kute/internal/kube"
	"github.com/kute-dev/kute/internal/kube/fake"
)

func ctlRef(kind, name string) []metav1.OwnerReference {
	t := true
	return []metav1.OwnerReference{{Kind: kind, Name: name, Controller: &t}}
}

func recreatedPod(name string, owner []metav1.OwnerReference, node string, ago time.Duration) *corev1.Pod {
	pod := testPod(name, node, 0)
	pod.CreationTimestamp = metav1.NewTime(time.Now().Add(-ago))
	pod.OwnerReferences = owner
	return pod
}

func recreationRS(name, dep, rev string, ago time.Duration) *appsv1.ReplicaSet {
	return &appsv1.ReplicaSet{
		ObjectMeta: metav1.ObjectMeta{
			Name: name, Namespace: "default",
			CreationTimestamp: metav1.NewTime(time.Now().Add(-ago)),
			Annotations:       map[string]string{"deployment.kubernetes.io/revision": rev},
			OwnerReferences:   ctlRef("Deployment", dep),
		},
		Spec: appsv1.ReplicaSetSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{
			Containers: []corev1.Container{{Image: "registry/api:2.1.14"}},
		}}},
	}
}

func recreationNode(name string, registeredAgo, readyAgo time.Duration) *corev1.Node {
	return &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: name, CreationTimestamp: metav1.NewTime(time.Now().Add(-registeredAgo))},
		Status: corev1.NodeStatus{Conditions: []corev1.NodeCondition{{
			Type: corev1.NodeReady, Status: corev1.ConditionTrue, LastTransitionTime: metav1.NewTime(time.Now().Add(-readyAgo)),
		}}},
	}
}

// nodeDeniedLister is fakeLister whose Node read fails the way a
// namespace-scoped user's does.
type nodeDeniedLister struct{ fakeLister }

func (l nodeDeniedLister) ListRaw(ctx context.Context, kind kube.ResourceKind, ns string) ([]runtime.Object, error) {
	if kind == kube.KindNode {
		return nil, errors.New(`nodes is forbidden: User "dev" cannot list resource "nodes"`)
	}
	return l.fakeLister.ListRaw(ctx, kind, ns)
}

func days(n int) time.Duration { return time.Duration(n) * 24 * time.Hour }

// The user's AKS case: every pod an hour old with 0 restarts, a 12-day-old
// revision, one node that registered with them. The band says there was no
// rollout and names the node transition, once, under both owners.
func TestRecreationBandNamesNoRolloutAndTheNode(t *testing.T) {
	lister := fakeLister{objs: map[kube.ResourceKind][]runtime.Object{
		kube.KindReplicaSet: {recreationRS("api-588ff58ff5", "api", "7", days(12))},
		kube.KindPod: {
			recreatedPod("api-588ff58ff5-a", ctlRef("ReplicaSet", "api-588ff58ff5"), "aks-node-0", time.Hour+30*time.Second),
			recreatedPod("api-588ff58ff5-b", ctlRef("ReplicaSet", "api-588ff58ff5"), "aks-node-0", time.Hour+20*time.Second),
			recreatedPod("pg-0", ctlRef("StatefulSet", "pg"), "aks-node-0", time.Hour),
		},
		kube.KindNode: {recreationNode("aks-node-0", time.Hour+2*time.Minute+30*time.Second, time.Hour+time.Minute+30*time.Second)},
	}}
	m := New(Config{Session: newSession(), Events: fakeEvents{}, Lister: lister, Namespace: "default"})
	m.SetSize(120, 36)
	m = step(t, m, m.Init()())

	view := plain(m.Render())
	for _, want := range []string{
		"↺ deployment/api · 2 pods recreated 1h00m ago · no rollout (rev 7 since 12d)",
		"↺ statefulset/pg · 1 pod recreated 1h00m ago",
		"node aks-node-0 registered 1h02m ago · Ready 1h01m ago",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("band missing %q:\n%s", want, view)
		}
	}
	if n := strings.Count(view, "node aks-node-0"); n != 1 {
		t.Errorf("node line rendered %d times, want once:\n%s", n, view)
	}
	if strings.Contains(view, "cause not retained") {
		t.Errorf("a node transition next to the pods must not read as unknown cause:\n%s", view)
	}
}

// Nothing the cluster holds lines up: say so, rather than inventing a cause.
func TestRecreationBandSaysCauseNotRetained(t *testing.T) {
	lister := fakeLister{objs: map[kube.ResourceKind][]runtime.Object{
		kube.KindReplicaSet: {recreationRS("api-588ff58ff5", "api", "7", days(12))},
		kube.KindPod:        {recreatedPod("api-588ff58ff5-a", ctlRef("ReplicaSet", "api-588ff58ff5"), "aks-node-0", time.Hour)},
		kube.KindNode:       {recreationNode("aks-node-0", days(30), days(30))},
	}}
	m := New(Config{Session: newSession(), Events: fakeEvents{}, Lister: lister, Namespace: "default"})
	m.SetSize(160, 36)
	m = step(t, m, m.Init()())

	view := plain(m.Render())
	if !strings.Contains(view, "no rollout (rev 7 since 12d) · cause not retained (events expire after 1h)") {
		t.Fatalf("want the unexplained verdict:\n%s", view)
	}
}

// A user who can't list Nodes gets no node claim either way — not even
// "cause not retained", which would read the denied cache's silence as fact.
func TestRecreationBandWithoutNodeAccessClaimsNothingAboutNodes(t *testing.T) {
	lister := nodeDeniedLister{fakeLister{objs: map[kube.ResourceKind][]runtime.Object{
		kube.KindReplicaSet: {recreationRS("api-588ff58ff5", "api", "7", days(12))},
		kube.KindPod:        {recreatedPod("api-588ff58ff5-a", ctlRef("ReplicaSet", "api-588ff58ff5"), "aks-node-0", time.Hour)},
	}}}
	m := New(Config{Session: newSession(), Events: fakeEvents{}, Lister: lister, Namespace: "default"})
	m.SetSize(160, 36)
	m = step(t, m, m.Init()())

	view := plain(m.Render())
	if !strings.Contains(view, "1 pod recreated 1h00m ago · no rollout (rev 7 since 12d)") {
		t.Fatalf("want the rollout half of the verdict:\n%s", view)
	}
	for _, bad := range []string{"cause not retained", "node aks-node-0"} {
		if strings.Contains(view, bad) {
			t.Errorf("band claims %q without Node access:\n%s", bad, view)
		}
	}
}

// A rollout already explains pods created with their ReplicaSet — the feed
// and rail show it; the band stays out of the way.
func TestRecreationBandSkipsRolloutExplainedPods(t *testing.T) {
	lister := fakeLister{objs: map[kube.ResourceKind][]runtime.Object{
		kube.KindReplicaSet: {recreationRS("api-588ff58ff5", "api", "8", time.Hour)},
		kube.KindPod:        {recreatedPod("api-588ff58ff5-a", ctlRef("ReplicaSet", "api-588ff58ff5"), "aks-node-0", time.Hour-10*time.Second)},
		kube.KindNode:       {recreationNode("aks-node-0", days(30), days(30))},
	}}
	m := New(Config{Session: newSession(), Events: fakeEvents{}, Lister: lister, Namespace: "default"})
	m.SetSize(120, 36)
	m = step(t, m, m.Init()())

	if view := plain(m.Render()); strings.Contains(view, "recreated") {
		t.Fatalf("a rollout-explained Deployment must not get a recreation line:\n%s", view)
	}
}

// A recreation older than a day stays out of the band under the default
// window, and comes back under "all time".
func TestRecreationBandHorizon(t *testing.T) {
	lister := fakeLister{objs: map[kube.ResourceKind][]runtime.Object{
		kube.KindReplicaSet: {recreationRS("api-588ff58ff5", "api", "7", days(12))},
		kube.KindPod:        {recreatedPod("api-588ff58ff5-a", ctlRef("ReplicaSet", "api-588ff58ff5"), "aks-node-0", days(3))},
	}}
	m := New(Config{Session: newSession(), Events: fakeEvents{}, Lister: lister, Namespace: "default"})
	m.SetSize(160, 36)
	m = step(t, m, m.Init()())
	if view := plain(m.Render()); strings.Contains(view, "recreated") {
		t.Fatalf("a 3d-old recreation must stay out of the default band:\n%s", view)
	}
	m.window = 0
	if view := plain(m.Render()); !strings.Contains(view, "1 pod recreated 3d ago") {
		t.Fatalf("the all-time window must show it:\n%s", view)
	}
}

// --demo's "billing" namespace carries the recreated-by-node case end to
// end through the real fake cluster.
func TestDemoBillingNamespaceShowsRecreationBand(t *testing.T) {
	c := fake.NewDemo()
	m := New(Config{Session: newSession(), Events: c, Lister: c, Namespace: "billing"})
	m.SetSize(140, 36)
	m = step(t, m, m.Init()())

	view := plain(m.Render())
	for _, want := range []string{
		"deployment/billing-api · 2 pods recreated 1h00m ago · no rollout (rev 7 since 12d)",
		"statefulset/billing-db · 1 pod recreated 1h00m ago",
		"node node-e registered 1h02m ago · Ready 1h01m ago",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("demo band missing %q:\n%s", want, view)
		}
	}
}

// 16b on the Deployment: the current revision card no longer says "stable
// 12d" over pods an hour old, and the band drops the owner (it's the scope).
func TestRailCardSaysPodsRecreatedInsteadOfStable(t *testing.T) {
	lister := fakeLister{objs: map[kube.ResourceKind][]runtime.Object{
		kube.KindReplicaSet: {recreationRS("api-588ff58ff5", "api", "7", days(12))},
		kube.KindPod: {
			recreatedPod("api-588ff58ff5-a", ctlRef("ReplicaSet", "api-588ff58ff5"), "aks-node-0", time.Hour),
		},
		kube.KindNode: {recreationNode("aks-node-0", time.Hour+2*time.Minute, time.Hour+time.Minute)},
	}}
	m := New(Config{
		Session: newSession(), Events: fakeEvents{}, Lister: lister,
		Namespace: "default", ObjectKind: kube.KindDeployment, ObjectName: "api",
	})
	m.SetSize(120, 36)
	m = step(t, m, m.Init()())

	view := plain(m.Render())
	if !strings.Contains(view, "↺ pods recreated 1h") {
		t.Errorf("rail card should say the pods were recreated:\n%s", view)
	}
	if strings.Contains(view, "stable 12d") {
		t.Errorf("rail card still claims stable over recreated pods:\n%s", view)
	}
	if !strings.Contains(view, "↺ 1 pod recreated 1h00m ago · no rollout (rev 7 since 12d)") {
		t.Errorf("16b band missing:\n%s", view)
	}
	if strings.Contains(view, "deployment/api · 1 pod") {
		t.Errorf("16b band repeats the scoped owner:\n%s", view)
	}
}
