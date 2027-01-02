package architecture

import (
	"bytes"
	"encoding/json"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func repository() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Clean(filepath.Join(filepath.Dir(file), "../.."))
}

// Configuration, persistence and detection have separate dependency boundaries.
// Stable binding/linker paths are checked separately from internal imports.
var dependencies = map[string][]string{
	"buildinfo":         {"protocol"},
	"cli":               {"buildinfo", "ipc", "platform", "protocol", "workspacepath"},
	"core":              {"buildinfo", "filepatch", "hostbundle", "kube", "output", "privacymodel", "protocol", "redact", "risk", "sftptransfer", "sshconfig", "sshconn", "store", "terminal", "workspacepath"},
	"credential":        {"platform"},
	"desktop":           {"buildinfo", "core", "platform", "privacymodel", "protocol", "redact", "sshconn", "store", "update"},
	"filepatch":         {},
	"guardmodel":        {"guardmodel/kernel"},
	"guardmodel/kernel": {},
	"hostbundle":        {},
	"ipc":               {"protocol", "workspacepath"},
	"kube":              {"protocol"},
	"output":            {},
	"platform":          {},
	"privacymodel":      {"protocol", "redact"},
	"protocol":          {},
	"redact":            {"protocol", "privacyconfig"},
	"privacyconfig":     {"protocol"},
	"risk":              {"protocol"},
	"sftptransfer":      {"protocol", "sshconn"},
	"sshconfig":         {},
	"sshconn":           {"protocol"},
	"store":             {"platform", "protocol", "privacyconfig"},
	"terminal":          {"protocol"},
	"update":            {"platform"},
	"workspacepath":     {},
}

