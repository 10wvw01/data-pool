package datapool

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/10wvw01/node-scheduler/common/app"
	"github.com/10wvw01/node-scheduler/common/config"
	c "github.com/10wvw01/node-scheduler/common/contract"
	"github.com/10wvw01/node-scheduler/common/ipc"
	"log"
	"os"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"
)

type Config struct {
	Endpoint string `json:"endpoint"`
	TLS      bool   `json:"use_tls"`
	Bucket   string `json:"bucket"`
	Prefix   string `json:"prefix"`
	TTL      int64  `json:"ttl_seconds"`
	Cleanup  bool   `json:"cleanup_enabled"`
	Scan     int64  `json:"scan_interval_seconds"`
	Grace    int64  `json:"delete_grace_seconds"`
	Ack      int64  `json:"event_ack_timeout_ms"`
}

func Load(file string, s config.Service) (Config, error) {
	var p Config
	b, e := os.ReadFile(file)
	if e != nil {
		return p, e
	}
	budget := config.Duration("CALLBACK_BUDGET", 5*time.Second)
	skew := config.Duration("CLOCK_SKEW", time.Second)
	if json.Unmarshal(b, &p) != nil || p.Endpoint == "" || p.Bucket == "" || !strings.HasSuffix(p.Prefix, "/") || strings.HasPrefix(p.Prefix, "/") || path.Clean(p.Prefix)+"/" != p.Prefix || strings.Contains(p.Prefix, "..") || p.TTL <= int64((budget+skew)/time.Second) || p.TTL > 1<<32 || p.Scan <= 0 || p.Scan > 1<<32 || p.Grace > 1<<32 || p.Grace < int64((s.RPC+skew+time.Second-1)/time.Second) || p.Ack <= 0 || p.Ack >= s.RPC.Milliseconds() {
		return p, errors.New("INVALID_POOL_CONFIG")
	}
	return p, nil
}

type subscriber struct {
	l    ipc.Link
	acks chan ipc.Frame
}
type Server struct {
	Settings config.Service
	App      *app.App
	Store    Store
	Config
	mu       sync.Mutex
	sub      *subscriber
	busy     bool
	stopping bool
	drain    context.CancelFunc
	writes   sync.WaitGroup
}

func (s *Server) trigger(t string) (app.Trigger, bool) {
	for _, o := range s.App.Objects {
		if o.Type == t {
			return o.Event, true
		}
	}
	return app.Trigger{}, false
}

var uuid = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")

