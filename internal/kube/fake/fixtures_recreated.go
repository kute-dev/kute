package fake

import (
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/kute-dev/kute/internal/kube"
)

// demoRecreatedFixtures seeds §16a/§16b's "why recreated" case: a
// namespace whose every pod is an hour old with zero restarts — a
// Deployment on a 12-day-old revision and a StatefulSet's database — all on
// a node that registered and turned Ready at the same time, the shape a
// managed node-image upgrade or VM reimage leaves behind. The timeline
// (16a on "billing", 16b on billing-api) reads "no rollout" and names the
// node, rather than "stable 12d" over pods that were just replaced.
func demoRecreatedFixtures(c *Cluster, age func(time.Duration) metav1.Time) {
	const ns = "billing"
	podsAge := age(time.Hour + 20*time.Second)

	node := demoNode("node-e", true, false, false)
	node.CreationTimestamp = age(time.Hour + 2*time.Minute + 10*time.Second)
	for i := range node.Status.Conditions {
		if node.Status.Conditions[i].Type == corev1.NodeReady {
			node.Status.Conditions[i].LastTransitionTime = age(time.Hour + time.Minute + 15*time.Second)
		}
	}
	node.Labels = map[string]string{"kubernetes.azure.com/node-image-version": "AKSUbuntu-2204gen2containerd-202611.10.0"}
	node.Status.NodeInfo.KubeletVersion = "v1.30.6"
	c.Seed(kube.KindNode, node)

	c.Seed(kube.KindNamespace, demoNamespace(ns))
	c.Seed(kube.KindDeployment, demoStableDeployment("billing-api", ns, "billing-api:3.4.1", 2, age(40*24*time.Hour)))
	c.Seed(kube.KindReplicaSet,
		demoReplicaSetRevision("billing-api-5d8f7c9b6", ns, "billing-api", "billing-api:3.4.0", 6, age(26*24*time.Hour)),
		demoReplicaSetRevision("billing-api-7c6b5d4f8", ns, "billing-api", "billing-api:3.4.1", 7, age(12*24*time.Hour)),
	)
	c.Seed(kube.KindStatefulSet, demoWorkerStatefulSet("billing-db", ns, age(40*24*time.Hour)))
	c.Seed(kube.KindPod,
		demoOwnedPod("billing-api-7c6b5d4f8-4mdb9", ns, podsAge, "node-e", "ReplicaSet", "billing-api-7c6b5d4f8"),
		demoOwnedPod("billing-api-7c6b5d4f8-drnbx", ns, age(time.Hour+15*time.Second), "node-e", "ReplicaSet", "billing-api-7c6b5d4f8"),
		demoOwnedPod("billing-db-0", ns, age(time.Hour), "node-e", "StatefulSet", "billing-db"),
	)
}
