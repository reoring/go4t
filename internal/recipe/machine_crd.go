package recipe

import (
	"encoding/json"
	"slices"
	"strings"
)

// Both publication and compatibility pin the very same serialized schema.
func (b machineBinding) crdBytes(states []string) ([]byte, error) {
	data, err := json.MarshalIndent(b.crd(states), "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// JSON is a YAML subset. Keep Kubernetes dependencies in the consuming
// module and derive admission and replay from the same validated binding.
func (b machineBinding) crd(states []string) map[string]any {
	type fields = map[string]any
	codes := make([]string, 0, len(b.Events))
	for _, code := range b.Events {
		codes = append(codes, code)
	}
	slices.Sort(codes)
	events := fields{
		"type": "string", "maxLength": machineLimit, "pattern": "^[" + strings.Join(codes, "") + "]*$",
		"x-kubernetes-validations": []fields{{"rule": "self.startsWith(oldSelf)", "message": "events are append-only"}},
	}
	inputs := fields{"events": events}
	required := []string{"events"}
	properties := fields{}
	version := fields{"name": machineVersion, "served": true, "storage": true}
	if b.ConfigMap == nil {
		version["subresources"] = fields{"status": fields{}}
		properties["status"] = fields{"type": "object", "properties": fields{"phase": fields{"type": "string", "enum": states}}}
	} else {
		required = append(required, "value")
		inputs["value"] = fields{"type": "string"}
	}
	properties["spec"] = fields{"type": "object", "required": required, "properties": inputs}
	version["schema"] = fields{"openAPIV3Schema": fields{"type": "object", "required": []string{"spec"}, "properties": properties}}
	return fields{
		"apiVersion": "apiextensions.k8s.io/v1", "kind": "CustomResourceDefinition",
		"metadata": fields{"name": b.Plural + "." + machineGroup},
		"spec": fields{"group": machineGroup, "scope": "Namespaced",
			"names":    fields{"kind": b.Kind, "plural": b.Plural, "singular": strings.ToLower(b.Kind)},
			"versions": []fields{version}},
	}
}
