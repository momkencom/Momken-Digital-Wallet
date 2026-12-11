package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type registeredRoute struct {
	method string
	path   string
	source string
}

type openAPIDocument struct {
	Paths map[string]map[string]yaml.Node `yaml:"paths"`
}

func TestOpenAPIOperationsHaveGoHandlerRegistrations(t *testing.T) {
	_, currentFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve test source path")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(currentFile), "../.."))
	routes, err := collectRegisteredRoutes(root)
	if err != nil {
		t.Fatal(err)
	}
	entrypointRoutes, err := collectEntrypointRoutes(filepath.Join(root, "cmd/api"))
	if err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(filepath.Join(root, "internal/platform/apidocs/openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var document openAPIDocument
	if err := yaml.Unmarshal(contents, &document); err != nil {
		t.Fatalf("parse OpenAPI: %v", err)
	}

	var missing []string
	var unmounted []string
	for path, operations := range document.Paths {
		for method := range operations {
			if !isHTTPMethod(method) {
				continue
			}
			found := false
			mounted := false
			for _, route := range entrypointRoutes {
				pathMatches := routeMatches(route.path, path) || (strings.HasSuffix(route.path, "/") && strings.HasPrefix(path, route.path))
				if pathMatches && (route.method == "" || strings.EqualFold(route.method, method)) {
					mounted = true
					break
				}
			}
			for _, route := range routes {
				if (route.method == "" || strings.EqualFold(route.method, method)) && routeMatches(route.path, path) {
					found = true
					break
				}
			}
			if !found {
				missing = append(missing, strings.ToUpper(method)+" "+path)
			}
			if !mounted {
				unmounted = append(unmounted, strings.ToUpper(method)+" "+path)
			}
		}
	}
	if len(missing) > 0 {
		t.Errorf("OpenAPI operations without a matching Go handler registration (%d):\n%s", len(missing), strings.Join(missing, "\n"))
	}
	if len(unmounted) > 0 {
		t.Errorf("OpenAPI operations not mounted by cmd/api/main.go (%d):\n%s", len(unmounted), strings.Join(unmounted, "\n"))
	}
}

func collectEntrypointRoutes(directory string) ([]registeredRoute, error) {
	var routes []registeredRoute
	fset := token.NewFileSet()
	err := filepath.WalkDir(directory, func(filename string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		if !strings.HasSuffix(filename, ".go") || strings.HasSuffix(filename, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, filename, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			selector, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (selector.Sel.Name != "Handle" && selector.Sel.Name != "HandleFunc") {
				return true
			}
			literal, ok := call.Args[0].(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING {
				return true
			}
			pattern, err := strconv.Unquote(literal.Value)
			if err != nil {
				return true
			}
			method, routePath := splitServeMuxPattern(pattern)
			if routePath != "" {
				routes = append(routes, registeredRoute{method: method, path: routePath, source: filename})
			}
			return true
		})
		return nil
	})
	return routes, err
}

func collectRegisteredRoutes(root string) ([]registeredRoute, error) {
	var routes []registeredRoute
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if path != root && (entry.Name() == ".git" || entry.Name() == "vendor" || strings.HasPrefix(entry.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			selector, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			name := selector.Sel.Name
			if name == "NewReconciliationHandlerAtPath" && len(call.Args) > 0 {
				if base, ok := call.Args[len(call.Args)-1].(*ast.BasicLit); ok && base.Kind == token.STRING {
					if basePath, err := strconv.Unquote(base.Value); err == nil {
						routes = append(routes,
							registeredRoute{method: "GET", path: basePath, source: path},
							registeredRoute{method: "POST", path: basePath + "/{id}", source: path},
						)
					}
				}
			}
			if name == "Handle" || name == "HandleFunc" {
				if literal, ok := call.Args[0].(*ast.BasicLit); ok && literal.Kind == token.STRING {
					if pattern, err := strconv.Unquote(literal.Value); err == nil {
						method, routePath := splitServeMuxPattern(pattern)
						if routePath != "" && !strings.HasSuffix(routePath, "/") {
							routes = append(routes, registeredRoute{method: method, path: routePath, source: path})
						}
					}
				}
			}
			return true
		})
		return nil
	})
	return routes, err
}

func splitServeMuxPattern(pattern string) (string, string) {
	parts := strings.SplitN(strings.TrimSpace(pattern), " ", 2)
	if len(parts) == 2 && isHTTPMethod(parts[0]) {
		return parts[0], parts[1]
	}
	return "", pattern
}

func isHTTPMethod(method string) bool {
	switch strings.ToLower(method) {
	case "get", "post", "put", "patch", "delete", "options", "head":
		return true
	default:
		return false
	}
}

func routeMatches(pattern, path string) bool {
	var expression strings.Builder
	expression.WriteString("^")
	for i := 0; i < len(pattern); {
		if pattern[i] == '{' {
			end := strings.IndexByte(pattern[i:], '}')
			if end < 0 {
				return false
			}
			expression.WriteString("[^/]+")
			i += end + 1
			continue
		}
		expression.WriteString(regexp.QuoteMeta(pattern[i : i+1]))
		i++
	}
	expression.WriteString("$")
	matched, err := regexp.MatchString(expression.String(), path)
	return err == nil && matched
}
