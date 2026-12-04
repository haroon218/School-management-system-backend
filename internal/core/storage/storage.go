// Package storage gives modules S3-compatible object storage through pre-signed URLs: browsers upload and
// download directly, the API only signs and checks.
package storage

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// ErrNotFound is returned by Stat when the object doesn't exist.
var ErrNotFound = errors.New("object not found")

// ErrDisabled is returned when no object storage is configured.
var ErrDisabled = errors.New("object storage is not configured")

// Storage signs uploads/downloads and inspects stored objects.
type Storage interface {
	// PresignPut returns a URL the client PUTs the bytes to, with the headers it must send.
	PresignPut(ctx context.Context, key, contentType string, ttl time.Duration) (string, map[string]string, error)
	// PresignGet returns a download URL that saves the object as fileName.
	PresignGet(ctx context.Context, key, fileName string, ttl time.Duration) (string, error)
	// Stat returns the stored object's size (ErrNotFound if missing).
	Stat(ctx context.Context, key string) (int64, error)
	// Delete removes an object (missing objects are not an error).
	Delete(ctx context.Context, key string) error
}

// Config configures an S3-compatible bucket.
type Config struct {
	Endpoint, Region, Bucket, AccessKey, SecretKey string
	UseSSL                                         bool
}

// New returns S3 storage, or Disabled when no bucket is configured.
func New(c Config) (Storage, error) {
	if c.Bucket == "" || c.Endpoint == "" {
		return Disabled{}, nil
	}
	cl, err := minio.New(c.Endpoint, &minio.Options{
		Creds: credentials.NewStaticV4(c.AccessKey, c.SecretKey, ""), Secure: c.UseSSL, Region: c.Region,
	})
	if err != nil {
		return nil, fmt.Errorf("s3 client: %w", err)
	}
	return &S3{c: cl, bucket: c.Bucket}, nil
}

// S3 is Storage on an S3-compatible service (AWS S3, MinIO, R2…).
type S3 struct {
	c      *minio.Client
	bucket string
}

// PresignPut implements Storage.
func (s *S3) PresignPut(ctx context.Context, key, contentType string, ttl time.Duration) (string, map[string]string, error) {
	u, err := s.c.PresignHeader(ctx, http.MethodPut, s.bucket, key, ttl, nil, http.Header{"Content-Type": {contentType}})
	if err != nil {
		return "", nil, err
	}
	return u.String(), map[string]string{"Content-Type": contentType}, nil
}

// PresignGet implements Storage.
func (s *S3) PresignGet(ctx context.Context, key, fileName string, ttl time.Duration) (string, error) {
	q := url.Values{"response-content-disposition": {fmt.Sprintf("attachment; filename=%q", fileName)}}
	u, err := s.c.PresignedGetObject(ctx, s.bucket, key, ttl, q)
	if err != nil {
		return "", err
	}
	return u.String(), nil
}

// Stat implements Storage.
func (s *S3) Stat(ctx context.Context, key string) (int64, error) {
	info, err := s.c.StatObject(ctx, s.bucket, key, minio.StatObjectOptions{})
	if err != nil {
		if minio.ToErrorResponse(err).Code == "NoSuchKey" {
			return 0, ErrNotFound
		}
		return 0, err
	}
	return info.Size, nil
}

// Delete implements Storage.
func (s *S3) Delete(ctx context.Context, key string) error {
	return s.c.RemoveObject(ctx, s.bucket, key, minio.RemoveObjectOptions{})
}

// Disabled is Storage when nothing is configured: every call fails with ErrDisabled.
type Disabled struct{}

// PresignPut implements Storage.
func (Disabled) PresignPut(context.Context, string, string, time.Duration) (string, map[string]string, error) {
	return "", nil, ErrDisabled
}

// PresignGet implements Storage.
func (Disabled) PresignGet(context.Context, string, string, time.Duration) (string, error) {
	return "", ErrDisabled
}

// Stat implements Storage.
func (Disabled) Stat(context.Context, string) (int64, error) { return 0, ErrDisabled }

// Delete implements Storage.
func (Disabled) Delete(context.Context, string) error { return ErrDisabled }

// Memory is an in-process Storage for tests: Put simulates the client's upload.
type Memory struct {
	mu      sync.Mutex
	objects map[string]int64
}

// NewMemory returns empty in-memory storage.
func NewMemory() *Memory { return &Memory{objects: map[string]int64{}} }

// Put stores an object of the given size, as a client upload would.
func (m *Memory) Put(key string, size int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.objects[key] = size
}

// PresignPut implements Storage.
func (m *Memory) PresignPut(_ context.Context, key, contentType string, _ time.Duration) (string, map[string]string, error) {
	return "memory://put/" + key, map[string]string{"Content-Type": contentType}, nil
}

// PresignGet implements Storage.
func (m *Memory) PresignGet(_ context.Context, key, _ string, _ time.Duration) (string, error) {
	return "memory://get/" + key, nil
}

// Stat implements Storage.
func (m *Memory) Stat(_ context.Context, key string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n, ok := m.objects[key]
	if !ok {
		return 0, ErrNotFound
	}
	return n, nil
}

// Delete implements Storage.
func (m *Memory) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.objects, key)
	return nil
}
