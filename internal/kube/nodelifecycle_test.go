package kube

import (
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestNodeLifecycleOf(t *testing.T) {
	reg := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	ready := reg.Add(70 * time.Second)
	n := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name:              "aks-nodepool1-17239224-vmss000000",
			CreationTimestamp: metav1.NewTime(reg),
			Labels:            map[string]string{"kubernetes.azure.com/node-image-version": "AKSUbuntu-2204gen2containerd-202611.10.0"},
		},
		Status: corev1.NodeStatus{
			Conditions: []corev1.NodeCondition{
				{Type: corev1.NodeMemoryPressure, Status: corev1.ConditionFalse, LastTransitionTime: metav1.NewTime(reg)},
				{Type: corev1.NodeReady, Status: corev1.ConditionTrue, LastTransitionTime: metav1.NewTime(ready)},
			},
			NodeInfo: corev1.NodeSystemInfo{KubeletVersion: "v1.30.6", OSImage: "Ubuntu 22.04.5 LTS", BootID: "b-1"},
		},
	}
	got := NodeLifecycleOf(n)
	want := NodeLifecycle{
		Registered: reg, ReadySince: ready, Ready: true,
		Kubelet: "v1.30.6", OSImage: "Ubuntu 22.04.5 LTS",
		Image: "AKSUbuntu-2204gen2containerd-202611.10.0", BootID: "b-1",
	}
	if got != want {
		t.Fatalf("NodeLifecycleOf = %+v\nwant %+v", got, want)
	}

	bare := NodeLifecycleOf(&corev1.Node{})
	if !bare.ReadySince.IsZero() || bare.Ready || bare.Image != "" {
		t.Fatalf("a node with no Ready condition or image label invented one: %+v", bare)
	}
}
