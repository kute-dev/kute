package kube

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

// TerminatedLogTail is one bounded logs request for the crashed run: one
// GET on pods/log with previous=true, a tail and a byte cap — never a
// follow, and never a second request.
func TestTerminatedLogTailIssuesOneBoundedPreviousLogsRequest(t *testing.T) {
	t.Parallel()
	client := fake.NewSimpleClientset()
	cluster := &Cluster{clientset: client}

	lines, err := cluster.TerminatedLogTail(t.Context(), "shop", "api-0", "api", true)
	if err != nil {
		t.Fatalf("TerminatedLogTail: %v", err)
	}
	// The fake clientset answers every logs request with "fake logs".
	if len(lines) != 1 || lines[0] != "fake logs" {
		t.Fatalf("lines = %q, want the stream body split into lines", lines)
	}

	var logReads []k8stesting.GenericAction
	for _, action := range client.Actions() {
		if action.GetSubresource() == "log" {
			logReads = append(logReads, action.(k8stesting.GenericAction))
		}
	}
	if len(logReads) != 1 || len(client.Actions()) != 1 {
		t.Fatalf("actions = %v, want exactly one pods/log read", client.Actions())
	}
	read := logReads[0]
	if read.GetVerb() != "get" || read.GetNamespace() != "shop" {
		t.Fatalf("log read = %s in %q, want get in shop", read.GetVerb(), read.GetNamespace())
	}
	opts, ok := read.GetValue().(*corev1.PodLogOptions)
	if !ok {
		t.Fatalf("log read value = %T, want *PodLogOptions", read.GetValue())
	}
	if !opts.Previous || opts.Follow || opts.Container != "api" {
		t.Fatalf("options = %+v, want previous=true, no follow, container api", opts)
	}
	if opts.TailLines == nil || *opts.TailLines != CrashLogTailLines {
		t.Fatalf("tailLines = %v, want %d", opts.TailLines, CrashLogTailLines)
	}
	if opts.LimitBytes == nil || *opts.LimitBytes != CrashLogLimitBytes {
		t.Fatalf("limitBytes = %v, want %d", opts.LimitBytes, CrashLogLimitBytes)
	}
}

// A container whose crashed run is its current state (it never restarted)
// is read without previous — previous would ask for a run before it.
func TestTerminatedLogTailReadsCurrentRunWhenNotPrevious(t *testing.T) {
	t.Parallel()
	client := fake.NewSimpleClientset()
	if _, err := (&Cluster{clientset: client}).TerminatedLogTail(t.Context(), "jobs", "batch-1", "app", false); err != nil {
		t.Fatalf("TerminatedLogTail: %v", err)
	}
	opts := client.Actions()[0].(k8stesting.GenericAction).GetValue().(*corev1.PodLogOptions)
	if opts.Previous {
		t.Fatalf("options = %+v, want previous=false", opts)
	}
}

func TestSplitLogTail(t *testing.T) {
	t.Parallel()
	for body, want := range map[string]int{"": 0, "\n": 0, "a\r\nb\n": 2, "a\nb": 2} {
		if got := SplitLogTail(body); len(got) != want {
			t.Errorf("SplitLogTail(%q) = %q, want %d lines", body, got, want)
		}
	}
}
