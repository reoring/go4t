package webapp

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func (b Binding[P, D]) publish(ctx context.Context, c client.Client, primary P, before int) error {
	change, err := b.readyOperation(ctx, c, primary, before)
	if err != nil {
		return err
	}
	// The CR status strategy restores metadata from storage. Test identity
	// explicitly instead of relying on a merge patch to change an immutable UID.
	body, err := json.Marshal([]fieldEdit{
		{"test", "/metadata/uid", primary.GetUID()},
		{"test", "/metadata/resourceVersion", primary.GetResourceVersion()},
		change,
	})
	if err != nil {
		return err
	}
	return c.Status().Patch(ctx, primary, client.RawPatch(types.JSONPatchType, body))
}

func (b Binding[P, D]) readyOperation(ctx context.Context, c client.Client, primary P, before int) (fieldEdit, error) {
	keys, err := b.conditionsPath()
	if err != nil {
		return fieldEdit{}, err
	}
	conditions := *b.Conditions(primary)
	if before == 0 {
		return initialConditions(ctx, c, primary, keys, conditions)
	}
	path := pointer(keys)
	if len(conditions) > before {
		return fieldEdit{"add", path + "/-", conditions[before]}, nil
	}
	for i := range conditions {
		if conditions[i].Type == "Ready" {
			return fieldEdit{"replace", path + "/" + strconv.Itoa(i), conditions[i]}, nil
		}
	}
	return fieldEdit{}, fmt.Errorf("missing Ready condition")
}

func pointer(keys []string) string {
	var path strings.Builder
	for _, key := range keys {
		path.WriteByte('/')
		path.WriteString(strings.ReplaceAll(strings.ReplaceAll(key, "~", "~0"), "/", "~1"))
	}
	return path.String()
}

// JSON Patch cannot add through a missing parent. Only on first publication,
// distinguish an absent status from one containing fields unknown to this Go
// type. The patch still tests the UID and RV of the original observation.
func initialConditions(ctx context.Context, c client.Client, primary client.Object, keys []string, conditions []metav1.Condition) (fieldEdit, error) {
	gvk, err := c.GroupVersionKindFor(primary)
	if err != nil {
		return fieldEdit{}, err
	}
	raw := &unstructured.Unstructured{}
	raw.SetGroupVersionKind(gvk)
	if err := c.Get(ctx, client.ObjectKeyFromObject(primary), raw); err != nil {
		return fieldEdit{}, err
	}
	if raw.GetUID() != primary.GetUID() || raw.GetResourceVersion() != primary.GetResourceVersion() {
		return fieldEdit{}, fmt.Errorf("primary changed while initializing Ready")
	}
	parent := raw.Object
	for i, key := range keys[:len(keys)-1] {
		child := parent[key]
		if child == nil {
			var value any = conditions
			for j := len(keys) - 1; j > i; j-- {
				value = map[string]any{keys[j]: value}
			}
			return fieldEdit{"add", pointer(keys[:i+1]), value}, nil
		}
		var ok bool
		if parent, ok = child.(map[string]any); !ok {
			return fieldEdit{}, fmt.Errorf("expected object at %s", pointer(keys[:i+1]))
		}
	}
	if child := parent[keys[len(keys)-1]]; child != nil {
		if list, ok := child.([]any); !ok || len(list) != 0 {
			return fieldEdit{}, fmt.Errorf("observed conditions disagree with serialized status")
		}
	}
	return fieldEdit{"add", pointer(keys), conditions}, nil
}

// Ask the typed JSON encoder for the one field changed on a new object.
func (b Binding[P, D]) conditionsPath() ([]string, error) {
	probe := b.NewPrimary()
	*b.Conditions(probe) = []metav1.Condition{{Type: "Ready"}}
	data, err := client.MergeFrom(b.NewPrimary()).Data(probe)
	if err != nil {
		return nil, err
	}
	var delta struct {
		Status any `json:"status"`
	}
	if err := json.Unmarshal(data, &delta); err != nil {
		return nil, err
	}
	path := []string{"status"}
	for {
		if _, ok := delta.Status.([]any); ok {
			return path, nil
		}
		fields, ok := delta.Status.(map[string]any)
		if !ok || len(fields) != 1 {
			return nil, fmt.Errorf("expected one conditions field under status")
		}
		for key, value := range fields {
			path = append(path, key)
			delta.Status = value
		}
	}
}
