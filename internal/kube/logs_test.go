package kube

import (
	"errors"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"
)

// TestIsPermissionErrorClassification pins 4b's classification (mvp-plan.md
// Phase 4): a typed *apierrors.StatusError from a real API server response
// is preferred over the substring fallback, which still catches sources
// that don't return one (kube/fake's seeded errors, a wrapped message).
func TestIsPermissionErrorClassification(t *testing.T) {
	t.Parallel()
	forbidden := apierrors.NewForbidden(
		schema.GroupResource{Group: "", Resource: "secrets"},
		"",
		errors.New(`User "dev-readonly" cannot list resource "secrets" in namespace "nva-stage"`),
	)

	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"typed forbidden", forbidden, true},
		{"substring forbidden", errors.New("secrets is forbidden: User cannot list"), true},
		{"substring permission", errors.New("permission denied"), true},
		{"unrelated error", errors.New("dial tcp: i/o timeout"), false},
		{"typed not found", apierrors.NewNotFound(schema.GroupResource{Resource: "pods"}, "x"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsPermissionError(tt.err); got != tt.want {
				t.Errorf("IsPermissionError(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}

// TestStreamPodLogsRequiresNamespace pins L13: an empty namespace is an
// error, never a silent "default" that streams the wrong pod.
func TestStreamPodLogsRequiresNamespace(t *testing.T) {
	t.Parallel()
	_, err := ClientPodLogStreamer{Client: fake.NewClientset()}.StreamPodLogs(t.Context(), LogStreamRequest{PodName: "api"})
	if err == nil {
		t.Fatal("expected an error for an empty namespace")
	}
}

// TestStreamPodLogsPrevious pins the request a previous-run read sends: the
// recorded logs action carries previous=true (and only when asked), never
// follow — a finished run has nothing more to stream.
func TestStreamPodLogsPrevious(t *testing.T) {
	t.Parallel()
	for _, previous := range []bool{true, false} {
		client := fake.NewClientset()
		rc, err := ClientPodLogStreamer{Client: client}.StreamPodLogs(t.Context(), LogStreamRequest{
			Namespace: "shop", PodName: "api-0", Container: "api", Previous: previous, Timestamps: true,
		})
		if err != nil {
			t.Fatalf("previous=%v: StreamPodLogs: %v", previous, err)
		}
		_ = rc.Close()
		var opts *corev1.PodLogOptions
		for _, action := range client.Actions() {
			if action.GetSubresource() != "log" {
				continue
			}
			generic, ok := action.(clienttesting.GenericAction)
			if !ok {
				t.Fatalf("logs action is %T, not a GenericAction", action)
			}
			opts, _ = generic.GetValue().(*corev1.PodLogOptions)
		}
		if opts == nil {
			t.Fatalf("previous=%v: no pods/log action recorded: %v", previous, client.Actions())
		}
		if opts.Previous != previous || opts.Follow || opts.Container != "api" {
			t.Errorf("previous=%v: recorded options %+v", previous, *opts)
		}
	}
}
