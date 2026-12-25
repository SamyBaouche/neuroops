package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/SamyBaouche/neuroops/pkg/ai"
	"github.com/SamyBaouche/neuroops/pkg/remediator"
	"github.com/SamyBaouche/neuroops/pkg/remediators/rollout"
)

const maxContextEvents = 10

// incidentContext gathers what an engineer would look at first: the container's
// state, its configuration, what the last rollout changed, recent warnings and
// the last log lines. What cannot be read is left out.
func (r *PodWatcher) incidentContext(ctx context.Context, pod *corev1.Pod, plan *remediator.Plan) ai.Incident {
	log := logf.FromContext(ctx)
	f := plan.Finding
	container := containerNamed(pod.Spec.Containers, f.Container)
	settings := flatten(container)

	in := ai.Incident{
		Namespace: f.Workload.Namespace, Workload: f.Workload.String(), Container: container.Name,
		Reason: f.Reason, RuleResult: plan.Summary + plan.RefusedReason,
		Status: containerState(pod, container.Name), LastChange: "none",
		Editable: editable(settings),
	}
	if spec, err := json.Marshal(settings); err == nil {
		in.Spec = string(spec)
	}

	revisions, err := rollout.Revisions(ctx, r.Client, f.Workload.Namespace, f.Workload.Name)
	if err != nil {
		log.Error(err, "Could not read the revisions for the AI advisor")
	}
	for i, rs := range revisions {
		c := containerNamed(rs.Spec.Template.Spec.Containers, container.Name)
		if _, tag := remediator.SplitImage(c.Image); tag != "" && !slices.Contains(in.KnownTags, tag) {
			in.KnownTags = append(in.KnownTags, tag)
		}
		if i == 1 {
			newest := containerNamed(revisions[0].Spec.Template.Spec.Containers, container.Name)
			if d := diff(flatten(c), flatten(newest)); d != "" {
				in.LastChange = d
			}
		}
	}
	in.Events = r.podWarnings(ctx, pod)
	in.Logs = r.containerLogs(ctx, pod, container.Name)
	return in
}

// failingPod returns a pod of the newest revision when a rollout is stuck. The
// watcher may have come from a pod of the previous revision, which is healthy
// and still has the old settings: the fix would look like no change at all.
func (r *PodWatcher) failingPod(ctx context.Context, pod *corev1.Pod, f *remediator.Finding) *corev1.Pod {
	if f.Remediator != rollout.Name {
		return pod
	}
	log := logf.FromContext(ctx)
	revisions, err := rollout.Revisions(ctx, r.Client, f.Workload.Namespace, f.Workload.Name)
	if err != nil || len(revisions) == 0 {
		log.Info("Could not find the newest revision for the AI advisor", "workload", f.Workload.String())
		return pod
	}
	newest := revisions[0]
	ofNewest := func(p *corev1.Pod) bool {
		return slices.ContainsFunc(p.OwnerReferences, func(ref metav1.OwnerReference) bool {
			return ref.Kind == "ReplicaSet" && ref.Name == newest.Name
		})
	}
	if ofNewest(pod) {
		return pod
	}
	var pods corev1.PodList
	if err := r.List(ctx, &pods, client.InNamespace(f.Workload.Namespace)); err != nil {
		log.Error(err, "Could not list the pods for the AI advisor")
	}
	for i := range pods.Items {
		if ofNewest(&pods.Items[i]) {
			return &pods.Items[i]
		}
	}
	// No pod at all, for example refused at admission. The events of the
	// ReplicaSet say why, so the lookup by name uses its name.
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: newest.Namespace, Name: newest.Name},
		Spec:       newest.Spec.Template.Spec,
	}
}

// podWarnings lists the pod's recent warnings with the uncached reader: events
// are too many to keep in memory for this.
func (r *PodWatcher) podWarnings(ctx context.Context, pod *corev1.Pod) []string {
	if r.SecretReader == nil {
		return nil
	}
	var list corev1.EventList
	err := r.SecretReader.List(ctx, &list, client.InNamespace(pod.Namespace),
		client.MatchingFields{"involvedObject.name": pod.Name})
	if err != nil {
		logf.FromContext(ctx).Error(err, "Could not read the events for the AI advisor")
		return nil
	}
	slices.SortFunc(list.Items, func(a, b corev1.Event) int { return a.LastTimestamp.Compare(b.LastTimestamp.Time) })
	var out []string
	for _, e := range list.Items {
		if e.Type == corev1.EventTypeWarning && !strings.HasPrefix(e.Reason, "NeuroOps") {
			out = append(out, fmt.Sprintf("%s: %s (x%d)", e.Reason, e.Message, max(e.Count, 1)))
		}
	}
	return out[max(0, len(out)-maxContextEvents):]
}

