package webapp

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	ownerLabel   = "go4t.dev/owner"
	configDigest = "go4t.dev/config-digest"
	portName     = "http"
)

// An existing projection is current exactly when there are no owned edits.
// The object is the observed instance for a repair, the desired one for create.
type projection struct {
	state  Child
	object client.Object
	edits  []fieldEdit
}

func createChild(t Target, obj client.Object) projection {
	obj.SetNamespace(t.Key.Namespace)
	obj.SetName(t.Key.Name)
	obj.SetOwnerReferences([]metav1.OwnerReference{*t.Owner.DeepCopy()})
	return projection{state: Absent, object: obj}
}

func existingChild(t Target, obj client.Object) projection {
	ref := metav1.GetControllerOfNoCopy(obj)
	if ref == nil || ref.UID != t.Owner.UID || ref.Name != t.Owner.Name ||
		ref.Kind != t.Owner.Kind || ref.APIVersion != t.Owner.APIVersion {
		return projection{state: Blocked}
	}
	if !obj.GetDeletionTimestamp().IsZero() {
		return projection{state: Terminating}
	}
	return projection{state: Current, object: obj}
}

func selector(t Target) map[string]string {
	return map[string]string{ownerLabel: string(t.Owner.UID)}
}

func matchesSelector(labels map[string]string, t Target) bool {
	return len(labels) == 1 && labels[ownerLabel] == string(t.Owner.UID)
}

type fieldEdit struct {
	Op    string `json:"op"`
	Path  string `json:"path"`
	Value any    `json:"value"`
}

func listPath(path string, index int) string {
	return path + "/" + strconv.Itoa(index)
}

// Resolve list keys against the snapshot and edit individual fields at those
// indices. The two tests fence every index, including against list reordering.
func (p *projection) add(path string, value any) {
	edit := fieldEdit{"add", path, value}
	if len(p.edits) == 0 {
		p.state = Drifted
		p.edits = []fieldEdit{
			{"test", "/metadata/uid", p.object.GetUID()},
			{"test", "/metadata/resourceVersion", p.object.GetResourceVersion()},
			edit,
		}
		return
	}
	p.edits = append(p.edits, edit)
}

func (p *projection) setKey(path string, fields map[string]string, key, value string) {
	if got, ok := fields[key]; ok && got == value {
		return
	}
	if len(fields) == 0 {
		p.add(path, map[string]string{key: value})
	} else {
		p.add(path+"/"+strings.ReplaceAll(key, "/", "~1"), value)
	}
}

func (p *projection) appendItem(path string, length int, item any) {
	if length == 0 {
		p.add(path, []any{item})
	} else {
		p.add(path+"/-", item)
	}
}

func (p *projection) apply(ctx context.Context, c client.Client) error {
	if p.state == Absent {
		return c.Create(ctx, p.object)
	}
	if p.object.GetUID() == "" || p.object.GetResourceVersion() == "" {
		return fmt.Errorf("missing UID or resourceVersion for %T", p.object)
	}
	body, err := json.Marshal(p.edits)
	if err != nil {
		return err
	}
	return c.Patch(ctx, p.object, client.RawPatch(types.JSONPatchType, body))
}
