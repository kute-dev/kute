package kube

import (
	"time"

	corev1 "k8s.io/api/core/v1"
)

// nodeImageLabels are the labels managed Kubernetes services stamp with the
// node's OS image version, checked in order. Each is optional: a node
// without one simply has no Image.
var nodeImageLabels = []string{
	"kubernetes.azure.com/node-image-version", // AKS
	"eks.amazonaws.com/nodegroup-image",       // EKS managed node groups
	"cloud.google.com/gke-os-distribution",    // GKE (distribution, not a version)
}

// NodeLifecycle is what survives on a Node object about its own history:
// when this Node object was registered (a replaced VM — an AKS node-image
// upgrade, a VMSS reimage, a scale-in/out — registers a new object, so this
// is "when this machine joined"), when its Ready condition last changed (a
// reboot or kubelet restart flips it), and the kubelet/OS image it runs now.
// It is derived from the cached Node only; nothing here is fetched. History
// before the current registration is not retained by the API.
type NodeLifecycle struct {
	Registered time.Time
	// ReadySince is the Ready condition's lastTransitionTime; zero when the
	// node reports no Ready condition. Ready says whether it is Ready now.
	ReadySince time.Time
	Ready      bool
	Kubelet    string
	OSImage    string // status.nodeInfo.osImage, e.g. "Ubuntu 22.04.5 LTS"
	// Image is the provider's node-image version label, when the node has
	// one (AKS's kubernetes.azure.com/node-image-version, …); "" otherwise.
	Image string
	// BootID changes on every reboot; only the current value is retained,
	// so a change is visible only to a reader that saw the previous one.
	BootID string
}

// NodeLifecycleOf derives n's NodeLifecycle — the single place browse,
// nodedetail and timeline read a node's registration/Ready/image facts.
func NodeLifecycleOf(n *corev1.Node) NodeLifecycle {
	lc := NodeLifecycle{
		Registered: n.CreationTimestamp.Time,
		Kubelet:    n.Status.NodeInfo.KubeletVersion,
		OSImage:    n.Status.NodeInfo.OSImage,
		BootID:     n.Status.NodeInfo.BootID,
	}
	for _, c := range n.Status.Conditions {
		if c.Type == corev1.NodeReady {
			lc.Ready = c.Status == corev1.ConditionTrue
			lc.ReadySince = c.LastTransitionTime.Time
			break
		}
	}
	for _, l := range nodeImageLabels {
		if v := n.Labels[l]; v != "" {
			lc.Image = v
			break
		}
	}
	return lc
}
