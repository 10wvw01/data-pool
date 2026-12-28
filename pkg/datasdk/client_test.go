package datasdk

import (
	"github.com/10wvw01/node-scheduler/common/config"
	"github.com/10wvw01/node-scheduler/common/ipc"
	m "github.com/10wvw01/node-scheduler/common/model"
	"testing"
)

type Item struct {
	Value int
	Text  string
}

func TestFailedDecodeAndCorrelation(t *testing.T) {
	ctx := t.Context()
	cfg := config.Read()
	cfg.Pool = t.TempDir() + "/pool"
	src := m.SourceContext{Node: m.NodeRef{NodeID: "a", Epoch: "e"}, RuntimeID: "r", ProcessID: "p"}
	sdk := New(ctx, cfg, "app", src)
	if e := ipc.Serve(ctx, cfg, cfg.Pool, func(l ipc.Link, f ipc.Frame) (any, error) {
		if f.Type == "GET_OBJECT" {
			return ipc.GetObjectResponse{ObjectType: "Item", Data: []byte(`{"Text":"changed","Value":"invalid"}`)}, nil
		}
		r := f.Reply(ipc.PutObjectResponse{Notified: true}, nil)
		r.RequestID = "wrong"
		l.WriteFrame(r)
		return nil, ipc.Handled
	}); e != nil {
		t.Fatal(e)
	}
	x := Item{42, "original"}
	if _, e := sdk.Put(x); e == nil || e.Error() != "INVALID_RESPONSE" {
		t.Fatal(e)
	}
	ref := ObjRef{Bucket: "b", ObjectKey: "k", Type: "Item"}
	if e := sdk.Get(&ref, &x); e == nil || x.Text != "original" {
		t.Fatal(x, e)
	}
}
