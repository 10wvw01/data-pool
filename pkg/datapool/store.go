package datapool

import (
	"bytes"
	"context"
	"errors"
	m "github.com/10wvw01/node-scheduler/common/model"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"io"
	"log"
	"os"
	"strconv"
	"strings"
	"time"
)

type ObjRef = m.ObjRef
type Metadata struct {
	AppName, ObjectType, RequestID string
	SizeBytes, TTLSeconds          int64
	LastModified                   time.Time
}
type Page struct {
	Items []ObjRef
	Next  string
}
type Store interface {
	Put(context.Context, ObjRef, []byte, Metadata) error
	Get(context.Context, ObjRef) ([]byte, Metadata, error)
	List(context.Context, string, string) (Page, error)
	Delete(context.Context, ObjRef) error
}
type MinIOStore struct {
	client *minio.Client
	bucket string
	limit  int64
}

func Open(ctx context.Context, endpoint, bucket string, tls bool, limit int) (*MinIOStore, error) {
	key, secret := os.Getenv("MINIO_ACCESS_KEY"), os.Getenv("MINIO_SECRET_KEY")
	if key == "" || secret == "" {
		return nil, errors.New("missing MinIO credentials")
	}
	client, e := minio.New(endpoint, &minio.Options{Creds: credentials.NewStaticV4(key, secret, ""), Secure: tls, MaxRetries: 1})
	if e != nil {
		return nil, e
	}
	ok, e := client.BucketExists(ctx, bucket)
	if e != nil || !ok {
		return nil, errors.New("STORAGE_UNAVAILABLE")
	}
	return &MinIOStore{client, bucket, int64(limit)}, nil
}
func (s *MinIOStore) Put(ctx context.Context, r ObjRef, b []byte, h Metadata) error {
	start := time.Now()
	opts := minio.PutObjectOptions{DisableMultipart: true, ContentType: "application/json", UserMetadata: map[string]string{"app_name": h.AppName, "object_type": h.ObjectType, "request_id": h.RequestID, "ttl_seconds": strconv.FormatInt(h.TTLSeconds, 10)}}
	opts.SetMatchETagExcept("*")
	_, e := s.client.PutObject(ctx, s.bucket, r.ObjectKey, bytes.NewReader(b), int64(len(b)), opts)
	log.Printf("metric=minio_put ns=%d key=%s request=%s ok=%t", time.Since(start), r.ObjectKey, h.RequestID, e == nil)
	if e != nil {
		status := minio.ToErrorResponse(e).StatusCode
		if status >= 400 && status < 500 && status != 408 {
			return errors.New("STORAGE_REJECTED")
		}
		return errors.New("COMMIT_UNKNOWN")
	}
	return nil
}
func (s *MinIOStore) stat(ctx context.Context, r ObjRef) (Metadata, error) {
	info, e := s.client.StatObject(ctx, s.bucket, r.ObjectKey, minio.StatObjectOptions{})
	if e != nil {
		if minio.ToErrorResponse(e).Code == "NoSuchKey" {
			return Metadata{}, errors.New("OBJECT_NOT_FOUND")
		}
		return Metadata{}, errors.New("STORAGE_UNAVAILABLE")
	}
	val := func(k string) string { return info.Metadata.Get("X-Amz-Meta-" + k) }
	ttl, _ := strconv.ParseInt(val("ttl_seconds"), 10, 64)
	return Metadata{val("app_name"), val("object_type"), val("request_id"), info.Size, ttl, info.LastModified}, nil
}
func (s *MinIOStore) Get(ctx context.Context, r ObjRef) ([]byte, Metadata, error) {
	start := time.Now()
	defer func() { log.Printf("metric=minio_get ns=%d key=%s", time.Since(start), r.ObjectKey) }()
	h, e := s.stat(ctx, r)
	if e != nil {
		return nil, h, e
	}
	fail := errors.New("STORAGE_UNAVAILABLE")
	if h.SizeBytes < 0 || h.SizeBytes > s.limit {
		return nil, h, fail
	}
	o, e := s.client.GetObject(ctx, s.bucket, r.ObjectKey, minio.GetObjectOptions{})
	if e != nil {
		return nil, h, fail
	}
	b, e := io.ReadAll(io.LimitReader(o, h.SizeBytes+1))
	if o.Close() != nil || e != nil || int64(len(b)) != h.SizeBytes {
		return nil, h, fail
	}
	return b, h, nil
}
func (s *MinIOStore) List(ctx context.Context, prefix, after string) (Page, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var p Page
	for o := range s.client.ListObjects(ctx, s.bucket, minio.ListObjectsOptions{Prefix: prefix, StartAfter: after, Recursive: true, MaxKeys: 500}) {
		if o.Err != nil {
			return Page{}, o.Err
		}
		typ, _, _ := strings.Cut(strings.TrimPrefix(o.Key, prefix), "/")
		p.Items = append(p.Items, ObjRef{Bucket: s.bucket, ObjectKey: o.Key, Type: typ})
		if len(p.Items) == 500 {
			p.Next = o.Key
			break
		}
	}
	return p, ctx.Err()
}
func (s *MinIOStore) Delete(ctx context.Context, r ObjRef) error {
	return s.client.RemoveObject(ctx, s.bucket, r.ObjectKey, minio.RemoveObjectOptions{})
}
