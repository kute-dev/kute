package kube

import (
	"cmp"
	"slices"
	"strconv"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
)

// RecreationRolloutTolerance is how close a Deployment's current ReplicaSet
// must have been created to its oldest pod for a rollout to explain that
// pod. A rollout creates the ReplicaSet and its first pods within seconds;
// two minutes absorbs a slow admission chain and modest clock skew between
// the controller-manager and the API server's timestamps. A pod created
// later than that, under a ReplicaSet that already existed, was recreated
// by something other than a rollout.
const RecreationRolloutTolerance = 2 * time.Minute

// RecreationNodeWindow is how close a node's registration or last Ready
// transition must be to a recreated pod's creation for the two to be
// reported together. It is deliberately wider than the rollout tolerance
// and symmetric: a drained node's pods are recreated (and wait Pending)
// *before* the replacement node registers, while a rebooted node's pods
// can be recreated after it turns Ready again — and an AKS node-image
// upgrade spends several minutes between the two. The match is reported as
// co-occurrence ("node X registered 1h02m ago"), never as a proven cause.
const RecreationNodeWindow = 15 * time.Minute

// RecreationNode is one node whose own lifecycle moved around the time a
// group's pods were recreated: Registered/ReadySince are set only for the
// transition that fell inside RecreationNodeWindow (zero otherwise).
type RecreationNode struct {
	Name       string
	Registered time.Time
	ReadySince time.Time
}

// Recreation answers "why were these pods recreated?" for one owner, from
// what the cluster still holds once the old pods (and, after an hour, their
// events) are gone: the pods' own creation times, the owning Deployment's
// ReplicaSets, and the nodes they run on.
type Recreation struct {
	Namespace string
	// Owner is "Deployment/x", "StatefulSet/x", "DaemonSet/x", "Job/x", or
	// "Pod/x" for a pod with no controller.
	Owner string
	// Pods is how many of the owner's current pods were recreated (created
	// after their ReplicaSet by more than RecreationRolloutTolerance, or —
	// for an owner without ReplicaSets — every current pod); Total is how
	// many current pods the owner has.
	Pods, Total int
	// Oldest/Newest bound the recreated pods' creation times.
	Oldest, Newest time.Time

	// RevisionKnown is true for a Deployment whose current ReplicaSet was
	// found: Revision is its deployment.kubernetes.io/revision (0 when the
	// annotation is missing), RevisionSince its creation time.
	RevisionKnown bool
	Revision      int64
	RevisionSince time.Time
	// Rollout is true when the current ReplicaSet was created with its
	// pods: a rollout (or `rollout restart`) explains them, and Pods is 0.
	Rollout bool
	// RevisionReused is true when the current ReplicaSet carries a
	// revision-history annotation: a rollback re-activated an old
	// ReplicaSet, so its creationTimestamp says nothing about when it last
	// rolled out, and a rollback can't be ruled out as the cause.
	RevisionReused bool

	// Nodes are the recreated pods' nodes whose registration or Ready
	// transition fell within RecreationNodeWindow of a recreated pod.
	// NodesKnown is false when the Node cache couldn't be read (Forbidden
	// for a namespace-scoped user, or not synced): the absence of a node
	// match then says nothing, and a reader must not claim the cause is
	// unknowable.
	Nodes      []RecreationNode
	NodesKnown bool
}

// Explained reports whether something the cluster still holds lines up
// with the recreation — a rollout or a node transition.
func (r Recreation) Explained() bool {
	return r.Rollout || r.RevisionReused || len(r.Nodes) > 0
}

