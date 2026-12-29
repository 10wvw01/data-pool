package datapool

import (
	"context"
	"errors"
	"testing"

	"github.com/10wvw01/node-scheduler/common/contract"
	"github.com/10wvw01/node-scheduler/common/ipc"
	m "github.com/10wvw01/node-scheduler/common/model"
)

// The embedded Store is deliberately nil: this test may only call Put.
type putOnlyStore struct {
	Store
	writes int
	fail error
}
func (s *putOnlyStore) Put(_ context.Context, _ ObjRef, _ []byte, _ Metadata) error {
	s.writes++
	return s.fail
}

func TestPublishAfterStorage(t *testing.T) {
	s := fixture(t)
	st := &putOnlyStore{}
	s.Store = st
	id := contract.ID()
	src := m.SourceContext{Node:m.NodeRef{NodeID:"node1", Epoch:"epoch"}, RuntimeID:"rt", ProcessID:"pid"}
	f := ipc.New("PUT_OBJECT", id, "app", ipc.PutObjectRequest{ObjectType:"Sample", Source:src, Data:[]byte(`{"Value":42}`)})
	calls := 0
	s.Publish = func(_ context.Context, request, digest string, ev ipc.EventDTO) error {
		calls++
		if st.writes != calls || request != id || digest != s.App.SHA || ev.Source != src ||
			len(ev.Objs) != 1 || ev.Type != "ready" || ev.Category != "task" {
			t.Fatalf("publish contract mismatch: %+v",ev)
		}
		return nil
	}
	out, err := s.put(t.Context(),f)
	r, ok := out.(ipc.PutObjectResponse)
	if err != nil || !ok || !r.Committed || !r.Notified || r.ObjRef == nil || calls != 1 {
		t.Fatal(out, err, calls)
	}
	st.fail = errors.New("STORAGE_REJECTED")
	if _, err = s.put(t.Context(),f); err == nil || calls != 1 {
		t.Fatal("published despite storage failure",err,calls)
	}
	st.fail = nil
	s.Publish = func(context.Context,string,string,ipc.EventDTO) error { return errors.New("broker down") }
	out, err = s.put(t.Context(),f)
	r, ok = out.(ipc.PutObjectResponse)
	if err == nil || !ok || !r.Committed || r.Notified || r.ObjRef == nil {
		t.Fatal("expected committed ref with notify error",out,err)
	}
}
