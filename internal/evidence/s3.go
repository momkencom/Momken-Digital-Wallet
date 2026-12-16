package evidence

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

var (
	ErrInvalidStorageConfig = errors.New("invalid evidence storage configuration")
	ErrObjectNotFound       = errors.New("evidence object not found")
)

// S3Config contains credentials for one private S3-compatible bucket. Secrets
// must be injected by the deployment secret manager, never committed.
type S3Config struct {
	Endpoint        string
	Region          string
	Bucket          string
	AccessKeyID     string
	SecretAccessKey string
	PathStyle       bool
	KMSKeyID        string
}

type S3Store struct {
	client  *s3.Client
	presign *s3.PresignClient
	bucket  string
	kmsKey  string
}

func NewS3Store(cfg S3Config) (*S3Store, error) {
	cfg.Endpoint = strings.TrimSpace(cfg.Endpoint)
	cfg.Region = strings.TrimSpace(cfg.Region)
	cfg.Bucket = strings.TrimSpace(cfg.Bucket)
	cfg.AccessKeyID = strings.TrimSpace(cfg.AccessKeyID)
	if cfg.Endpoint == "" || cfg.Region == "" || cfg.Bucket == "" || cfg.AccessKeyID == "" || cfg.SecretAccessKey == "" {
		return nil, ErrInvalidStorageConfig
	}
	u, err := url.Parse(cfg.Endpoint)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, ErrInvalidStorageConfig
	}
	awsCfg := aws.Config{
		Region:      cfg.Region,
		Credentials: credentials.NewStaticCredentialsProvider(cfg.AccessKeyID, cfg.SecretAccessKey, ""),
	}
	client := s3.NewFromConfig(awsCfg, func(o *s3.Options) {
		o.BaseEndpoint = aws.String(strings.TrimRight(cfg.Endpoint, "/"))
		o.UsePathStyle = cfg.PathStyle
	})
	return &S3Store{client: client, presign: s3.NewPresignClient(client), bucket: cfg.Bucket, kmsKey: strings.TrimSpace(cfg.KMSKeyID)}, nil
}

// NewObjectKey creates an opaque key with no applicant-controlled or PII data.
func NewObjectKey() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate evidence object key: %w", err)
	}
	return "kyc-evidence/" + hex.EncodeToString(raw[:]), nil
}

// PresignPut binds the URL to one object, exact content type, byte length and
// SHA-256 checksum. checksumSHA256 must be standard base64-encoded SHA-256.
func (s *S3Store) PresignPut(ctx context.Context, key, contentType string, size int64, checksumSHA256 string, ttl time.Duration) (string, map[string]string, error) {
	if s == nil || s.presign == nil || !validObjectKey(key) || contentType == "" || size < 1 || checksumSHA256 == "" || ttl <= 0 {
		return "", nil, ErrInvalidStorageConfig
	}
	input := &s3.PutObjectInput{
		Bucket: aws.String(s.bucket), Key: aws.String(key),
		ContentType: aws.String(contentType), ContentLength: aws.Int64(size),
		ChecksumSHA256: aws.String(checksumSHA256),
		Metadata: map[string]string{"sha256": checksumSHA256},
	}
	if s.kmsKey != "" {
		input.ServerSideEncryption = types.ServerSideEncryptionAwsKms
		input.SSEKMSKeyId = aws.String(s.kmsKey)
	} else {
		input.ServerSideEncryption = types.ServerSideEncryptionAes256
	}
	out, err := s.presign.PresignPutObject(ctx, input, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", nil, fmt.Errorf("presign evidence upload: %w", err)
	}
	headers := make(map[string]string, len(out.SignedHeader))
	for name, values := range out.SignedHeader {
		headers[name] = strings.Join(values, ",")
	}
	return out.URL, headers, nil
}

func (s *S3Store) Head(ctx context.Context, key string) (ObjectInfo, error) {
	if s == nil || s.client == nil || !validObjectKey(key) {
		return ObjectInfo{}, ErrInvalidStorageConfig
	}
	out, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: aws.String(s.bucket), Key: aws.String(key),
		ChecksumMode: types.ChecksumModeEnabled,
	})
	if err != nil {
		var apiErr smithy.APIError
		if errors.As(err, &apiErr) && (apiErr.ErrorCode() == "NotFound" || apiErr.ErrorCode() == "NoSuchKey" || apiErr.ErrorCode() == "404") {
			return ObjectInfo{}, ErrObjectNotFound
		}
		return ObjectInfo{}, fmt.Errorf("head evidence object: %w", err)
	}
	info := ObjectInfo{ContentType: aws.ToString(out.ContentType), ChecksumSHA256: aws.ToString(out.ChecksumSHA256), ServerEncryption: string(out.ServerSideEncryption)}
	if out.ContentLength != nil {
		info.Size = *out.ContentLength
	}
	if out.Metadata != nil {
		info.MetadataSHA256 = out.Metadata["sha256"]
	}
	return info, nil
}

// GetObject opens a private object as a bounded streaming source for the
// malware scanner. Callers must close the returned body on every path.
func (s *S3Store) GetObject(ctx context.Context, key string) (io.ReadCloser, error) {
	if s == nil || s.client == nil || !validObjectKey(key) {
		return nil, ErrInvalidStorageConfig
	}
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(key)})
	if err != nil {
		var apiErr smithy.APIError
		if errors.As(err, &apiErr) && (apiErr.ErrorCode() == "NotFound" || apiErr.ErrorCode() == "NoSuchKey" || apiErr.ErrorCode() == "404") {
			return nil, ErrObjectNotFound
		}
		return nil, fmt.Errorf("get evidence object for scanning: %w", err)
	}
	return out.Body, nil
}

func (s *S3Store) PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error) {
	if s == nil || s.presign == nil || !validObjectKey(key) || ttl <= 0 {
		return "", ErrInvalidStorageConfig
	}
	out, err := s.presign.PresignGetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(key)}, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", fmt.Errorf("presign evidence download: %w", err)
	}
	return out.URL, nil
}

func (s *S3Store) Delete(ctx context.Context, key string) error {
	if s == nil || s.client == nil || !validObjectKey(key) {
		return ErrInvalidStorageConfig
	}
	_, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(key)})
	if err != nil {
		return fmt.Errorf("delete evidence object: %w", err)
	}
	return nil
}

func validObjectKey(key string) bool {
	if !strings.HasPrefix(key, "kyc-evidence/") || len(key) != len("kyc-evidence/")+64 ||
		strings.Contains(key, "..") || strings.ContainsAny(key, "\\?%#") {
		return false
	}
	suffix := strings.TrimPrefix(key, "kyc-evidence/")
	_, err := hex.DecodeString(suffix)
	return err == nil && suffix == strings.ToLower(suffix)
}
