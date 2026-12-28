package datasdk

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/10wvw01/node-scheduler/common/config"
	c "github.com/10wvw01/node-scheduler/common/contract"
	"github.com/10wvw01/node-scheduler/common/ipc"
	a "github.com/10wvw01/node-scheduler/common/model"
	"io"
	"net"
)

type client struct{ config.Service }

func New(ctx context.Context, s config.Service, app string, source a.SourceContext) *DataSDK {
	return &DataSDK{ctx, client{s}, app, source}
}
func (p client) call(ctx context.Context, f ipc.Frame, out any) error {
	ctx, cancel := context.WithTimeout(ctx, p.Service.SDK)
	defer cancel()
	err := ipc.Call(ctx, p.Service, p.Service.Pool, f, out)
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return errors.New("OPERATION_TIMEOUT")
	}
	if errors.As(err, &ne) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return fmt.Errorf("DATA_POOL_UNAVAILABLE %w", err)
	}
	return err
}
func (p client) Put(ctx context.Context, app string, source a.SourceContext, typ string, b []byte) (ObjRef, error) {
	if len(b) > p.Object {
		return ObjRef{}, errors.New("INVALID_OBJECT")
	}
	id := c.ID()
	var out ipc.PutObjectResponse
	err := p.call(ctx, ipc.New("PUT_OBJECT", id, app, ipc.PutObjectRequest{Source: source, ObjectType: typ, Data: b}), &out)
	if err != nil {
		log.Printf("request=%s put_error=%v", id, err)
	}
	if !out.Committed || out.ObjRef == nil || !out.ObjRef.Valid() || out.ObjRef.Type != typ {
		if err == nil || out.Notified {
			err = errors.New("INVALID_RESPONSE")
		}
		return ObjRef{}, err
	}
	if !out.Notified && err == nil {
		err = errors.New("NOTIFY_ERROR")
	}
	return *out.ObjRef, err
}
func (p client) Get(ctx context.Context, app string, r ObjRef) ([]byte, error) {
	var out ipc.GetObjectResponse
	err := p.call(ctx, ipc.Request("GET_OBJECT", app, ipc.GetObjectRequest{ObjRef: r}), &out)
	if err == nil && (out.ObjectType != r.Type || len(out.Data) > p.Object || len(out.Data) == 0) {
		return nil, errors.New("INVALID_RESPONSE")
	}
	return out.Data, err
}
