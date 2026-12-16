package evidence

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
)

var ErrInvalidScanRequest = errors.New("invalid evidence scan request")

// ObjectReader exposes only server-side object streaming. It deliberately does
// not provide presigned URLs to the scanner.
type ObjectReader interface {
	GetObject(context.Context, string) (io.ReadCloser, error)
}

// ScanStoredObject streams an already-uploaded private object directly from
// object storage into the malware scanner. A clean result is returned only
// when the complete object was read and the storage stream closed successfully.
func ScanStoredObject(ctx context.Context, objects ObjectReader, scanner Scanner, key string, expectedSize int64) (ScanResult, error) {
	if objects == nil || scanner == nil || !validObjectKey(key) || expectedSize < 1 || expectedSize > 10<<20 {
		return ScanResult{}, ErrInvalidScanRequest
	}
	body, err := objects.GetObject(ctx, key)
	if err != nil {
		return ScanResult{}, fmt.Errorf("open evidence object: %w", err)
	}
	if body == nil {
		return ScanResult{}, ErrScannerUnavailable
	}
	result, scanErr := scanner.Scan(ctx, body, expectedSize)
	closeErr := body.Close()
	if scanErr != nil {
		return result, scanErr
	}
	if closeErr != nil {
		return ScanResult{}, fmt.Errorf("%w: close evidence stream: %v", ErrScannerUnavailable, closeErr)
	}
	if result.Verdict != "clean" || strings.TrimSpace(result.Scanner) == "" ||
		strings.TrimSpace(result.Version) == "" || result.ScannedAt.IsZero() {
		return ScanResult{}, ErrScannerUnavailable
	}
	return result, nil
}
