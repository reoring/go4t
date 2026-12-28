package recipe

import (
	"fmt"
	"go/token"
	"go/types"
	"path"
	"reflect"
	"strings"

	"github.com/reoring/go4t/ast"
)

const (
	kubeMetaPath  = "k8s.io/apimachinery/pkg/apis/meta/v1"
	kubeTypesPath = "k8s.io/apimachinery/pkg/types"
)

type webAPI struct{ path, name string }

type webBinding struct {
	pkg                               string
	pos                               ast.Pos
	primary, database                 webAPI
	suspended, databaseRef, secretRef string
	image, config, replicas, port     string
	conditions                        string
}

// parseControllerInput has already checked the package and declarations.
func parseWebBinding(file *ast.File) (webBinding, error) {
	b := webBinding{pkg: file.Package}
	seen := make(map[string]ast.Pos)
	for _, comment := range file.Comments {
		text := strings.TrimSpace(strings.TrimPrefix(comment.Text, "//"))
		if !strings.HasPrefix(text, "go4t:") {
			continue
		}
		parts := strings.Fields(text)
		key, args := parts[0], parts[1:]
		if comment.Trailing {
			return b, fmt.Errorf("%s: //%s must be on its own line", comment.Pos, key)
		}
		if prev, ok := seen[key]; ok {
			return b, fmt.Errorf("%s: duplicate //%s (first at %s)", comment.Pos, key, prev)
		}
		seen[key] = comment.Pos
		var selectors []*string
		switch key {
		case "go4t:web-application-v1":
			if len(args) != 2 {
				return b, fmt.Errorf("%s: expected //%s IMPORT.Primary IMPORT.Database", comment.Pos, key)
			}
			b.pos = comment.Pos
			var err error
			b.primary, err = parseWebAPI(args[0])
			if err != nil {
				return b, fmt.Errorf("%s: primary: %w", b.pos, err)
			}
			b.database, err = parseWebAPI(args[1])
			if err != nil {
				return b, fmt.Errorf("%s: database: %w", b.pos, err)
			}
			if b.primary == b.database {
				return b, fmt.Errorf("%s: primary and database must be distinct types", b.pos)
			}
			continue
		case "go4t:inputs":
			selectors = []*string{&b.suspended, &b.databaseRef, &b.secretRef}
		case "go4t:workload":
			selectors = []*string{&b.image, &b.config, &b.replicas, &b.port}
		case "go4t:ready":
			selectors = []*string{&b.conditions}
		default:
			return b, fmt.Errorf("%s: unknown WebApplication directive //%s", comment.Pos, key)
		}
		if len(args) != len(selectors) {
			return b, fmt.Errorf("%s: //%s expects %d field paths", comment.Pos, key, len(selectors))
		}
		for i, selector := range args {
			for _, part := range strings.Split(selector, ".") {
				if !token.IsIdentifier(part) || !token.IsExported(part) {
					return b, fmt.Errorf("%s: expected exported Go field path, got %q", comment.Pos, selector)
				}
			}
			*selectors[i] = selector
		}
	}
	for _, key := range []string{"go4t:web-application-v1", "go4t:inputs", "go4t:workload", "go4t:ready"} {
		if _, ok := seen[key]; !ok {
			return b, fmt.Errorf("missing //%s binding", key)
		}
	}
	if !strings.HasPrefix(b.conditions, "Status.") {
		return b, fmt.Errorf("%s: //go4t:ready requires a field under Status", seen["go4t:ready"])
	}
	return b, nil
}

func parseWebAPI(s string) (webAPI, error) {
	dot := strings.LastIndexByte(s, '.')
	if dot > 0 {
		pkg, name := s[:dot], s[dot+1:]
		if importPath.MatchString(pkg) && path.Clean(pkg) == pkg && !strings.Contains(s, "..") &&
			!strings.Contains(pkg, "./") && token.IsIdentifier(name) && token.IsExported(name) {
			return webAPI{pkg, name}, nil
		}
	}
	return webAPI{}, fmt.Errorf("expected Go import path and exported type, got %q", s)
}

func (b webBinding) checkAPI(loader types.Importer) error {
	resolve := func(t webAPI, role string) (*types.TypeName, error) {
		pkg, err := loader.Import(t.path)
		if err != nil {
			return nil, err
		}
		return apiType(pkg, t.name, role)
	}
	primary, err := resolve(b.primary, "primary")
	if err != nil {
		return err
	}
	database, err := resolve(b.database, "database")
	if err != nil {
		return err
	}
	if types.Identical(primary.Type(), database.Type()) {
		return fmt.Errorf("primary and database must be distinct types")
	}
	uid, err := resolve(webAPI{kubeTypesPath, "UID"}, "UID")
	if err != nil {
		return err
	}
	condition, err := resolve(webAPI{kubeMetaPath, "Condition"}, "condition")
	if err != nil {
		return err
	}
	conditions := types.NewSlice(condition.Type())
	for _, field := range []struct {
		path string
		want types.Type
	}{
		{b.suspended, types.Typ[types.Bool]},
		{b.image, types.Typ[types.String]},
		{b.config, types.Typ[types.String]},
		{b.replicas, types.Typ[types.Int32]},
		{b.port, types.Typ[types.Int32]},
	} {
		if err := checkField(primary, field.path, field.want); err != nil {
			return err
		}
	}
	for _, ref := range []string{b.databaseRef, b.secretRef} {
		if err := checkField(primary, ref+".Name", types.Typ[types.String]); err != nil {
			return err
		}
		// Go also permits lossy conversions (e.g. int to string). Check the
		// exact types before allowing the adapter's explicit UID conversion.
		if err := checkField(primary, ref+".UID", types.Typ[types.String], uid.Type()); err != nil {
			return err
		}
	}
	if err := checkStatus(primary, b.conditions, conditions); err != nil {
		return err
	}
	return checkStatus(database, "Status.Conditions", conditions)
}

// A /status patch cannot publish a condition through an ignored field.
// Inspect the full Go index, including any promoted anonymous fields.
func checkStatus(root *types.TypeName, path string, conditions types.Type) error {
	validate := func(t types.Type, index []int) error {
		outer := t == root.Type()
		for j, i := range index {
			s := t.Underlying().(*types.Struct)
			f := s.Field(i)
			key, _, _ := strings.Cut(reflect.StructTag(s.Tag(i)).Get("json"), ",")
			if key == "-" {
				return fmt.Errorf("field %s is excluded from JSON", f.Name())
			}
			if outer && key != "" && (j != len(index)-1 || key != "status") {
				return fmt.Errorf("field %s does not project to status", f.Name())
			}
			t = f.Type()
		}
		return nil
	}
	return checkPath(root, path, validate, conditions)
}
