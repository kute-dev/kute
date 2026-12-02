package nodedetail

import (
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/kute-dev/kute/internal/kube"
)

var lifecycleNow = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

// renderLifecycleNode renders 11b for node with the model clock pinned to
// lifecycleNow, so every age is measured from it (Render stays pure).
func renderLifecycleNode(t *testing.T, node *corev1.Node, width int) string {
	t.Helper()
	lister := fakeLister{objs: map[kube.ResourceKind][]runtime.Object{kube.KindNode: {node}}}
	m := New(Config{Session: newSession(), Lister: lister, NodeName: node.Name})
	m.SetSize(width, 36)
	m = step(t, m, m.Init()())
	m.now = lifecycleNow
	return plain(m.Render())
}

func aksNode() *corev1.Node {
	return &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name:              "aks-nodepool1-17239224-vmss000000",
			CreationTimestamp: metav1.NewTime(lifecycleNow.Add(-62 * time.Minute)),
			Labels:            map[string]string{"kubernetes.azure.com/node-image-version": "AKSUbuntu-2204gen2containerd-202611.10.0"},
		},
		Status: corev1.NodeStatus{
			Conditions: []corev1.NodeCondition{{
				Type: corev1.NodeReady, Status: corev1.ConditionTrue,
				LastTransitionTime: metav1.NewTime(lifecycleNow.Add(-61 * time.Minute)),
			}},
			NodeInfo: corev1.NodeSystemInfo{KubeletVersion: "v1.30.6", OSImage: "Ubuntu 22.04.5 LTS"},
		},
	}
}

// A replaced or rebooted node says so through plain facts: Ready since, when
// this Node registered, its kubelet, and the provider's image version.
func TestLifecycleFactsRenderForAKSNode(t *testing.T) {
	view := renderLifecycleNode(t, aksNode(), 120)
	for _, want := range []string{
		"● Ready · since 1h",
		"registered 1h ago · kubelet v1.30.6",
		"image AKSUbuntu-2204gen2containerd-202611.10.0",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("11b missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "os Ubuntu") {
		t.Errorf("the OS image must only stand in when there is no node-image label:\n%s", view)
	}
}

// On a narrow terminal the image keeps its tail — the version that changes
// on an upgrade — and loses its front.
func TestLifecycleImageFrontEllipsizes(t *testing.T) {
	view := renderLifecycleNode(t, aksNode(), 80)
	if !strings.Contains(view, "202611.10.0") || !strings.Contains(view, "image …") {
		t.Errorf("expected a front-ellipsized image keeping its version:\n%s", view)
	}
}

// Without a provider image label (kind, on-prem) the OS image stands in.
func TestLifecycleFallsBackToOSImage(t *testing.T) {
	node := aksNode()
	node.Labels = nil
	view := renderLifecycleNode(t, node, 120)
	if !strings.Contains(view, "os Ubuntu 22.04.5 LTS") {
		t.Errorf("expected the OS image fallback:\n%s", view)
	}
	if strings.Contains(view, "image ") {
		t.Errorf("no image label, yet an image line rendered:\n%s", view)
	}
}

// A node reporting no Ready condition gets no invented "since", and a node
// with nothing to say about itself renders no lifecycle lines at all.
func TestLifecycleWithoutReadyConditionOrFacts(t *testing.T) {
	node := aksNode()
	node.Status.Conditions = nil
	view := renderLifecycleNode(t, node, 120)
	if strings.Contains(view, "since") {
		t.Errorf("no Ready condition, yet a since rendered:\n%s", view)
	}
	if !strings.Contains(view, "registered 1h ago · kubelet v1.30.6") {
		t.Errorf("registration/kubelet facts must not depend on the Ready condition:\n%s", view)
	}

	bare := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: "bare"},
		Status: corev1.NodeStatus{Conditions: []corev1.NodeCondition{
			{Type: corev1.NodeReady, Status: corev1.ConditionTrue},
		}},
	}
	view = renderLifecycleNode(t, bare, 120)
	for _, bad := range []string{"registered", "kubelet", "image ", "os ", "since"} {
		if strings.Contains(view, bad) {
			t.Errorf("a node with no lifecycle facts rendered %q:\n%s", bad, view)
		}
	}
}

// NotReady keeps its red line and adds when it went NotReady.
func TestLifecycleNotReadySince(t *testing.T) {
	node := aksNode()
	node.Status.Conditions[0].Status = corev1.ConditionFalse
	node.Status.Conditions[0].LastTransitionTime = metav1.NewTime(lifecycleNow.Add(-3 * time.Minute))
	if view := renderLifecycleNode(t, node, 120); !strings.Contains(view, "✕ Ready false · since 3m") {
		t.Errorf("expected NotReady's transition age:\n%s", view)
	}
}
