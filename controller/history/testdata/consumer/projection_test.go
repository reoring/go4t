package consumer_test

import (
	"os"
	"strings"
	"testing"

	config "example.org/consumer/configmap/operator"
	notice "example.org/consumer/notice/operator"
	pub "example.org/consumer/publication/operator"
	ext "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/yaml"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Neither oracle uses the generated transition table. Check the exported
// function and the wire projection on every history of length zero to six.
func TestPublicationTraces(t *testing.T) {
	var checked, latestMisses int
	var visit func(string, pub.State)
	visit = func(trace string, state pub.State) {
		checked++
		want := pub.StateWaiting
		if _, after, approved := strings.Cut(trace, "A"); approved {
			want = pub.StateApproved
			if strings.Contains(after, "P") {
				want = pub.StateLive
			}
		}
		got, err := pub.Project(trace)
		must(t, err)
		if state != want || got != want {
			t.Fatalf("%q: Step=%s Project=%s want=%s", trace, state, got, want)
		}
		if len(trace) > 0 {
			latest, err := pub.Project(trace[len(trace)-1:])
			must(t, err)
			if latest != got {
				latestMisses++
			}
		}
		if len(trace) < 6 {
			visit(trace+"A", pub.Step(state, pub.EventApprove))
			visit(trace+"P", pub.Step(state, pub.EventPublish))
		}
	}
	visit("", pub.Initial())
	t.Logf("%d histories match approval before publication; last event alone loses %d", checked, latestMisses)
	if checked != 127 || latestMisses == 0 {
		t.Fatal("missing trace or negative control")
	}
	for _, trace := range []string{"X", strings.Repeat("A", 65)} {
		if _, err := pub.Project(trace); err == nil {
			t.Fatalf("accepted invalid history %q", trace)
		}
	}
	if got, err := pub.Project(strings.Repeat("A", 63) + "P"); err != nil || got != pub.StateLive {
		t.Fatalf("64-event projection: %v %v", got, err)
	}
}

func TestConfigTraces(t *testing.T) {
	checked := 0
	var visit func(string, config.State)
	visit = func(trace string, state config.State) {
		checked++
		want := config.StatePaused
		if strings.Count(trace, "T")%2 != 0 {
			want = config.StateEnabled
		}
		got, err := config.Project(trace)
		must(t, err)
		if state != want || got != want {
			t.Fatalf("%q: Step=%s Project=%s want=%s", trace, state, got, want)
		}
		if len(trace) < 6 {
			visit(trace+"T", config.Step(state, config.EventToggle))
			visit(trace+"R", config.Step(state, config.EventRefresh))
		}
	}
	visit("", config.Initial())
	if checked != 127 {
		t.Fatalf("checked %d histories, want 127", checked)
	}
	for _, trace := range []string{"A", "Tr", "T!R"} {
		if _, err := config.Project(trace); err == nil {
			t.Fatalf("accepted invalid history %q", trace)
		}
	}
	t.Logf("%d histories match toggle parity", checked)
}

func TestBindings(t *testing.T) {
	const group = "machines.go4t.dev"
	for _, tc := range []struct {
		dir, kind, plural string
		object            *unstructured.Unstructured
	}{
		{"publication", "Publication", "publications", pub.Object()},
		{"configmap", "ConfigDelivery", "configdeliveries", config.Object()},
		{"notice", "Notice", "notices", notice.Object()},
	} {
		if tc.object.GetKind() != tc.kind || tc.object.GetAPIVersion() != group+"/v1" {
			t.Fatalf("%s: unexpected Object GVK %v", tc.dir, tc.object.GroupVersionKind())
		}
		data, err := os.ReadFile(tc.dir + "/crd.yaml")
		must(t, err)
		var crd ext.CustomResourceDefinition
		must(t, yaml.Unmarshal(data, &crd))
		spec := crd.Spec
		if crd.Name != tc.plural+"."+group || spec.Group != group || spec.Scope != ext.NamespaceScoped ||
			spec.Names.Kind != tc.kind || spec.Names.Plural != tc.plural || len(spec.Versions) != 1 ||
			spec.Versions[0].Name != "v1" || !spec.Versions[0].Served || !spec.Versions[0].Storage {
			t.Fatalf("%s: unexpected CRD %s: %+v", tc.dir, crd.Name, spec)
		}
	}
	for trace, want := range map[string]string{"YX": "Approved", "XY": "Live"} {
		if got, err := notice.Project(trace); err != nil || got.String() != want {
			t.Fatalf("Notice.Project(%q) = %v, %v; want %s", trace, got, err, want)
		}
	}
	if _, err := notice.Project("AP"); err == nil {
		t.Fatal("Notice accepted Publication codes")
	}
}
