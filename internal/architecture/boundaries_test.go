package architecture_test

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const modulePath = "github.com/dawoodalbarakani/Momken-Digital-Wallet"

var domainPackages = []string{
	"auth", "currencypolicies", "fees", "kyc", "ledger", "limits",
	"partners", "paylinks", "phoneverification", "purchases",
	"recipients", "reconciliation", "settlements", "statements",
	"syntheticfunding", "transfers", "wallets",
}

func goFiles(t *testing.T, root string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if path != root && (entry.Name() == "testdata" || strings.HasPrefix(entry.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, ".go") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	return files
}

func importsFor(t *testing.T, path string) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
	if err != nil {
		t.Fatalf("parse imports in %s: %v", path, err)
	}
	imports := make([]string, 0, len(file.Imports))
	for _, spec := range file.Imports {
		imports = append(imports, strings.Trim(spec.Path.Value, "\""))
	}
	return imports
}

func TestPlatformDoesNotDependOnDomainPackages(t *testing.T) {
	platformRoot := filepath.Join("..", "platform")
	for _, file := range goFiles(t, platformRoot) {
		for _, imported := range importsFor(t, file) {
			for _, domain := range domainPackages {
				forbidden := modulePath + "/internal/" + domain
				if imported == forbidden || strings.HasPrefix(imported, forbidden+"/") {
					t.Errorf("platform package %s imports domain package %s; dependencies must point inward", file, imported)
				}
			}
		}
	}
}

func TestInternalPackagesDoNotDependOnCompositionRoot(t *testing.T) {
	internalRoot := filepath.Join("..")
	for _, file := range goFiles(t, internalRoot) {
		for _, imported := range importsFor(t, file) {
			if imported == modulePath+"/cmd" || strings.HasPrefix(imported, modulePath+"/cmd/") {
				t.Errorf("internal package %s imports composition root %s", file, imported)
			}
		}
	}
}
