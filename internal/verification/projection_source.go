package verification

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/modules"
	"github.com/reoring/go4t/types"
)

// EmitProjection maps stable, reachable detail BFS IDs to class IDs. Raw
// model values never enter this optional library. Out-of-domain IDs map to
// -1, never to a class. Bound code generation separately from finite search.
func EmitProjection(ctx context.Context, classes []int) ([]byte, error) {
	if len(classes) == 0 || len(classes) > 4096 {
		return nil, errors.New("projection source requires 1..4096 detail IDs")
	}
	var b strings.Builder
	b.WriteString("package projection\n\n// Detail IDs use the original model's BFS order. -1 denotes an unknown ID.\nfunc project(id Int) Int {\n")
	fmt.Fprintf(&b, "  if id < 0 || id >= %d { -1 } else {\n", len(classes))
	var emit func(int, int, string)
	emit = func(lo, hi int, pad string) {
		if hi-lo == 1 {
			fmt.Fprintf(&b, "%s%d\n", pad, classes[lo])
			return
		}
		mid := lo + (hi-lo)/2
		fmt.Fprintf(&b, "%sif id < %d {\n", pad, mid)
		emit(lo, mid, pad+"  ")
		fmt.Fprintf(&b, "%s} else {\n", pad)
		emit(mid, hi, pad+"  ")
		fmt.Fprintf(&b, "%s}\n", pad)
	}
	emit(0, len(classes), "    ")
	b.WriteString("  }\n}\n")
	source := []byte(b.String())
	module, err := driver.PrepareBuildModule("")
	if err != nil {
		return nil, err
	}
	defer module.Close()
	path := filepath.Join(module.Dir, "projection.gt")
	if err := driver.WriteNew(path, source); err != nil {
		return nil, err
	}
	files, err := modules.Load([]string{path})
	if err != nil {
		return nil, err
	}
	prog, err := types.Check(files)
	if err != nil {
		return nil, err
	}
	if failures := laws.CheckProgram(prog); len(failures) != 0 {
		return nil, failures[0]
	}
	pkg, err := generate(module, prog)
	if err != nil {
		return nil, err
	}
	fn, err := pkg.Exports.Function("project")
	if err != nil {
		return nil, err
	}
	err = module.Build(ctx, fmt.Sprintf(`package main
import ("encoding/json"; "os"; m "go4trun/candidate")
func main(){
 var ids []int64
 if err:=json.NewDecoder(os.Stdin).Decode(&ids);err!=nil{panic(err)}
 ok:=m.%[1]s(-1)==-1 && m.%[1]s(int64(len(ids)))==-1
 for i,id:=range ids {if m.%[1]s(int64(i))!=id {ok=false; break}}
 if err:=json.NewEncoder(os.Stdout).Encode(ok);err!=nil{panic(err)}
}`, fn))
	if err != nil {
		return nil, err
	}
	input, err := json.Marshal(classes)
	if err != nil {
		return nil, err
	}
	var ok bool
	if err := module.RunJSON(ctx, 30*time.Second, input, &ok); err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("compiled projection differs from verified class map")
	}
	return source, nil
}