// containerLogs prefers the crashed instance's log, which holds the error.
func (r *PodWatcher) containerLogs(ctx context.Context, pod *corev1.Pod, container string) string {
	if r.Logs == nil {
		return ""
	}
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.Name != container || cs.RestartCount == 0 {
			continue
		}
		if text, err := r.Logs.Logs(ctx, pod.Namespace, pod.Name, container, true); err == nil && text != "" {
			return text
		}
	}
	text, err := r.Logs.Logs(ctx, pod.Namespace, pod.Name, container, false)
	if err != nil {
		// Normal for a container that never started.
		logf.FromContext(ctx).V(1).Info("Could not read the logs for the AI advisor", "error", err.Error())
		return ""
	}
	return text
}

func containerNamed(containers []corev1.Container, name string) corev1.Container {
	for _, c := range containers {
		if c.Name == name {
			return c
		}
	}
	if len(containers) > 0 {
		return containers[0]
	}
	return corev1.Container{}
}

func containerState(pod *corev1.Pod, container string) string {
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.Name != container {
			continue
		}
		parts := []string{fmt.Sprintf("ready: %t; restarts: %d", cs.Ready, cs.RestartCount)}
		if w := cs.State.Waiting; w != nil {
			parts = append(parts, strings.TrimSuffix("waiting: "+w.Reason+": "+w.Message, ": "))
		}
		if cs.State.Running != nil {
			parts = append(parts, "running")
		}
		if t := cs.LastTerminationState.Terminated; t != nil {
			parts = append(parts, fmt.Sprintf("last exit: %s (exit %d) %s", t.Reason, t.ExitCode, t.Message))
		}
		return strings.Join(parts, "; ")
	}
	return "no container status, pod phase " + string(pod.Status.Phase)
}

// flatten turns the settings that matter for a diagnosis into key=value pairs,
// named like the Helm values. Values of sensitive variables are never read.
func flatten(c corev1.Container) map[string]string {
	out := map[string]string{}
	repo, tag := remediator.SplitImage(c.Image)
	out["image.repository"], out["image.tag"] = repo, tag
	if len(c.Command) > 0 {
		out["command"] = strings.Join(c.Command, " ")
	}
	if len(c.Args) > 0 {
		out["args"] = strings.Join(c.Args, " ")
	}
	for name, q := range c.Resources.Requests {
		out["resources.requests."+string(name)] = q.String()
	}
	for name, q := range c.Resources.Limits {
		out["resources.limits."+string(name)] = q.String()
	}
	flattenProbe(out, "readinessProbe", c.ReadinessProbe)
	flattenProbe(out, "livenessProbe", c.LivenessProbe)
	for _, e := range c.Env {
		key := "env " + e.Name
		switch {
		case e.ValueFrom != nil && e.ValueFrom.SecretKeyRef != nil:
			out[key] = fmt.Sprintf("from secret %s key %s", e.ValueFrom.SecretKeyRef.Name, e.ValueFrom.SecretKeyRef.Key)
		case e.ValueFrom != nil && e.ValueFrom.ConfigMapKeyRef != nil:
			ref := e.ValueFrom.ConfigMapKeyRef
			out[key] = fmt.Sprintf("from configmap %s key %s", ref.Name, ref.Key)
		case e.ValueFrom != nil:
			out[key] = "from a field reference"
		case ai.SensitiveName(e.Name):
			out[key] = "(value hidden)"
		default:
			out[key] = e.Value
		}
	}
	for _, e := range c.EnvFrom {
		if e.SecretRef != nil {
			out["envFrom secret "+e.SecretRef.Name] = "all keys"
		}
		if e.ConfigMapRef != nil {
			out["envFrom configmap "+e.ConfigMapRef.Name] = "all keys"
		}
	}
	return out
}

func flattenProbe(out map[string]string, name string, p *corev1.Probe) {
	if p == nil {
		return
	}
	if p.HTTPGet != nil {
		out[name+".httpGet.path"], out[name+".httpGet.port"] = p.HTTPGet.Path, p.HTTPGet.Port.String()
	}
	for key, v := range map[string]int32{
		"initialDelaySeconds": p.InitialDelaySeconds, "periodSeconds": p.PeriodSeconds,
		"timeoutSeconds": p.TimeoutSeconds, "failureThreshold": p.FailureThreshold,
	} {
		if v > 0 {
			out[name+"."+key] = strconv.Itoa(int(v))
		}
	}
}

// editable keeps the settings a one-line values edit can change safely.
func editable(settings map[string]string) map[string]string {
	out := map[string]string{}
	for key, value := range settings {
		if value != "" && (key == "image.tag" || strings.HasPrefix(key, "resources.") ||
			strings.HasPrefix(key, "readinessProbe.") || strings.HasPrefix(key, "livenessProbe.")) {
			out[key] = value
		}
	}
	return out
}

// diff lists what changed between two flattened containers, sorted by key.
func diff(before, after map[string]string) string {
	keys := maps.Clone(before)
	maps.Copy(keys, after)
	var b strings.Builder
	for _, k := range slices.Sorted(maps.Keys(keys)) {
		old, had := before[k]
		cur, has := after[k]
		if had == has && old == cur {
			continue
		}
		if had {
			fmt.Fprintf(&b, "- %s: %q\n", k, old)
		}
		if has {
			fmt.Fprintf(&b, "+ %s: %q\n", k, cur)
		}
	}
	return strings.TrimSpace(b.String())
}