// DeriveRecreations groups pods by owner (a ReplicaSet-owned pod by that
// ReplicaSet's Deployment) and derives each owner's Recreation. It is pure:
// every input comes from caches the caller already holds, and nothing here
// starts an informer. nodes may be nil with nodesKnown false.
//
// Results are newest-recreation first. Owners whose pods a rollout fully
// explains are returned with Rollout set and Pods 0 so a caller can show
// or skip them; owners with no pods are not returned.
func DeriveRecreations(pods []*corev1.Pod, replicaSets []*appsv1.ReplicaSet, nodes []*corev1.Node, nodesKnown bool) []Recreation {
	rsByName := make(map[string]*appsv1.ReplicaSet, len(replicaSets))
	for _, rs := range replicaSets {
		rsByName[rs.Namespace+"/"+rs.Name] = rs
	}
	nodeByName := make(map[string]NodeLifecycle, len(nodes))
	for _, n := range nodes {
		nodeByName[n.Name] = NodeLifecycleOf(n)
	}

	type group struct {
		rec  Recreation
		pods []*corev1.Pod
		// rsPods maps each ReplicaSet (Deployment owners only) to its pods.
		rsPods map[string][]*corev1.Pod
	}
	groups := map[string]*group{}
	var order []string
	for _, p := range pods {
		if p.DeletionTimestamp != nil {
			continue // on its way out — not one of the current pods
		}
		owner := "Pod/" + p.Name
		var rs *appsv1.ReplicaSet
		if ref := ControllerRef(p.OwnerReferences); ref != nil {
			owner = ref.Kind + "/" + ref.Name
			if ref.Kind == "ReplicaSet" {
				rs = rsByName[p.Namespace+"/"+ref.Name]
				if rs != nil {
					if dep := ControllerRef(rs.OwnerReferences); dep != nil && dep.Kind == "Deployment" {
						owner = "Deployment/" + dep.Name
					}
				}
			}
		}
		key := p.Namespace + "/" + owner
		g := groups[key]
		if g == nil {
			g = &group{rec: Recreation{Namespace: p.Namespace, Owner: owner, NodesKnown: nodesKnown}, rsPods: map[string][]*corev1.Pod{}}
			groups[key] = g
			order = append(order, key)
		}
		g.pods = append(g.pods, p)
		if rs != nil {
			g.rsPods[rs.Name] = append(g.rsPods[rs.Name], p)
		}
	}

	out := make([]Recreation, 0, len(order))
	for _, key := range order {
		g := groups[key]
		rec := g.rec
		rec.Total = len(g.pods)

		recreated := g.pods
		if len(g.rsPods) > 0 {
			// The current ReplicaSet is the highest revision among those
			// that still own pods (mid-rollout, two do).
			var cur *appsv1.ReplicaSet
			for name := range g.rsPods {
				rs := rsByName[rec.Namespace+"/"+name]
				if cur == nil || rsRevision(rs) > rsRevision(cur) ||
					(rsRevision(rs) == rsRevision(cur) && rs.CreationTimestamp.After(cur.CreationTimestamp.Time)) {
					cur = rs
				}
			}
			rec.RevisionKnown = true
			rec.Revision = rsRevision(cur)
			rec.RevisionSince = cur.CreationTimestamp.Time
			rec.RevisionReused = cur.Annotations[revisionHistoryAnnotation] != ""
			recreated = nil
			for _, p := range g.pods {
				rs := rsByName[rec.Namespace+"/"+ControllerRef(p.OwnerReferences).Name]
				if p.CreationTimestamp.Sub(rs.CreationTimestamp.Time) > RecreationRolloutTolerance {
					recreated = append(recreated, p)
				}
			}
			if len(recreated) == 0 {
				rec.Rollout = true
				out = append(out, rec)
				continue
			}
		}

		rec.Pods = len(recreated)
		for _, p := range recreated {
			t := p.CreationTimestamp.Time
			if rec.Oldest.IsZero() || t.Before(rec.Oldest) {
				rec.Oldest = t
			}
			if t.After(rec.Newest) {
				rec.Newest = t
			}
		}
		if nodesKnown {
			rec.Nodes = nodesNear(recreated, nodeByName)
		}
		out = append(out, rec)
	}
	slices.SortStableFunc(out, func(a, b Recreation) int {
		return cmp.Or(b.Newest.Compare(a.Newest), cmp.Compare(a.Owner, b.Owner))
	})
	return out
}

// nodesNear returns the recreated pods' nodes whose registration or Ready
// transition fell within RecreationNodeWindow of one of those pods'
// creation, in first-seen order.
func nodesNear(pods []*corev1.Pod, nodes map[string]NodeLifecycle) []RecreationNode {
	near := func(a, b time.Time) bool {
		if a.IsZero() || b.IsZero() {
			return false
		}
		d := a.Sub(b)
		return d <= RecreationNodeWindow && d >= -RecreationNodeWindow
	}
	seen := map[string]bool{}
	var out []RecreationNode
	for _, p := range pods {
		name := p.Spec.NodeName
		if name == "" || seen[name] {
			continue
		}
		lc, ok := nodes[name]
		if !ok {
			continue
		}
		created := p.CreationTimestamp.Time
		rn := RecreationNode{Name: name}
		if near(lc.Registered, created) {
			rn.Registered = lc.Registered
		}
		if near(lc.ReadySince, created) {
			rn.ReadySince = lc.ReadySince
		}
		if rn.Registered.IsZero() && rn.ReadySince.IsZero() {
			continue
		}
		seen[name] = true
		out = append(out, rn)
	}
	return out
}

func rsRevision(rs *appsv1.ReplicaSet) int64 {
	if rs == nil {
		return 0
	}
	v, err := strconv.ParseInt(rs.Annotations["deployment.kubernetes.io/revision"], 10, 64)
	if err != nil {
		return 0
	}
	return v
}