func (s *Server) valid(r ObjRef) bool {
	_, ok := s.trigger(r.Type)
	prefix := s.Prefix + r.Type + "/"
	return ok && r.Bucket == s.Bucket && strings.HasPrefix(r.ObjectKey, prefix) && uuid.MatchString(strings.TrimPrefix(r.ObjectKey, prefix))
}
func (s *Server) subscribe(ctx context.Context, l ipc.Link, f ipc.Frame) (any, error) {
	var q ipc.PoolHello
	if f.Decode(&q) != nil || q.SHA != s.App.SHA {
		return nil, errors.New("CONFIG_MISMATCH")
	}
	sub := &subscriber{l, make(chan ipc.Frame, 1)}
	s.mu.Lock()
	if s.sub != nil {
		s.mu.Unlock()
		return nil, errors.New("ALREADY_SUBSCRIBED")
	}
	e := l.WriteFrame(f.Reply(ipc.PoolHello{App: s.App.Name, SHA: s.App.SHA, Ready: true, Subscribed: true}, nil))
	if e == nil {
		l.SetDeadline(time.Time{})
		s.sub = sub
	}
	s.mu.Unlock()
	if e != nil {
		return nil, ipc.Handled
	}
	defer func() { s.mu.Lock(); s.sub = nil; s.mu.Unlock(); close(sub.acks) }()
	stop := context.AfterFunc(ctx, func() { l.Close() })
	defer stop()
	for {
		a, e := l.ReadFrame()
		if e != nil {
			return nil, ipc.Handled
		}
		select {
		case sub.acks <- a:
		default:
			return nil, ipc.Handled
		}
	}
}
func (s *Server) put(ctx context.Context, f ipc.Frame) (any, error) {
	var q ipc.PutObjectRequest
	if f.Decode(&q) != nil || !q.Source.Valid() || len(q.Data) > s.Settings.Object || !json.Valid(q.Data) || !strings.HasPrefix(strings.TrimSpace(string(q.Data)), "{") {
		return nil, errors.New("INVALID_OBJECT")
	}
	event, ok := s.trigger(q.ObjectType)
	if !ok {
		return nil, errors.New("INVALID_OBJECT")
	}
	s.mu.Lock()
	sub := s.sub
	if s.stopping || s.busy || sub == nil {
		s.mu.Unlock()
		return nil, errors.New("EVENT_BACKPRESSURE")
	}
	s.writes.Add(1)
	defer s.writes.Done()
	s.busy = true
	s.mu.Unlock()
	defer func() { s.mu.Lock(); s.busy = false; s.mu.Unlock() }()
	r := ObjRef{Bucket: s.Bucket, ObjectKey: s.Prefix + q.ObjectType + "/" + c.ID(), Type: q.ObjectType}
	h := Metadata{AppName: s.App.Name, ObjectType: q.ObjectType, RequestID: f.RequestID, TTLSeconds: s.TTL}
	if e := s.Store.Put(ctx, r, q.Data, h); e != nil {
		return nil, e
	}
	ev := ipc.EventDTO{AppName: s.App.Name, Category: event.Category, Type: event.Type, Objs: []ObjRef{r}, Source: q.Source}
	out := ipc.PutObjectResponse{Committed: true, ObjRef: &r}
	defer func() {
		log.Printf("committed=true notified=%t request=%s bucket=%s key=%s type=%s source=%+v", out.Notified, f.RequestID, r.Bucket, r.ObjectKey, r.Type, q.Source)
	}()
	timeout := time.Duration(s.Ack) * time.Millisecond
	sub.l.SetWriteDeadline(time.Now().Add(timeout))
	if sub.l.WriteFrame(ipc.New("EVENT", f.RequestID, s.App.Name, ev)) == nil {
		select {
		case a := <-sub.acks:
			var ack ipc.EventAckDTO
			if a.RequestID == f.RequestID && a.AppName == s.App.Name && a.Type == "EVENT_ACK" && a.Error == nil && a.Decode(&ack) == nil && ack.Category == ev.Category && ack.Type == ev.Type && ack.ObjRef == r {
				if ack.Accepted {
					out.Notified = true
					return out, nil
				}
				if ack.Code != "" {
					return out, errors.New(ack.Code)
				}
			}
		case <-time.After(timeout):
		case <-ctx.Done():
		}
	}
	sub.l.Close()
	return out, errors.New("NOTIFY_ERROR")
}
func (s *Server) metadata(r ObjRef, h Metadata) bool {
	return h.AppName == s.App.Name && h.ObjectType == r.Type && h.RequestID != "" && h.TTLSeconds > 0 && h.TTLSeconds <= 1<<32 && !h.LastModified.IsZero()
}
func (s *Server) handle(ctx context.Context, l ipc.Link, f ipc.Frame) (any, error) {
	if f.AppName != s.App.Name && !(f.AppName == "" && f.Type == "DP_HELLO") {
		return nil, errors.New("APP_SCOPE_MISMATCH")
	}
	if f.Type == "SUBSCRIBE_EVENTS" {
		return s.subscribe(ctx, l, f)
	}
	ctx, cancel := context.WithTimeout(ctx, s.Settings.RPC)
	defer cancel()
	switch f.Type {
	case "DP_HELLO", "DP_HEARTBEAT":
		s.mu.Lock()
		defer s.mu.Unlock()
		return ipc.PoolHello{App: s.App.Name, SHA: s.App.SHA, Ready: true, Subscribed: s.sub != nil}, nil
	case "PUT_OBJECT":
		return s.put(ctx, f)
	case "GET_OBJECT":
		var q ipc.GetObjectRequest
		if f.Decode(&q) != nil || !s.valid(q.ObjRef) {
			return nil, errors.New("INVALID_REF")
		}
		start := time.Now()
		b, h, e := s.Store.Get(ctx, q.ObjRef)
		if e != nil {
			return nil, e
		}
		if !s.metadata(q.ObjRef, h) {
			return nil, errors.New("TYPE_MISMATCH")
		}
		if !start.Before(h.LastModified.Add(time.Duration(h.TTLSeconds) * time.Second)) {
			return nil, errors.New("OBJECT_EXPIRED")
		}
		if int64(len(b)) != h.SizeBytes || !json.Valid(b) {
			return nil, errors.New("STORAGE_UNAVAILABLE")
		}
		return ipc.GetObjectResponse{ObjectType: h.ObjectType, Data: b}, nil
	}
	return nil, errors.New("UNKNOWN_MESSAGE_TYPE")
}
func (s *Server) Sweep(ctx context.Context, now time.Time) error {
	if !s.Cleanup {
		return nil
	}
	for after := ""; ; {
		p, e := s.Store.List(ctx, s.Prefix, after)
		if e != nil {
			return e
		}
		for _, r := range p.Items {
			if !s.valid(r) {
				continue
			}
			var h Metadata
			if st, ok := s.Store.(*MinIOStore); ok {
				h, e = st.stat(ctx, r)
			} else {
				_, h, e = s.Store.Get(ctx, r)
			}
			if e != nil {
				log.Print(e)
				continue
			}
			if s.metadata(r, h) && !now.Before(h.LastModified.Add(time.Duration(h.TTLSeconds+s.Grace)*time.Second)) {
				e = s.Store.Delete(ctx, r)
				log.Printf("delete=%s err=%v", r.ObjectKey, e)
			}
		}
		if p.Next == "" {
			return nil
		}
		after = p.Next
	}
}
func (s *Server) Run(ctx context.Context) error {
	if s.Cleanup {
		go func() {
			t := time.NewTicker(time.Duration(s.Scan) * time.Second)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case now := <-t.C:
					if e := s.Sweep(ctx, now); e != nil {
						log.Print(e)
					}
				}
			}
		}()
	}
	work, cancel := context.WithCancel(context.WithoutCancel(ctx))
	s.drain = cancel
	e := ipc.Serve(ctx, s.Settings, s.Settings.Pool, func(l ipc.Link, f ipc.Frame) (any, error) { return s.handle(work, l, f) })
	if e != nil {
		cancel()
		return e
	}
	go func() { <-ctx.Done(); s.Shutdown() }()
	return nil
}
func (s *Server) Shutdown() {
	s.mu.Lock()
	s.stopping = true
	s.mu.Unlock()
	done := make(chan struct{})
	go func() { s.writes.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(s.Settings.RPC):
	}
	s.drain()
}
