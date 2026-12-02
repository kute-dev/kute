package kube

import (
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var recNow = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

func ctrl(kind, name string) []metav1.OwnerReference {
	t := true
	return []metav1.OwnerReference{{Kind: kind, Name: name, Controller: &t}}
}

func recRS(name, dep string, rev string, created time.Time, annotations ...string) *appsv1.ReplicaSet {
	ann := map[string]string{"deployment.kubernetes.io/revision": rev}
	for i := 0; i+1 < len(annotations); i += 2 {
		ann[annotations[i]] = annotations[i+1]
	}
	return &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{
		Name: name, Namespace: "ns", CreationTimestamp: metav1.NewTime(created),
		OwnerReferences: ctrl("Deployment", dep), Annotations: ann,
	}}
}

func recPod(name string, owner []metav1.OwnerReference, node string, created time.Time) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "ns", CreationTimestamp: metav1.NewTime(created), OwnerReferences: owner},
		Spec:       corev1.PodSpec{NodeName: node},
	}
}

func recNode(name string, registered, readySince time.Time) *corev1.Node {
	return &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: name, CreationTimestamp: metav1.NewTime(registered)},
		Status: corev1.NodeStatus{Conditions: []corev1.NodeCondition{{
			Type: corev1.NodeReady, Status: corev1.ConditionTrue, LastTransitionTime: metav1.NewTime(readySince),
		}}},
	}
}

