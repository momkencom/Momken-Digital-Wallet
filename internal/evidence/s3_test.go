package evidence

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"net/url"
	"strings"
	"testing"
	"time"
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

func TestNewS3StoreRequiresCompleteConfiguration(t *testing.T) {
	if _, err := NewS3Store(S3Config{}); err == nil {
		t.Fatal("expected incomplete S3 configuration to fail")
	}
}

func TestPresignPutIsScopedToExpectedObjectAndHeaders(t *testing.T) {
	store, err := NewS3Store(S3Config{
		Endpoint: "http://127.0.0.1:9000", Region: "us-east-1", Bucket: "private-kyc",
		AccessKeyID: "test-access", SecretAccessKey: "test-secret", PathStyle: true,
	})
	if err != nil { t.Fatal(err) }
	key, err := NewObjectKey()
	if err != nil { t.Fatal(err) }
	sum := sha256.Sum256([]byte("test"))
	checksum := base64.StdEncoding.EncodeToString(sum[:])
	rawURL, headers, err := store.PresignPut(context.Background(), key, "image/jpeg", 4, checksum, 5*time.Minute)
	if err != nil { t.Fatal(err) }
	u, err := url.Parse(rawURL)
	if err != nil { t.Fatal(err) }
	if !strings.Contains(u.Path, "/private-kyc/"+key) { t.Fatalf("presigned URL is not scoped to the expected object: %s", u.Path) }
	if u.Query().Get("X-Amz-Expires") != "300" { t.Fatalf("unexpected presign lifetime: %s", u.Query().Get("X-Amz-Expires")) }
	for _, name := range []string{"Content-Type", "X-Amz-Meta-Sha256"} {
		if _, ok := headers[name]; !ok { t.Errorf("presigned request is missing required signed header %q: %#v", name, headers) }
	}
	if _, signed := headers["X-Amz-Checksum-Sha256"]; !signed {
		checksumBound := false
		for name, values := range u.Query() {
			if strings.EqualFold(name, "x-amz-checksum-sha256") && len(values) == 1 && values[0] == checksum {
				checksumBound = true
			}
		}
		if !checksumBound { t.Errorf("presigned URL does not bind the expected SHA-256 checksum: headers=%#v query=%#v", headers, u.Query()) }
	}
}
