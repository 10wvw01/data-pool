package datapool

import (
	"context"
	"errors"
	"github.com/10wvw01/data-pool/pkg/datasdk"
	"github.com/10wvw01/node-scheduler/common/app"
	"github.com/10wvw01/node-scheduler/common/config"
	c "github.com/10wvw01/node-scheduler/common/contract"
	"github.com/10wvw01/node-scheduler/common/ipc"
	m "github.com/10wvw01/node-scheduler/common/model"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"os"
	"testing"
	"time"
)

type Sample struct{ Value int }

func fixture(t *testing.T) *Server {
	s := config.Read()
	s.Pool = t.TempDir() + "/pool"
	return &Server{Settings: s, Config: Config{Bucket: "yunhe-test", Prefix: "app/", TTL: 3600, Grace: 30, Ack: 200}, App: &app.App{Name: "app", SHA: "digest", Objects: []app.Object{{Type: "Sample", Event: app.Trigger{Type: "ready", Category: "task"}}}}}
}
func TestRef(t *testing.T) {
	s := fixture(t)
	for _, prefix := range []string{"app/Sample/", "app/Other/", "app/../Sample/", "app/Sample/x", "other/Sample/"} {
		if s.valid(ObjRef{Bucket: s.Bucket, Type: "Sample", ObjectKey: prefix + c.ID()}) != (prefix == "app/Sample/") {
			t.Fatal(prefix)
		}
	}
}
func TestMinIO(t *testing.T) {
	endpoint := os.Getenv("TEST_MINIO")
	if endpoint == "" {
		t.Skip("set TEST_MINIO")
	}
	ctx := t.Context()
	client, e := minio.New(endpoint, &minio.Options{Creds: credentials.NewStaticV4(os.Getenv("MINIO_ACCESS_KEY"), os.Getenv("MINIO_SECRET_KEY"), "")})
	if e != nil {
		t.Fatal(e)
	}
	a, b := fixture(t), fixture(t)
	a.Prefix = c.ID() + "/"
	b.Prefix = a.Prefix
	if ok, _ := client.BucketExists(ctx, a.Bucket); !ok {
		if e = client.MakeBucket(ctx, a.Bucket, minio.MakeBucketOptions{}); e != nil {
			t.Fatal(e)
		}
	}
	start := func(s *Server) context.CancelFunc {
		st, e := Open(ctx, endpoint, s.Bucket, false, s.Settings.Object)
		if e != nil {
			t.Fatal(e)
		}
		s.Store = st
		sub, cancel := context.WithCancel(ctx)
		if e = s.Run(sub); e != nil {
			cancel()
			t.Fatal(e)
		}
		return cancel
	}
	stop := start(a)
	defer stop()
	stopB := start(b)
	src := m.SourceContext{Node: m.NodeRef{NodeID: "a", Epoch: c.ID()}, RuntimeID: "rt", ProcessID: c.ID()}
	writer := datasdk.New(ctx, a.Settings, "app", src)
	reader := datasdk.New(ctx, b.Settings, "app", src)
	if _, e = writer.Put(Sample{1}); e == nil || e.Error() != "EVENT_BACKPRESSURE" {
		t.Fatal(e)
	}
	l, e := ipc.Dial(ctx, a.Settings, a.Settings.Pool)
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	l.SetDeadline(time.Now().Add(10 * time.Second))
	if e = l.Exchange(ipc.Request("SUBSCRIBE_EVENTS", "app", ipc.PoolHello{SHA: a.App.SHA}), nil); e != nil {
		t.Fatal(e)
	}
	done := make(chan error, 1)
	go func() {
		f, e := l.ReadFrame()
		var ev ipc.EventDTO
		if e != nil || f.Type != "EVENT" || f.Decode(&ev) != nil || ev.Source != src {
			done <- errors.New("bad event")
			return
		}
		if _, e = writer.Put(Sample{5}); e == nil || e.Error() != "EVENT_BACKPRESSURE" {
			done <- errors.New("missing backpressure")
			return
		}
		done <- l.WriteFrame(f.Reply(ipc.EventAckDTO{Category: ev.Category, Type: ev.Type, ObjRef: ev.Objs[0], Accepted: true}, nil))
	}()
	r, e := writer.Put(Sample{42})
	if e != nil {
		t.Fatal(e)
	}
	if e = <-done; e != nil {
		t.Fatal(e)
	}
	if e = a.Store.Put(ctx, r, []byte("{}"), Metadata{TTLSeconds: 1}); e == nil {
		t.Fatal("overwrite")
	}
	check := func() {
		var x Sample
		if e = reader.Get(&r, &x); e != nil || x.Value != 42 {
			t.Fatal(e, x)
		}
	}
	check()
	stopB()
	b = fixture(t)
	b.Prefix = a.Prefix
	defer start(b)()
	reader = datasdk.New(ctx, b.Settings, "app", src)
	check()
	lost, e := writer.Put(Sample{3})
	var ne *datasdk.NotifyError
	if !errors.As(e, &ne) || ne.ObjRef != lost {
		t.Fatal(e)
	}
	if f, e := l.ReadFrame(); e != nil || f.Type != "EVENT" {
		t.Fatal(f, e)
	}
	if _, e = l.ReadFrame(); e == nil {
		t.Fatal("redelivery")
	}
	page, e := a.Store.List(ctx, a.Prefix, "")
	if e != nil || len(page.Items) != 2 {
		t.Fatal(page, e)
	}
	a.Cleanup = true
	if e = a.Sweep(ctx, time.Now().Add(time.Hour)); e != nil {
		t.Fatal(e)
	}
	check()
	if e = a.Sweep(ctx, time.Now().Add(2*time.Hour)); e != nil {
		t.Fatal(e)
	}
	var dst Sample
	if e = reader.Get(&r, &dst); e == nil || e.Error() != "OBJECT_NOT_FOUND" {
		t.Fatal(e)
	}
	expired := ObjRef{Bucket: a.Bucket, ObjectKey: a.Prefix + "Sample/" + c.ID(), Type: "Sample"}
	if e = a.Store.Put(ctx, expired, []byte("{}"), Metadata{AppName: "app", ObjectType: "Sample", TTLSeconds: 1, RequestID: c.ID()}); e != nil {
		t.Fatal(e)
	}
	time.Sleep(1100 * time.Millisecond)
	dst.Value = 42
	if e = reader.Get(&expired, &dst); e == nil || e.Error() != "OBJECT_EXPIRED" || dst.Value != 42 {
		t.Fatal(e, dst)
	}
	if e = a.Sweep(ctx, time.Now().Add(time.Minute)); e != nil {
		t.Fatal(e)
	}
	if _, e = Open(ctx, "127.0.0.1:1", a.Bucket, false, 100); e == nil {
		t.Fatal("unavailable")
	}
}