func TestDeriveRecreations(t *testing.T) {
	hourAgo := recNow.Add(-time.Hour)
	weeksAgo := recNow.Add(-12 * 24 * time.Hour)
	oldNode := recNode("n1", weeksAgo, weeksAgo)
	freshNode := recNode("n1", hourAgo.Add(-2*time.Minute), hourAgo.Add(-time.Minute))

	tests := []struct {
		name       string
		pods       []*corev1.Pod
		rss        []*appsv1.ReplicaSet
		nodes      []*corev1.Node
		nodesKnown bool
		check      func(t *testing.T, got []Recreation)
	}{
		{
			name:       "rollout: the ReplicaSet was created with its pods",
			rss:        []*appsv1.ReplicaSet{recRS("api-abc", "api", "7", hourAgo)},
			pods:       []*corev1.Pod{recPod("api-abc-1", ctrl("ReplicaSet", "api-abc"), "n1", hourAgo.Add(3*time.Second))},
			nodes:      []*corev1.Node{oldNode},
			nodesKnown: true,
			check: func(t *testing.T, got []Recreation) {
				if len(got) != 1 || !got[0].Rollout || got[0].Pods != 0 || got[0].Revision != 7 || got[0].Owner != "Deployment/api" {
					t.Fatalf("want one rollout-explained Deployment/api rev 7, got %+v", got)
				}
			},
		},
		{
			name: "no rollout, node registered with the pods",
			rss:  []*appsv1.ReplicaSet{recRS("api-abc", "api", "7", weeksAgo)},
			pods: []*corev1.Pod{
				recPod("api-abc-1", ctrl("ReplicaSet", "api-abc"), "n1", hourAgo),
				recPod("api-abc-2", ctrl("ReplicaSet", "api-abc"), "n1", hourAgo.Add(time.Second)),
			},
			nodes:      []*corev1.Node{freshNode},
			nodesKnown: true,
			check: func(t *testing.T, got []Recreation) {
				r := got[0]
				if r.Rollout || r.Pods != 2 || r.Total != 2 || !r.RevisionSince.Equal(weeksAgo) {
					t.Fatalf("want 2 recreated pods under a 12d-old rev, got %+v", r)
				}
				if len(r.Nodes) != 1 || r.Nodes[0].Name != "n1" || r.Nodes[0].Registered.IsZero() || r.Nodes[0].ReadySince.IsZero() {
					t.Fatalf("want n1 registered+ready near the pods, got %+v", r.Nodes)
				}
				if !r.Explained() {
					t.Fatal("a node transition next to the pods should explain them")
				}
			},
		},
		{
			name:       "no rollout, no node transition: unexplained",
			rss:        []*appsv1.ReplicaSet{recRS("api-abc", "api", "7", weeksAgo)},
			pods:       []*corev1.Pod{recPod("api-abc-1", ctrl("ReplicaSet", "api-abc"), "n1", hourAgo)},
			nodes:      []*corev1.Node{oldNode},
			nodesKnown: true,
			check: func(t *testing.T, got []Recreation) {
				r := got[0]
				if r.Explained() || !r.NodesKnown || r.Pods != 1 {
					t.Fatalf("want an unexplained recreation with nodes known, got %+v", r)
				}
			},
		},
		{
			name:       "nodes unreadable: no node claim either way",
			rss:        []*appsv1.ReplicaSet{recRS("api-abc", "api", "7", weeksAgo)},
			pods:       []*corev1.Pod{recPod("api-abc-1", ctrl("ReplicaSet", "api-abc"), "n1", hourAgo)},
			nodes:      []*corev1.Node{freshNode},
			nodesKnown: false,
			check: func(t *testing.T, got []Recreation) {
				if r := got[0]; r.NodesKnown || len(r.Nodes) != 0 {
					t.Fatalf("an unreadable Node cache must not produce node matches, got %+v", r)
				}
			},
		},
		{
			name: "skew tolerance: pods a minute after their ReplicaSet are still the rollout",
			rss:  []*appsv1.ReplicaSet{recRS("api-abc", "api", "3", hourAgo)},
			pods: []*corev1.Pod{
				recPod("api-abc-1", ctrl("ReplicaSet", "api-abc"), "n1", hourAgo.Add(RecreationRolloutTolerance)),
				// A pod created *before* its ReplicaSet (controller vs API
				// server clock skew) is the rollout too.
				recPod("api-abc-2", ctrl("ReplicaSet", "api-abc"), "n1", hourAgo.Add(-5*time.Second)),
			},
			check: func(t *testing.T, got []Recreation) {
				if !got[0].Rollout {
					t.Fatalf("pods within the tolerance must read as the rollout, got %+v", got[0])
				}
			},
		},
		{
			name: "skew tolerance: just past it is a recreation",
			rss:  []*appsv1.ReplicaSet{recRS("api-abc", "api", "3", hourAgo)},
			pods: []*corev1.Pod{recPod("api-abc-1", ctrl("ReplicaSet", "api-abc"), "n1", hourAgo.Add(RecreationRolloutTolerance+time.Second))},
			check: func(t *testing.T, got []Recreation) {
				if got[0].Rollout || got[0].Pods != 1 {
					t.Fatalf("a pod past the tolerance is recreated, got %+v", got[0])
				}
			},
		},
		{
			name: "mid-rollout: the highest revision is current",
			rss: []*appsv1.ReplicaSet{
				recRS("api-old", "api", "6", weeksAgo),
				recRS("api-new", "api", "7", hourAgo),
			},
			pods: []*corev1.Pod{
				recPod("api-old-1", ctrl("ReplicaSet", "api-old"), "n1", weeksAgo),
				recPod("api-new-1", ctrl("ReplicaSet", "api-new"), "n1", hourAgo),
			},
			check: func(t *testing.T, got []Recreation) {
				if r := got[0]; r.Revision != 7 || !r.Rollout || r.Total != 2 {
					t.Fatalf("want current rev 7 explained by its rollout, got %+v", r)
				}
			},
		},
		{
			name: "rolled-back ReplicaSet: its age can't rule a rollback out",
			rss: []*appsv1.ReplicaSet{recRS("api-abc", "api", "9", weeksAgo,
				"deployment.kubernetes.io/revision-history", "5,7")},
			pods:       []*corev1.Pod{recPod("api-abc-1", ctrl("ReplicaSet", "api-abc"), "n1", hourAgo)},
			nodes:      []*corev1.Node{oldNode},
			nodesKnown: true,
			check: func(t *testing.T, got []Recreation) {
				if r := got[0]; !r.RevisionReused || r.Rollout || !r.Explained() {
					t.Fatalf("want a reused revision flagged, got %+v", r)
				}
			},
		},
		{
			name: "StatefulSet: no ReplicaSet, node transition next to the pod",
			pods: []*corev1.Pod{recPod("pg-0", ctrl("StatefulSet", "pg"), "n1", hourAgo.Add(10*time.Minute))},
			nodes: []*corev1.Node{
				recNode("n1", hourAgo, hourAgo.Add(time.Minute)),
			},
			nodesKnown: true,
			check: func(t *testing.T, got []Recreation) {
				r := got[0]
				if r.Owner != "StatefulSet/pg" || r.RevisionKnown || r.Pods != 1 || len(r.Nodes) != 1 {
					t.Fatalf("want StatefulSet/pg recreated next to n1, got %+v", r)
				}
			},
		},
		{
			name: "node window: a transition 20m away is not reported",
			pods: []*corev1.Pod{recPod("pg-0", ctrl("StatefulSet", "pg"), "n1", hourAgo)},
			nodes: []*corev1.Node{
				recNode("n1", hourAgo.Add(-RecreationNodeWindow-5*time.Minute), hourAgo.Add(-RecreationNodeWindow-5*time.Minute)),
			},
			nodesKnown: true,
			check: func(t *testing.T, got []Recreation) {
				if len(got[0].Nodes) != 0 {
					t.Fatalf("a transition outside the window must not be reported, got %+v", got[0].Nodes)
				}
			},
		},
		{
			name: "terminating pods are not current; newest recreation sorts first",
			rss:  []*appsv1.ReplicaSet{recRS("api-abc", "api", "7", weeksAgo)},
			pods: func() []*corev1.Pod {
				gone := recPod("api-abc-old", ctrl("ReplicaSet", "api-abc"), "n1", recNow.Add(-time.Minute))
				ts := metav1.NewTime(recNow)
				gone.DeletionTimestamp = &ts
				return []*corev1.Pod{
					gone,
					recPod("api-abc-1", ctrl("ReplicaSet", "api-abc"), "n1", hourAgo),
					recPod("pg-0", ctrl("StatefulSet", "pg"), "n1", recNow.Add(-10*time.Minute)),
				}
			}(),
			check: func(t *testing.T, got []Recreation) {
				if len(got) != 2 || got[0].Owner != "StatefulSet/pg" || got[1].Total != 1 {
					t.Fatalf("want pg first and the terminating pod excluded, got %+v", got)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.check(t, DeriveRecreations(tt.pods, tt.rss, tt.nodes, tt.nodesKnown))
		})
	}
}
