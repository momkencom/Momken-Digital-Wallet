package evidence

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

type testObjectReader struct {
	body io.ReadCloser
	err  error
	key  string
}

func (r *testObjectReader) GetObject(_ context.Context, key string) (io.ReadCloser, error) {
	r.key = key
	return r.body, r.err
}

type testScanner struct {
	got  string
	size int64
	result ScanResult
	err error
}

func (s *testScanner) Scan(_ context.Context, src io.Reader, size int64) (ScanResult, error) {
	data, err := io.ReadAll(src)
	if err != nil {
		return ScanResult{}, err
	}
	s.got, s.size = string(data), size
	return s.result, s.err
}

type closeErrorReader struct{ io.Reader }
func (closeErrorReader) Close() error { return errors.New("close failed") }

func TestScanStoredObjectStreamsPrivateObjectAndRequiresCleanProvenance(t *testing.T) {
	key := "kyc-evidence/" + strings.Repeat("a", 64)
	objects := &testObjectReader{body: io.NopCloser(strings.NewReader("document bytes"))}
	scanner := &testScanner{result: ScanResult{Scanner: "clamav", Version: "ClamAV 1.4.0", Verdict: "clean", ScannedAt: time.Now().UTC()}}
	got, err := ScanStoredObject(context.Background(), objects, scanner, key, int64(len("document bytes")))
	if err != nil {
		t.Fatal(err)
	}
	if got.Verdict != "clean" || scanner.got != "document bytes" || scanner.size != int64(len("document bytes")) || objects.key != key {
		t.Fatalf("unexpected scan result=%+v scanner=%+v object_key=%q", got, scanner, objects.key)
	}
}

func TestScanStoredObjectFailsClosedOnInfectedOrMissingProvenance(t *testing.T) {
	key := "kyc-evidence/" + strings.Repeat("b", 64)
	objects := &testObjectReader{body: io.NopCloser(strings.NewReader("payload"))}
	infected := &testScanner{result: ScanResult{Scanner: "clamav", Version: "1", Verdict: "infected", ScannedAt: time.Now().UTC()}}
	if _, err := ScanStoredObject(context.Background(), objects, infected, key, 7); err == nil {
		t.Fatal("infected verdict must not be accepted as clean")
	}
	objects.body = io.NopCloser(strings.NewReader("payload"))
	unknown := &testScanner{result: ScanResult{Scanner: "clamav", Version: "1", Verdict: "clean"}}
	if _, err := ScanStoredObject(context.Background(), objects, unknown, key, 7); !errors.Is(err, ErrScannerUnavailable) {
		t.Fatalf("missing scanner timestamp must fail closed, got %v", err)
	}
}

func TestScanStoredObjectRejectsInvalidInputsAndCloseFailure(t *testing.T) {
	key := "kyc-evidence/" + strings.Repeat("c", 64)
	if _, err := ScanStoredObject(context.Background(), nil, &testScanner{}, key, 1); !errors.Is(err, ErrInvalidScanRequest) {
		t.Fatalf("nil object reader: %v", err)
	}
	objects := &testObjectReader{body: closeErrorReader{Reader: strings.NewReader("x")}}
	scanner := &testScanner{result: ScanResult{Scanner: "clamav", Version: "1", Verdict: "clean", ScannedAt: time.Now().UTC()}}
	if _, err := ScanStoredObject(context.Background(), objects, scanner, key, 1); !errors.Is(err, ErrScannerUnavailable) {
		t.Fatalf("close failure must fail closed, got %v", err)
	}
}
