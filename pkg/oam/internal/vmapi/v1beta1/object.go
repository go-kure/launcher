package v1beta1

import (
	"encoding/json"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// GroupVersion is the API group and version of the kinds of this package.
const GroupVersion = "operator.victoriametrics.com/v1beta1"

// VMSingle is the object of the operator's VMSingle kind: its identity, its
// metadata and the spec. The operator's own type carries a status too, which
// launcher never writes.
type VMSingle struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              VMSingleSpec `json:"spec,omitempty"`
}

// DeepCopyObject implements runtime.Object, by the JSON the type encodes: the
// types are copied from the operator without its generated deep copies.
func (in *VMSingle) DeepCopyObject() runtime.Object {
	if in == nil {
		return nil
	}
	return deepCopyJSON(in, new(VMSingle))
}

// DeepCopySpec returns a copy of the spec that shares nothing with it.
func (in *VMSingleSpec) DeepCopySpec() *VMSingleSpec {
	if in == nil {
		return nil
	}
	return deepCopyJSON(in, new(VMSingleSpec))
}

// deepCopyJSON copies from into to through its JSON form and returns to. A
// value decoded from JSON encodes again, so an error here is a defect in a type.
func deepCopyJSON[T any](from, to *T) *T {
	raw, err := json.Marshal(from)
	if err != nil {
		panic("vmapi: encode " + err.Error())
	}
	if err := json.Unmarshal(raw, to); err != nil {
		panic("vmapi: decode " + err.Error())
	}
	return to
}
