package kube

import (
	"context"
	"errors"
	"io"
	"strings"

	corev1 "k8s.io/api/core/v1"
)

// CrashLogTailLines and CrashLogLimitBytes bound TerminatedLogTail's one
// read: the crash is at the end of the run, so a tail is all 5a's banner
// needs, and the byte cap keeps a run that logged megabytes-long lines from
// pulling them down the wire.
const (
	CrashLogTailLines  int64 = 200
	CrashLogLimitBytes int64 = 64 * 1024
)

// TerminatedLogTail reads the last lines a terminated container run wrote:
// its previous run (`kubectl logs --previous`) when previous is set — a
// container that has since restarted or sits in CrashLoopBackOff — else its
// current, already-terminated run (a failed Job's pod that never
// restarted). It is a deliberate one-shot read behind 5a's last-termination
// banner, issued once per detail open and once per new termination, never
// polled; it starts no informer. The kubelet keeps only one previous run,
// so this answers an error once the container has restarted past it.
func (c *Cluster) TerminatedLogTail(ctx context.Context, namespace, pod, container string, previous bool) ([]string, error) {
	if namespace == "" || strings.TrimSpace(pod) == "" {
		return nil, errors.New("pod namespace and name are required to read logs")
	}
	tail, limit := CrashLogTailLines, CrashLogLimitBytes
	stream, err := c.clientset.CoreV1().Pods(namespace).GetLogs(pod, &corev1.PodLogOptions{
		Container:  container,
		Previous:   previous,
		TailLines:  &tail,
		LimitBytes: &limit,
	}).Stream(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = stream.Close() }()
	// LimitBytes is the server's promise; the reader cap is ours.
	body, err := io.ReadAll(io.LimitReader(stream, limit))
	if err != nil {
		return nil, err
	}
	return SplitLogTail(string(body)), nil
}

// SplitLogTail splits a log body into lines, normalizing CRLF and dropping
// the empty element a trailing newline would leave.
func SplitLogTail(body string) []string {
	body = strings.TrimRight(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	if body == "" {
		return nil
	}
	return strings.Split(body, "\n")
}
