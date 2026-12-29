package main

import (
	"context"
	"github.com/10wvw01/data-pool/pkg/datapool"
	"github.com/10wvw01/node-scheduler/common/app"
	"github.com/10wvw01/node-scheduler/common/config"
	"log"
	"os/signal"
	"syscall"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer cancel()
	s := config.Read()
	a, e := app.Load(s.App)
	if e != nil {
		log.Fatal(e)
	}
	p, e := datapool.Load(config.Env("DATA_POOL_CONFIG_PATH", "/opt/pheromone/config/pool.json"), s)
	if e != nil {
		log.Fatal(e)
	}
	r, e := datapool.Open(ctx, p.Endpoint, p.Bucket, p.TLS, s.Object)
	if e != nil {
		log.Fatal(e)
	}
	publisher, e := datapool.OpenKafka(ctx, s.RPC)
	if e != nil { log.Fatal(e) }
	defer publisher.Close()
	dp := datapool.Server{Store: r, Config: p, Settings: s, App: a, Publish: publisher.Publish}
	if e = dp.Run(ctx); e != nil {
		log.Fatal(e)
	}
	config.Health(ctx, func() bool { return true })
	<-ctx.Done()
	dp.Shutdown()
}