func TestDependencyBoundaries(t *testing.T) {
	root := repository()
	err := filepath.WalkDir(filepath.Join(root, "internal"), func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		relative, _ := filepath.Rel(filepath.Join(root, "internal"), filepath.Dir(path))
		owner := filepath.ToSlash(relative)
		allowed, ok := dependencies[owner]
		if !ok {
			t.Errorf("unclassified internal package: %s", owner)
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, spec := range file.Imports {
			imp, _ := strconv.Unquote(spec.Path.Value)
			if target, local := strings.CutPrefix(imp, "wingsh/internal/"); local && !slices.Contains(allowed, target) {
				t.Errorf("%s imports %s outside its dependency boundary", path, target)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func contracts(root string) (map[string]string, error) {
	result := map[string]string{}
	fs := token.NewFileSet()
	for _, pkg := range []string{"core", "desktop", "protocol", "store"} {
		paths, err := filepath.Glob(filepath.Join(root, "internal", pkg, "*.go"))
		if err != nil {
			return nil, err
		}
		for _, path := range paths {
			if strings.HasSuffix(path, "_test.go") {
				continue
			}
			file, err := parser.ParseFile(fs, path, nil, 0)
			if err != nil {
				return nil, err
			}
			add := func(key string, node ast.Node) error {
				var b bytes.Buffer
				if err := format.Node(&b, fs, node); err != nil {
					return err
				}
				result[pkg+":"+key] = b.String()
				return nil
			}
			for _, decl := range file.Decls {
				switch d := decl.(type) {
				case *ast.FuncDecl:
					if !d.Name.IsExported() || (pkg != "core" && pkg != "desktop") {
						continue
					}
					if d.Recv != nil {
						receiver := d.Recv.List[0].Type
						if pointer, ok := receiver.(*ast.StarExpr); ok {
							receiver = pointer.X
						}
						if name, ok := receiver.(*ast.Ident); ok && !name.IsExported() {
							continue
						}
					}
					key := "func "
					if d.Recv != nil {
						var b bytes.Buffer
						if err := format.Node(&b, fs, d.Recv.List[0].Type); err != nil {
							return nil, err
						}
						key += b.String() + "."
					}
					d.Body = nil
					if err := add(key+d.Name.Name, d); err != nil {
						return nil, err
					}
				case *ast.GenDecl:
					for _, spec := range d.Specs {
						if s, ok := spec.(*ast.TypeSpec); ok && s.Name.IsExported() && !slices.Contains([]string{"Core", "Service", "Store"}, s.Name.Name) {
							if err := add("type "+s.Name.Name, s); err != nil {
								return nil, err
							}
						}
					}
				}
			}
		}
	}
	return result, nil
}

func TestPublicContracts(t *testing.T) {
	wantBytes, err := os.ReadFile("testdata/contracts.json")
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]string
	if err := json.Unmarshal(wantBytes, &want); err != nil {
		t.Fatal(err)
	}
	got, err := contracts(repository())
	if err != nil {
		t.Fatal(err)
	}
	for key, value := range want {
		if got[key] != value {
			t.Errorf("public contract changed: %s", key)
		}
	}
	for key := range got {
		if _, ok := want[key]; !ok {
			t.Errorf("new public contract requires review: %s", key)
		}
	}
}

func TestBindingAndLinkerPaths(t *testing.T) {
	root := repository()
	for file, needles := range map[string][]string{
		"frontend/src/api/transport.ts": {"wingsh/internal/desktop.Service.${method}"},
		"tools/build/main.go":           {"wingsh/internal/buildinfo.ID", "wingsh/internal/privacymodel.WorkerSHA", "wingsh/internal/desktop.updateRepository", "wingsh/internal/desktop.updatePublicKey"},
	} {
		data, err := os.ReadFile(filepath.Join(root, file))
		if err != nil {
			t.Fatal(err)
		}
		for _, needle := range needles {
			if !bytes.Contains(data, []byte(needle)) {
				t.Errorf("%s lost stable path %s", file, needle)
			}
		}
	}
}

func TestCoreStateOwnership(t *testing.T) {
	registryOwners := map[string]string{"terminals": "terminal.go", "connections": "connections.go"}
	paths, err := filepath.Glob(filepath.Join(repository(), "internal/core/*.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(node ast.Node) bool {
			// Runtime mutations are narrower than cross-domain reads. In
			// particular, dispatch and exec must submit candidates to jobs.go.
			if a, ok := node.(*ast.AssignStmt); ok {
				for _, lhs := range a.Lhs {
					if field, ok := lhs.(*ast.SelectorExpr); ok && field.Sel.Name == "State" {
						if owner, ok := field.X.(*ast.SelectorExpr); ok && owner.Sel.Name == "job" && filepath.Base(path) != "jobs.go" {
							t.Errorf("%s bypasses job transition ownership", path)
						}
					}
					if index, ok := lhs.(*ast.IndexExpr); ok {
						if registry, ok := index.X.(*ast.SelectorExpr); ok {
							if owner := registryOwners[registry.Sel.Name]; owner != "" && filepath.Base(path) != owner {
								t.Errorf("%s bypasses %s registration", path, owner)
							}
						}
					}
				}
			}
			selector, ok := node.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if selector.Sel.Name == "queued" && filepath.Base(path) != "job_scheduler.go" {
				t.Errorf("%s bypasses scheduler queue ownership", path)
			}
			if selector.Sel.Name == "SaveJob" && filepath.Base(path) != "jobs.go" {
				t.Errorf("%s bypasses durable job transitions", path)
			}
			if selector.Sel.Name == "connectRequests" && filepath.Base(path) != "connect_request.go" {
				t.Errorf("%s bypasses connection request ownership", path)
			}
			if selector.Sel.Name == "shield" && !slices.Contains([]string{"terminal.go", "terminal_attach.go", "terminal_collaboration.go"}, filepath.Base(path)) {
				t.Errorf("%s bypasses terminal shield ownership", path)
			}
			if selector.Sel.Name == "workspaceAuthorization" && !slices.Contains([]string{
				"admission.go", "run.go", "terminal.go", "terminal_attach.go",
				"terminal_collaboration.go", "terminal_open_approval.go", "files_privileged.go", "workspace_access.go",
			}, filepath.Base(path)) {
				t.Errorf("%s bypasses captured authorization ownership", path)
			}
			if selector.Sel.Name == "authorization" && !slices.Contains([]string{"connect_request.go", "terminal_attach.go", "terminal_open_approval.go"}, filepath.Base(path)) {
				t.Errorf("%s bypasses request authorization ownership", path)
			}
			state, ok := selector.X.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if state.Sel.Name == "reportState" && !slices.Contains([]string{"begin", "finish", "add", "get", "close"}, selector.Sel.Name) {
				t.Errorf("%s bypasses report registry ownership: %s", path, selector.Sel.Name)
			}
			if state.Sel.Name == "outputState" && filepath.Base(path) != "output_buffer.go" && filepath.Base(path) != "output_history.go" {
				t.Errorf("%s bypasses output owner", path)
			}
			if state.Sel.Name == "fileState" && !slices.Contains([]string{"files.go", "admission.go"}, filepath.Base(path)) {
				t.Errorf("%s bypasses file admission owner", path)
			}
			if state.Sel.Name == "workspaceState" && filepath.Base(path) != "workspace_access.go" {
				t.Errorf("%s bypasses workspace access owner", path)
			}
			return true
		})
	}
}
