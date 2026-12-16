package evidence

import (
	"context"
	"time"
)

// ObjectInfo is the metadata returned by an authenticated object-store HEAD.
type ObjectInfo struct {
	Size             int64
	ContentType      string
	ChecksumSHA256   string
	MetadataSHA256   string
	ServerEncryption string
}

// ObjectStore is the narrow storage boundary used by KYC. Implementations must
// scope presigned URLs to one object and one operation.
type ObjectStore interface {
	PresignPut(context.Context, string, string, int64, string, time.Duration) (string, map[string]string, error)
	Head(context.Context, string) (ObjectInfo, error)
	PresignGet(context.Context, string, time.Duration) (string, error)
	Delete(context.Context, string) error
}
