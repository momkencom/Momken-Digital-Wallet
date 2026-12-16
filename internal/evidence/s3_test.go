package evidence

import (
	"strings"
	"testing"
)

func TestNewObjectKeyIsOpaqueAndUnique(t *testing.T) {
	first, err := NewObjectKey()
	if err != nil { t.Fatal(err) }
	second, err := NewObjectKey()
	if err != nil { t.Fatal(err) }
	if first == second { t.Fatal("object keys must be unique") }
	if !validObjectKey(first) || strings.Contains(first, "user") { t.Fatalf("unexpected key: %q", first) }
}

func TestValidObjectKeyRejectsTraversalAndForeignPrefixes(t *testing.T) {
	for _, key := range []string{
		"../kyc-evidence/" + strings.Repeat("a", 64),
		"other/" + strings.Repeat("a", 64),
		"kyc-evidence/" + strings.Repeat("a", 63) + "/",
		"kyc-evidence/" + strings.Repeat("a", 63) + "?",
	} {
		if validObjectKey(key) { t.Errorf("accepted invalid key %q", key) }
	}
}
