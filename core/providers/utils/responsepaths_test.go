package utils

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Review new direct decoders and independent stream readers explicitly.
// Calls through FinalizeResponseWithLargeDetection and GetSSE*Reader
// already account for decoded buffers and individual events.
func TestProviderResponsePaths(t *testing.T) {
	files, err := filepath.Glob("../*/*.go")
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		tree, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range tree.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			var calls []string
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				var name string
				switch target := call.Fun.(type) {
				case *ast.Ident:
					name = target.Name
				case *ast.SelectorExpr:
					name = target.Sel.Name
					if pkg, ok := target.X.(*ast.Ident); ok && (pkg.Name == "bufio" || pkg.Name == "eventstream") {
						name = pkg.Name + "." + name
					}
				}
				switch name {
				case "CheckAndDecodeBody", "eventstream.NewDecoder", "bufio.NewReader", "bufio.NewReaderSize", "bufio.NewScanner", "DoAttemptStreamingHTTPRequest", "DoStreamingRequest", "GetSSEDataReader", "GetSSEEventReader":
					calls = append(calls, name)
				}
				return true
			})
			if len(calls) > 0 {
				paths = append(paths, strings.TrimPrefix(filepath.ToSlash(file), "../")+" "+fn.Name.Name+" "+strings.Join(calls, " "))
			}
		}
	}
	slices.Sort(paths)
	want, err := os.ReadFile("testdata/responsepaths.txt")
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(paths, "\n") + "\n"
	if string(want) != got {
		t.Fatalf("review provider response accounting before updating testdata/responsepaths.txt:\n%s", got)
	}
}
