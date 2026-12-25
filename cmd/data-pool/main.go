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
	r, e := datapool.Open(s.Capacity, s.TTL)
	if e != nil {
		log.Fatal(e)
	}
	defer r.Close()
	dp := datapool.Server{Arena: r, Settings: s, App: a}
	if e = dp.Run(ctx); e != nil {
		log.Fatal(e)
	}
	config.Health(ctx, func() bool { return true })
	<-ctx.Done()
}
