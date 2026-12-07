package kube

import (
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type Pod struct {
	Context   string
	Namespace string
	Name      string
	Ready     string
	Status    string
	Reason    string
	// Deleting is true once the API server has recorded a delete
	// (metadata.deletionTimestamp set) but the kubelet hasn't torn the pod
	// down yet — Status/Reason still carry their last real phase during this
	// window, so callers must check this first to show "Terminating".
	Deleting    bool
	Restarts    int32
	Age         string
	AgeDuration time.Duration
	Node        string
	Owner       string
	Containers  []string
	Unready     []string
	CPU         string
	MEM         string
	// Exact usage from the metrics API (0 until metrics are merged in).
	CPUMilli int64
	MEMBytes int64
	// Summed container requests from the pod spec (0 when unset), and the
	// pod-wide limits podLimits derives — 0 unless every running container
	// (native sidecars included) declares one, since metrics usage is
	// whole-pod and a partial sum would overstate the bar.
	CPURequestMilli int64
	CPULimitMilli   int64
	MEMRequestBytes int64
	MEMLimitBytes   int64

	// Detail fields (5a pod detail), populated by PodFromObject; browse's
	// list rows leave these at their zero value rather than paying to
	// compute them for every row.
	IP             string
	QoSClass       string
	Labels         map[string]string
	Tolerations    []string // formatted "key=value:Effect" / "key (exists):Effect"
	ContainerInfos []ContainerInfo
	// InitContainerInfos contains conventional init containers. Native
	// sidecars remain in ContainerInfos because they keep running and are
	// valid exec targets; conventional init containers are loggable but are
	// never offered by the exec picker.
	InitContainerInfos []ContainerInfo
	// EphemeralContainerInfos is empty on almost every pod — only non-empty
	// once a debug session (§41b/§41c, or `kubectl debug` run outside kute
	// entirely) has attached at least one ephemeral container. Drives 5a's
	// EPHEMERAL group and the pods-table ⚑ tag (resources.projectPod).
	EphemeralContainerInfos []EphemeralContainerInfo
	LastTermination         *LastTermination // nil when no container has ever terminated abnormally (see findLastTermination)
	// GracePeriodSeconds is Spec.TerminationGracePeriodSeconds, or the
	// cluster default (30) when unset — 8b's delete confirm shows this
	// concrete figure instead of a generic "default grace period applies"
	// (docs/design README.md §8b: "30s").
	GracePeriodSeconds int64
	// RunDuration is how long a finished pod ran — Status.StartTime (else
	// the earliest container start) to the latest container finishedAt,
	// init containers included. RunDurationKnown is false until the pod has
	// reached Succeeded/Failed with dated terminations, so a running pod
	// (whose AGE already answers the question) and kubelet's undated
	// ContainerStatusUnknown records never render a fabricated figure.
	RunDuration      time.Duration
	RunDurationKnown bool
}

// EphemeralContainerInfo is one row of 5a's EPHEMERAL group (§41e) — a
// debug container kubectl debug attached to a running pod. Unlike
// ContainerInfo, it's never part of the pod's own spec.containers; it
// exists only once at least one has actually been attached (13d: "zero
// chrome until earned").
type EphemeralContainerInfo struct {
	Name  string
	Image string
	// TargetContainer is the container whose process namespace this one
	// shares (EphemeralContainerCommon.TargetContainerName) — "" means it
	// shares none, the pod's own default.
	TargetContainer string
	State           string // "Running", "Waiting", "Terminated"
	Reason          string
	Ready           bool
	// Age is how long ago the container started running, snapshotted at
	// projection time (metav1.Now(), the same one-shot "not a render-time
	// clock read" convention LastTermination.Age already uses) — zero when
	// it hasn't started yet (still Waiting, or no status reported).
	Age time.Duration
}

// ContainerInfo is one row of the 5a CONTAINERS grid (and 10a's exec
// picker).
type ContainerInfo struct {
	Name     string
	Image    string
	State    string // "Running", "Waiting", "Terminated"
	Reason   string // e.g. "CrashLoopBackOff", "Completed"
	Restarts int32
	Ready    bool
	// HasPreviousInstance is true when the container has a terminated
	// previous run the kubelet can still serve logs for
	// (LastTerminationState.Terminated with a container ID). A Waiting
	// container that has one — CrashLoopBackOff between restarts — is
	// readable: the kubelet's log handler answers a plain (non-previous)
	// logs request for it with that last run's output, checking
	// lastState.Terminated before Waiting, which is why `kubectl logs`
	// shows the crash. Only a Waiting container without one (never
	// started: ContainerCreating, a first-pull ImagePullBackOff) has
	// nothing to read yet.
	HasPreviousInstance bool
	// IsSidecar is true for a native sidecar container (KEP-753: an
	// initContainer with restartPolicy: Always) — a real API-level signal,
	// not a name heuristic (docs/design README.md §10a: "sidecars labeled
	// sidecar").
	IsSidecar bool
}

// LastTermination is the 5a last-termination banner: the most recent
// *abnormal* container termination across the pod, promoted to the top of
// detail so "why is it broken?" is answered first. A clean ExitCode 0 never
// populates this (see findLastTermination) — e.g. a Job's pod that ran to
// completion was never "why is it broken."
type LastTermination struct {
	Container string
	ExitCode  int32
	Reason    string
	// Age and FinishedAt are both zero when the record carries no
	// finishedAt — kubelet's synthesized ContainerStatusUnknown termination
	// (exit 137, container lost with its node or runtime) never sets one.
	// Subtracting the zero time from now saturates to the maximum Duration,
	// which rendered as "106751d ago"; AgeKnown is how a reader tells
	// "unknown" apart from "just now".
	Age        time.Duration
	FinishedAt time.Time
	AgeKnown   bool
	// RestartCount is the container's current restart count, used by
	// NextBackoff to estimate kubelet's CrashLoopBackOff delay.
	RestartCount int32
	// MemLimitBytes is the terminated container's own memory limit (0 when
	// it has none) — the one an OOMKilled container exceeded, which a
	// pod-wide sum can't name.
	MemLimitBytes int64
	// BackingOff reports whether the container is waiting in
	// CrashLoopBackOff right now. A container that has already restarted
	// and is Running has no pending backoff, so NextBackoff only means
	// something while this is true.
	BackingOff bool
	// RanFor is how long the terminated run lasted (startedAt → finishedAt),
	// which tells a crash on startup apart from one under load. RanForKnown
	// is false when either timestamp is missing (ContainerStatusUnknown, or
	// a container killed before it started).
	RanFor      time.Duration
	RanForKnown bool
	// Message is the termination message the kubelet recorded: what the
	// container wrote to its terminationMessagePath, or — under
	// terminationMessagePolicy FallbackToLogsOnError — the tail of its log
	// (at most 80 lines / 2 KB). Verbatim, possibly multi-line, often empty.
	Message string
	// Current is true when this termination is the container's current
	// state (it has not restarted since — a failed Job's pod), false when it
	// is the previous run (lastState). It decides whether the crashed run's
	// logs are read with previous=true.
	Current bool
	// LogsReadable is false when the record carries no container ID: the
	// container was never created (or the kubelet lost it), so there is no
	// run whose logs the kubelet could serve.
	LogsReadable bool
}

// ExitSignal names the signal behind a 128+N exit code — the shell/runtime
// convention for "killed by signal N" — with a short plain-language gloss.
// ok is false for an ordinary exit status (≤128) or an unknown signal.
func ExitSignal(exitCode int32) (name, gloss string, ok bool) {
	switch exitCode - 128 {
	case 1:
		return "SIGHUP", "hangup", true
	case 2:
		return "SIGINT", "interrupted", true
	case 3:
		return "SIGQUIT", "quit", true
	case 4:
		return "SIGILL", "illegal instruction", true
	case 6:
		return "SIGABRT", "aborted", true
	case 7:
		return "SIGBUS", "bus error", true
	case 8:
		return "SIGFPE", "arithmetic fault", true
	case 9:
		return "SIGKILL", "force-killed", true
	case 11:
		return "SIGSEGV", "segmentation fault", true
	case 13:
		return "SIGPIPE", "broken pipe", true
	case 15:
		return "SIGTERM", "asked to stop", true
	}
	return "", "", false
}

// NextBackoff estimates kubelet's CrashLoopBackOff delay before the next
// restart attempt (docs/design README.md §5a: body line names "the memory
// limit + next backoff"): 10s, doubling per restart, capped at 5 minutes —
// the same base/cap kubelet's own SyncTerminatedPod backoff uses. This is an
// estimate, not a scheduled instant read from the API (Kubernetes doesn't
// expose one).
func (lt LastTermination) NextBackoff() time.Duration {
	const (
		base   = 10 * time.Second
		capDur = 5 * time.Minute
	)
	restarts := lt.RestartCount
	if restarts < 1 {
		restarts = 1
	}
	d := base
	for i := int32(1); i < restarts; i++ {
		d *= 2
		if d >= capDur {
			return capDur
		}
	}
	return d
}

// PodFromObject projects a *corev1.Pod into the domain Pod struct, list
// fields and detail fields alike, so the pod list and pod detail (5a)
// screens share one projection instead of drifting apart.
func PodFromObject(pod *corev1.Pod) Pod {
	ready, restarts, reason, unready := containerStatusSummary(pod.Status.ContainerStatuses)

	containers := make([]string, 0, len(pod.Spec.Containers))
	var cpuReq, memReq int64
	for _, container := range pod.Spec.Containers {
		containers = append(containers, container.Name)
		cpuReq += container.Resources.Requests.Cpu().MilliValue()
		memReq += container.Resources.Requests.Memory().Value()
	}
	cpuLim, memLim := podLimits(pod)
	lastTermination := findLastTermination(pod.Status.InitContainerStatuses, pod.Status.ContainerStatuses)
	if lastTermination != nil {
		lastTermination.MemLimitBytes = containerMemLimit(pod, lastTermination.Container)
	}
	if reason == "" {
		reason = string(pod.Status.Phase)
	}

	age := metav1.Now().Sub(pod.CreationTimestamp.Time).Round(0)
	runDuration, runDurationKnown := podRunDuration(pod)
	return Pod{
		Namespace:   pod.Namespace,
		Name:        pod.Name,
		Ready:       formatReady(ready, int32(len(pod.Spec.Containers))),
		Status:      string(pod.Status.Phase),
		Reason:      reason,
		Deleting:    pod.DeletionTimestamp != nil,
		Restarts:    restarts,
		Age:         age.String(),
		AgeDuration: age,
		Node:        pod.Spec.NodeName,
		Owner:       ownerRef(pod.OwnerReferences),
		Containers:  containers,
		Unready:     unready,
		CPU:         "n/a",
		MEM:         "n/a",

		CPURequestMilli: cpuReq,
		CPULimitMilli:   cpuLim,
		MEMRequestBytes: memReq,
		MEMLimitBytes:   memLim,

		IP:                      pod.Status.PodIP,
		QoSClass:                string(pod.Status.QOSClass),
		Labels:                  pod.Labels,
		Tolerations:             formatTolerations(pod.Spec.Tolerations),
		ContainerInfos:          buildContainerInfos(pod),
		InitContainerInfos:      buildInitContainerInfos(pod),
		EphemeralContainerInfos: buildEphemeralContainerInfos(pod),
		LastTermination:         lastTermination,
		RunDuration:             runDuration,
		RunDurationKnown:        runDurationKnown,
		GracePeriodSeconds: func() int64 {
			if pod.Spec.TerminationGracePeriodSeconds != nil {
				return *pod.Spec.TerminationGracePeriodSeconds
			}
			return 30 // corev1's own default when the field is unset
		}(),
	}
}

// podRunDuration is the wall-clock run of a finished pod: Status.StartTime
// (when the kubelet accepted it, so image pulls and init containers count —
// the same span a Job's own startTime/completionTime measures) to the latest
// container finishedAt. ok is false for a pod still running or with no
// dated termination to end the span on.
func podRunDuration(pod *corev1.Pod) (time.Duration, bool) {
	if pod.Status.Phase != corev1.PodSucceeded && pod.Status.Phase != corev1.PodFailed {
		return 0, false
	}
	var earliest, end time.Time
	for _, statuses := range [][]corev1.ContainerStatus{pod.Status.InitContainerStatuses, pod.Status.ContainerStatuses} {
		for _, s := range statuses {
			t := s.State.Terminated
			if t == nil {
				continue
			}
			if !t.StartedAt.IsZero() && (earliest.IsZero() || t.StartedAt.Time.Before(earliest)) {
				earliest = t.StartedAt.Time
			}
			if t.FinishedAt.After(end) {
				end = t.FinishedAt.Time
			}
		}
	}
	start := earliest
	if pod.Status.StartTime != nil && !pod.Status.StartTime.IsZero() {
		start = pod.Status.StartTime.Time
	}
	if start.IsZero() || end.IsZero() || end.Before(start) {
		return 0, false
	}
	return end.Sub(start), true
}

// formatTolerations renders each toleration as "key=value:Effect" (or
// "key (exists):Effect" for the Exists operator) for the 5a sidebar.
func formatTolerations(tolerations []corev1.Toleration) []string {
	out := make([]string, 0, len(tolerations))
	for _, t := range tolerations {
		key := t.Key
		if key == "" {
			key = "*"
		}
		cond := key + "=" + t.Value
		if t.Operator == corev1.TolerationOpExists {
			cond = key + " (exists)"
		}
		effect := string(t.Effect)
		if effect == "" {
			effect = "All"
		}
		out = append(out, cond+":"+effect)
	}
	return out
}

// buildContainerInfos merges spec (name/image) with status (state/ready/
// restarts) for the 5a CONTAINERS grid and 10a's exec picker. A container
// with no status yet (still being created) gets a zero-value State. Native
// sidecars (initContainers with restartPolicy: Always) are appended after
// the regular containers, flagged IsSidecar, matched against
// InitContainerStatuses rather than ContainerStatuses.
func buildContainerInfos(pod *corev1.Pod) []ContainerInfo {
	byName := make(map[string]corev1.ContainerStatus, len(pod.Status.ContainerStatuses))
	for _, s := range pod.Status.ContainerStatuses {
		byName[s.Name] = s
	}
	out := make([]ContainerInfo, 0, len(pod.Spec.Containers))
	for _, c := range pod.Spec.Containers {
		info := ContainerInfo{Name: c.Name, Image: c.Image}
		if s, ok := byName[c.Name]; ok {
			applyContainerStatus(&info, s)
		}
		out = append(out, info)
	}

	initByName := make(map[string]corev1.ContainerStatus, len(pod.Status.InitContainerStatuses))
	for _, s := range pod.Status.InitContainerStatuses {
		initByName[s.Name] = s
	}
	for _, c := range pod.Spec.InitContainers {
		if !isRestartableInit(c) {
			continue // a regular (non-sidecar) init container, not part of the running-containers grid
		}
		info := ContainerInfo{Name: c.Name, Image: c.Image, IsSidecar: true}
		if s, ok := initByName[c.Name]; ok {
			applyContainerStatus(&info, s)
		}
		out = append(out, info)
	}
	return out
}

// buildInitContainerInfos returns conventional init containers for pod
// detail. Restartable init containers are native sidecars and already appear
// in buildContainerInfos, so excluding them here avoids duplicate rows.
func buildInitContainerInfos(pod *corev1.Pod) []ContainerInfo {
	byName := make(map[string]corev1.ContainerStatus, len(pod.Status.InitContainerStatuses))
	for _, s := range pod.Status.InitContainerStatuses {
		byName[s.Name] = s
	}
	out := make([]ContainerInfo, 0, len(pod.Spec.InitContainers))
	for _, c := range pod.Spec.InitContainers {
		if isRestartableInit(c) {
			continue
		}
		info := ContainerInfo{Name: c.Name, Image: c.Image}
		if s, ok := byName[c.Name]; ok {
			applyContainerStatus(&info, s)
		}
		out = append(out, info)
	}
	return out
}

// buildEphemeralContainerInfos merges spec.ephemeralContainers (name/image/
// target) with status.ephemeralContainerStatuses (state/ready), the same
// shape buildContainerInfos uses for the ordinary grid. Matched by name —
// the ephemeral container's own status entries use the same
// corev1.ContainerStatus shape as the primary grid's.
func buildEphemeralContainerInfos(pod *corev1.Pod) []EphemeralContainerInfo {
	byName := make(map[string]corev1.ContainerStatus, len(pod.Status.EphemeralContainerStatuses))
	for _, s := range pod.Status.EphemeralContainerStatuses {
		byName[s.Name] = s
	}
	out := make([]EphemeralContainerInfo, 0, len(pod.Spec.EphemeralContainers))
	for _, c := range pod.Spec.EphemeralContainers {
		info := EphemeralContainerInfo{
			Name:            c.Name,
			Image:           c.Image,
			TargetContainer: c.TargetContainerName,
		}
		if s, ok := byName[c.Name]; ok {
			info.Ready = s.Ready
			switch {
			case s.State.Running != nil:
				info.State = "Running"
				info.Age = metav1.Now().Sub(s.State.Running.StartedAt.Time).Round(0)
			case s.State.Terminated != nil:
				info.State = "Terminated"
				info.Reason = s.State.Terminated.Reason
				info.Age = metav1.Now().Sub(s.State.Terminated.StartedAt.Time).Round(0)
			case s.State.Waiting != nil:
				info.State = "Waiting"
				info.Reason = s.State.Waiting.Reason
			}
		}
		out = append(out, info)
	}
	return out
}

func applyContainerStatus(info *ContainerInfo, s corev1.ContainerStatus) {
	info.Ready = s.Ready
	info.Restarts = s.RestartCount
	if last := s.LastTerminationState.Terminated; last != nil && last.ContainerID != "" {
		info.HasPreviousInstance = true
	}
	switch {
	case s.State.Running != nil:
		info.State = "Running"
	case s.State.Terminated != nil:
		info.State = "Terminated"
		info.Reason = s.State.Terminated.Reason
	case s.State.Waiting != nil:
		info.State = "Waiting"
		info.Reason = s.State.Waiting.Reason
	}
}

// findLastTermination scans both current and last-known termination states
// across every container — init containers (and native sidecars, which are
// init containers) included, so a pod stuck in Init:CrashLoopBackOff gets its
// banner — and returns the most recent abnormal one (by FinishedAt), for the
// 5a last-termination banner. Returns nil when no container has ever
// terminated abnormally — a clean ExitCode 0 (e.g. a completed Job's pod)
// never wins here, since it was never "why is it broken."
func findLastTermination(statusLists ...[]corev1.ContainerStatus) *LastTermination {
	var best *corev1.ContainerStateTerminated
	var bestStatus corev1.ContainerStatus
	var bestCurrent bool
	consider := func(s corev1.ContainerStatus, t *corev1.ContainerStateTerminated, current bool) {
		if t == nil || t.ExitCode == 0 {
			return
		}
		// A zero FinishedAt never beats a real one, so an undated record
		// only wins when it's the only abnormal termination there is.
		if best == nil || t.FinishedAt.After(best.FinishedAt.Time) {
			best, bestStatus, bestCurrent = t, s, current
		}
	}
	for _, statuses := range statusLists {
		for _, s := range statuses {
			consider(s, s.State.Terminated, true)
			consider(s, s.LastTerminationState.Terminated, false)
		}
	}
	if best == nil {
		return nil
	}
	lt := &LastTermination{
		Container:    bestStatus.Name,
		ExitCode:     best.ExitCode,
		Reason:       best.Reason,
		RestartCount: bestStatus.RestartCount,
		BackingOff:   bestStatus.State.Waiting != nil && bestStatus.State.Waiting.Reason == "CrashLoopBackOff",
		Current:      bestCurrent,
		LogsReadable: best.ContainerID != "",
	}
	if !best.FinishedAt.IsZero() {
		lt.FinishedAt = best.FinishedAt.Time
		lt.Age = metav1.Now().Sub(lt.FinishedAt).Round(0)
		lt.AgeKnown = true
		if !best.StartedAt.IsZero() && !best.FinishedAt.Time.Before(best.StartedAt.Time) {
			lt.RanFor = best.FinishedAt.Sub(best.StartedAt.Time)
			lt.RanForKnown = true
		}
	}
	lt.Message = strings.TrimSpace(best.Message)
	return lt
}

func formatReady(ready, total int32) string {
	return strconv.FormatInt(int64(ready), 10) + "/" + strconv.FormatInt(int64(total), 10)
}

func containerStatusSummary(statuses []corev1.ContainerStatus) (int32, int32, string, []string) {
	ready := int32(0)
	restarts := int32(0)
	reason := ""
	unready := make([]string, 0)
	for _, status := range statuses {
		if status.Ready {
			ready++
		} else {
			unready = append(unready, status.Name)
		}
		restarts += status.RestartCount
		if reason == "" && status.State.Waiting != nil && status.State.Waiting.Reason != "" {
			reason = status.State.Waiting.Reason
		}
		if reason == "" && status.State.Terminated != nil && status.State.Terminated.Reason != "" {
			reason = status.State.Terminated.Reason
		}
	}
	return ready, restarts, reason, unready
}

func ownerRef(refs []metav1.OwnerReference) string {
	ref := ControllerRef(refs)
	if ref == nil {
		return ""
	}
	return ref.Kind + "/" + ref.Name
}

// ControllerRef is the owner reference that controls the object — the one
// marked controller=true (metav1.GetControllerOf's answer), wherever it sits
// in refs, so an unrelated owner listed first can't pass for the parent.
// An object that marks none (a sparse fixture, a hand-written manifest)
// falls back to its first reference; nil when it has none.
func ControllerRef(refs []metav1.OwnerReference) *metav1.OwnerReference {
	for i := range refs {
		if refs[i].Controller != nil && *refs[i].Controller {
			return &refs[i]
		}
	}
	if len(refs) == 0 {
		return nil
	}
	return &refs[0]
}

// podLimits is the pod's whole-pod CPU/memory limit: the sum over
// spec.containers and native sidecars (everything metrics-server counts in
// the pod's usage), or 0 for a resource any of them leaves unlimited — a
// bar dividing whole-pod usage by a partial sum would overstate it.
func podLimits(pod *corev1.Pod) (cpuMilli, memBytes int64) {
	cpuAll, memAll := true, true
	add := func(c corev1.Container) {
		if q, ok := c.Resources.Limits[corev1.ResourceCPU]; ok && !q.IsZero() {
			cpuMilli += q.MilliValue()
		} else {
			cpuAll = false
		}
		if q, ok := c.Resources.Limits[corev1.ResourceMemory]; ok && !q.IsZero() {
			memBytes += q.Value()
		} else {
			memAll = false
		}
	}
	for _, c := range pod.Spec.InitContainers {
		if isRestartableInit(c) {
			add(c)
		}
	}
	for _, c := range pod.Spec.Containers {
		add(c)
	}
	if !cpuAll {
		cpuMilli = 0
	}
	if !memAll {
		memBytes = 0
	}
	return cpuMilli, memBytes
}

// containerMemLimit is name's own memory limit from the pod spec, init
// containers included, or 0 when it declares none.
func containerMemLimit(pod *corev1.Pod, name string) int64 {
	for _, list := range [][]corev1.Container{pod.Spec.Containers, pod.Spec.InitContainers} {
		for _, c := range list {
			if c.Name == name {
				return c.Resources.Limits.Memory().Value()
			}
		}
	}
	return 0
}
