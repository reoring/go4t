package api

import (
	"slices"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
)

// Reference identifies one instance in the WebApplication's namespace.
type Reference struct {
	Name string    `json:"name"`
	UID  types.UID `json:"uid"`
}

type WebApplicationSpec struct {
	Suspended   bool      `json:"suspended"`
	DatabaseRef Reference `json:"databaseRef"`
	SecretRef   Reference `json:"secretRef"`
	Image       string    `json:"image"`
	Config      string    `json:"config"`
	Replicas    int32     `json:"replicas"`
	Port        int32     `json:"port"`
}

type Status struct {
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

type WebApplication struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              WebApplicationSpec `json:"spec"`
	Status            Status             `json:"status,omitempty"`
}

type WebApplicationList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []WebApplication `json:"items"`
}

type Database struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Status            Status `json:"status,omitempty"`
}

type DatabaseList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Database `json:"items"`
}

func (w *WebApplication) DeepCopyInto(out *WebApplication) {
	*out = *w
	w.ObjectMeta.DeepCopyInto(&out.ObjectMeta)
	out.Status.Conditions = slices.Clone(w.Status.Conditions)
}

func (w *WebApplication) DeepCopyObject() runtime.Object {
	if w == nil {
		return nil
	}
	out := new(WebApplication)
	w.DeepCopyInto(out)
	return out
}

func (l *WebApplicationList) DeepCopyObject() runtime.Object {
	if l == nil {
		return nil
	}
	out := *l
	l.ListMeta.DeepCopyInto(&out.ListMeta)
	if l.Items != nil {
		out.Items = make([]WebApplication, len(l.Items))
		for i := range l.Items {
			l.Items[i].DeepCopyInto(&out.Items[i])
		}
	}
	return &out
}

func (d *Database) DeepCopyInto(out *Database) {
	*out = *d
	d.ObjectMeta.DeepCopyInto(&out.ObjectMeta)
	out.Status.Conditions = slices.Clone(d.Status.Conditions)
}

func (d *Database) DeepCopyObject() runtime.Object {
	if d == nil {
		return nil
	}
	out := new(Database)
	d.DeepCopyInto(out)
	return out
}

func (l *DatabaseList) DeepCopyObject() runtime.Object {
	if l == nil {
		return nil
	}
	out := *l
	l.ListMeta.DeepCopyInto(&out.ListMeta)
	if l.Items != nil {
		out.Items = make([]Database, len(l.Items))
		for i := range l.Items {
			l.Items[i].DeepCopyInto(&out.Items[i])
		}
	}
	return &out
}
