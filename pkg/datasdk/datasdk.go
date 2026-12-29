package datasdk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	model "github.com/10wvw01/node-scheduler/common/model"
	"log"
	"reflect"
	"time"
)

type ObjRef = model.ObjRef
type NotifyError struct {
	ObjRef ObjRef
	Cause  error
}
type DataSDK struct {
	ctx    context.Context
	client client
	app    string
	source model.SourceContext
}

func (e *NotifyError) Error() string {
	return fmt.Sprintf("NOTIFY_ERROR %s: %v", e.ObjRef.Bucket+"/"+e.ObjRef.ObjectKey, e.Cause)
}
func (e *NotifyError) Unwrap() error { return e.Cause }
func name(v any, ptr bool) string {
	t := reflect.TypeOf(v)
	if t == nil {
		return ""
	}
	if t.Kind() == reflect.Pointer {
		if reflect.ValueOf(v).IsNil() {
			return ""
		}
		t = t.Elem()
	} else if ptr {
		return ""
	}
	if t.Kind() != reflect.Struct {
		return ""
	}
	return t.Name()
}
func (s *DataSDK) check() error {
	if s == nil || s.ctx == nil || s.app == "" || !s.source.Valid() {
		return errors.New("DATA_POOL_UNAVAILABLE")
	}
	return s.ctx.Err()
}
func (s *DataSDK) Put(obj any) (ObjRef, error) {
	var zero ObjRef
	typ := name(obj, false)
	if typ == "" {
		return zero, errors.New("INVALID_OBJECT")
	}
	b, e := json.Marshal(obj)
	if e != nil {
		return zero, fmt.Errorf("INVALID_OBJECT: %w", e)
	}
	return PutRaw(s, typ, b)
}

// PutRaw is the framework-owned ingress API for a registered named JSON object.
// It uses the same validation/storage/notification path as Put.
func PutRaw(s *DataSDK, typ string, b []byte) (ObjRef, error) {
	start := time.Now()
	var zero ObjRef
	if e := s.check(); e != nil {
		return zero, e
	}
	if typ == "" || !json.Valid(b) {
		return zero, errors.New("INVALID_OBJECT")
	}
	ref, e := s.client.Put(s.ctx, s.app, s.source, typ, b)
	if !ref.Valid() {
		if e == nil {
			e = errors.New("INVALID_RESPONSE")
		}
		return zero, e
	}

	log.Printf("metric=put ns=%d ref=%s", time.Since(start), ref.ObjectKey)
	if e != nil {
		return ref, &NotifyError{ref, e}
	}
	return ref, nil
}
func (s *DataSDK) Get(ref *ObjRef, dst any) error {
	start := time.Now()
	if e := s.check(); e != nil {
		return e
	}
	if ref == nil || !ref.Valid() {
		return errors.New("INVALID_REF")
	}
	if name(dst, true) != ref.Type {
		return errors.New("TYPE_MISMATCH")
	}
	b, e := s.client.Get(s.ctx, s.app, *ref)
	if e != nil {
		return e
	}
	tmp := reflect.New(reflect.TypeOf(dst).Elem())
	if e = json.Unmarshal(b, tmp.Interface()); e != nil {
		return fmt.Errorf("DECODE_ERROR: %w", e)
	}
	reflect.ValueOf(dst).Elem().Set(tmp.Elem())
	log.Printf("metric=get ns=%d ref=%s", time.Since(start), ref.ObjectKey)
	return nil
}
