package recipe

import (
	"fmt"
	"go/format"

	"github.com/reoring/go4t/codegen"
)

func (b webBinding) connect(pkg codegen.GeneratedPackage) error {
	return connectGo(pkg, b.pkg, b)
}

func (b webBinding) adapter(exports codegen.ExportTable) ([]byte, error) {
	decide, err := exports.Function("decide")
	if err != nil {
		return nil, err
	}
	// Intent collides with the Intent type. It remains a public export but
	// only the checked planner calls it, never the controller adapter.
	if _, err := exports.Function("intent"); err != nil {
		return nil, err
	}
	imports := fmt.Sprintf(`api %q
 webapp "github.com/reoring/go4t/controller/webapp"
 metav1 %q
 types %q`, b.primary.path, kubeMetaPath, kubeTypesPath)
	dbAlias := "api"
	if b.database.path != b.primary.path {
		dbAlias = "dbapi"
		imports += fmt.Sprintf("\n dbapi %q", b.database.path)
	}
	src := reconciler(b.pkg, imports)
	fmt.Fprintf(src, `var binding = webapp.Binding[*%[1]s, *%[2]s]{
 NewPrimary: func() *%[1]s { return new(%[1]s) },
 NewDatabase: func() *%[2]s { return new(%[2]s) },
 Conditions: func(p *%[1]s) *[]metav1.Condition { return &p.%[3]s },
 DatabaseConditions: func(d *%[2]s) []metav1.Condition { return d.Status.Conditions },
 Decide: choose,
 Project: func(p *%[1]s) webapp.Spec {
  return webapp.Spec{
`, "api."+b.primary.name, dbAlias+"."+b.database.name, b.conditions)
	fmt.Fprintf(src, `   Suspended: p.%[1]s,
   Database: webapp.Reference{Name: p.%[2]s.Name, UID: types.UID(p.%[2]s.UID)},
   Secret: webapp.Reference{Name: p.%[3]s.Name, UID: types.UID(p.%[3]s.UID)},
`, b.suspended, b.databaseRef, b.secretRef)
	fmt.Fprintf(src, `   Image: p.%s, Config: p.%s, Replicas: p.%s, Port: p.%s,
  }
 },
}
`, b.image, b.config, b.replicas, b.port)

	// Go and go4t declare their enums independently. Use the mirror's
	// constructor identities in both directions, not integer conversions.
	for _, name := range []string{"Dependency", "Child"} {
		fmt.Fprintf(src, "\nfunc as%[1]s(v webapp.%[1]s) %[1]s {\n switch v {\n", name)
		for _, v := range exports.Variants[name] {
			fmt.Fprintf(src, "case webapp.%s: return %s\n", v.Source, v.Name)
		}
		fmt.Fprintf(src, "}\npanic(\"invalid %s observation\")\n}\n", name)
	}
	fmt.Fprintf(src, `
func choose(f webapp.Facts) webapp.Decision {
 d := %s(Facts{
  Deleting: f.Deleting, Valid: f.Valid, Suspended: f.Suspended,
  Database: asDependency(f.Database), Secret: asDependency(f.Secret),
  ConfigMap: asChild(f.ConfigMap), Deployment: asChild(f.Deployment), Service: asChild(f.Service),
  Available: f.Available, StatusChanged: f.StatusChanged,
 })
 var result webapp.Decision
 switch d.Action {
`, decide)
	for _, v := range exports.Variants["Action"] {
		fmt.Fprintf(src, "case %s: result.Action = webapp.%s\n", v.Name, v.Source)
	}
	src.WriteString("default: panic(\"invalid generated action\")\n}\nswitch d.Health {\n")
	for _, v := range exports.Variants["Health"] {
		var status string
		switch v.Source {
		case "Healthy":
			status = "ConditionTrue"
		case "Unhealthy":
			status = "ConditionFalse"
		case "Indeterminate":
			status = "ConditionUnknown"
		default:
			return nil, fmt.Errorf("unknown generated health %q", v.Source)
		}
		fmt.Fprintf(src, "case %s: result.Status = metav1.%s\n", v.Name, status)
	}
	src.WriteString("default: panic(\"invalid generated health\")\n}\nswitch d.Reason {\n")
	for _, v := range exports.Variants["Reason"] {
		reason := v.Source
		if reason == "NoReason" {
			reason = ""
		}
		fmt.Fprintf(src, "case %s: result.Reason = %q\n", v.Name, reason)
	}
	src.WriteString("default: panic(\"invalid generated reason\")\n}\nreturn result\n}\n")
	return format.Source([]byte(src.String()))
}
