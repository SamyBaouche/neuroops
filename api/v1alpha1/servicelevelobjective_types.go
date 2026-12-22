/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// ServiceLevelObjectiveSpec describes an availability SLO as two Prometheus
// counters: failed events and all events.
type ServiceLevelObjectiveSpec struct {
	// service is the name used in alert labels and summaries.
	// +kubebuilder:validation:MinLength=1
	// +required
	Service string `json:"service"`

	// objective is the target share of good events, in percent, e.g. "99.5".
	// A string, because CRDs cannot hold floats portably.
	// +kubebuilder:validation:Pattern=`^[0-9]{1,2}(\.[0-9]{1,3})?$`
	// +required
	Objective string `json:"objective"`

	// window is the SLO period. The burn-rate thresholds follow the Google SRE
	// workbook, which defines them for a period of about 30 days.
	// +kubebuilder:validation:Enum="28d";"30d"
	// +kubebuilder:default="30d"
	// +optional
	Window string `json:"window,omitempty"`

	// errorQuery selects the counter of failed events, without rate(), e.g.
	// http_requests_total{job="api",code=~"5.."}.
	// +kubebuilder:validation:MinLength=1
	// +required
	ErrorQuery string `json:"errorQuery"`

	// totalQuery selects the counter of all events, without rate(), e.g.
	// http_requests_total{job="api"}.
	// +kubebuilder:validation:MinLength=1
	// +required
	TotalQuery string `json:"totalQuery"`

	// alertLabels are added to both alerts, e.g. team: payments.
	// +optional
	AlertLabels map[string]string `json:"alertLabels,omitempty"`

	// ruleLabels are added to the generated PrometheusRule, e.g.
	// release: kube-prometheus-stack, so the Prometheus instance selects it.
	// +optional
	RuleLabels map[string]string `json:"ruleLabels,omitempty"`
}

// ServiceLevelObjectiveStatus reports the generated rules.
type ServiceLevelObjectiveStatus struct {
	// observedGeneration is the spec generation the rules were built from.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// ruleName is the PrometheusRule NeuroOps manages for this SLO.
	// +optional
	RuleName string `json:"ruleName,omitempty"`

	// errorBudget is the allowed share of failed events, e.g. "0.5%".
	// +optional
	ErrorBudget string `json:"errorBudget,omitempty"`

	// conditions: Ready is True once the PrometheusRule is in place.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=slo
// +kubebuilder:printcolumn:name="Service",type=string,JSONPath=`.spec.service`
// +kubebuilder:printcolumn:name="Objective",type=string,JSONPath=`.spec.objective`
// +kubebuilder:printcolumn:name="Window",type=string,JSONPath=`.spec.window`
// +kubebuilder:printcolumn:name="Budget",type=string,JSONPath=`.status.errorBudget`
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`

// ServiceLevelObjective is an availability SLO. NeuroOps turns it into
// multi-window, multi-burn-rate Prometheus alerts.
type ServiceLevelObjective struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the SLO
	// +required
	Spec ServiceLevelObjectiveSpec `json:"spec"`

	// status reports the generated rules
	// +optional
	Status ServiceLevelObjectiveStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// ServiceLevelObjectiveList contains a list of ServiceLevelObjective
type ServiceLevelObjectiveList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []ServiceLevelObjective `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &ServiceLevelObjective{}, &ServiceLevelObjectiveList{})
		return nil
	})
}
