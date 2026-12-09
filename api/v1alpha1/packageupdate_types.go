package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="Create a new PackageUpdate to run another operation"
type PackageUpdateSpec struct {
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:Pattern="^([a-z0-9]([-a-z0-9.]*[a-z0-9])?)?$"
	NodeName string `json:"nodeName,omitempty"`
	// +kubebuilder:validation:MaxLength=255
	// +kubebuilder:validation:Pattern="^([a-zA-Z0-9][a-zA-Z0-9+._-]*)?$"
	PackageName string `json:"packageName,omitempty"`
}

type PackageUpdateStatus struct {
	Phase   string       `json:"phase,omitempty"`
	Targets []string     `json:"targets,omitempty"`
	PodUID  types.UID    `json:"podUID,omitempty"`
	Nodes   []NodeResult `json:"nodes,omitempty"`
}

type NodeResult struct {
	Name          string `json:"name"`
	PackageResult `json:",inline"`
}

type PackageResult struct {
	Outcome         string `json:"outcome"`
	ExitCode        int    `json:"exitCode"`
	Before          string `json:"before,omitempty"`
	After           string `json:"after,omitempty"`
	Message         string `json:"message,omitempty"`
	RebootRequested bool   `json:"rebootRequested,omitempty"`
	RebootError     string `json:"rebootError,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=pu
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=".status.phase"
// +kubebuilder:printcolumn:name="Node",type=string,JSONPath=".spec.nodeName"
// +kubebuilder:printcolumn:name="Package",type=string,JSONPath=".spec.packageName"

type PackageUpdate struct {
	metav1.TypeMeta `json:",inline"`

	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// +required
	Spec PackageUpdateSpec `json:"spec"`

	// +optional
	Status PackageUpdateStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

type PackageUpdateList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []PackageUpdate `json:"items"`
}
