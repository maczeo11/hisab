package main

import (
	"context"
	"log"
	"net/http"
	"os"

	"hisab/internal/ai"
	"hisab/internal/api"
	"hisab/internal/bus"
	"hisab/internal/reconcile"
	"hisab/internal/store"
)

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// handle shutdown
	go func() {
		// simple signal handling via context cancel on program exit
		_ = ctx
	}()

	st, err := store.NewFromEnv(ctx)
	if err != nil {
		log.Printf("store init warning: %v (using mem fallback)", err)
		st = &store.Store{}
	}
	if st.Pool != nil {
		log.Printf("postgres connected: %s", st.DSN)
		defer st.Pool.Close()
	} else {
		log.Printf("postgres not reachable, using in-memory store (%s)", st.DSN)
	}

	inv := ai.NewInvestigatorFromEnv()
	if llm, ok := inv.(*ai.LLMInvestigator); ok {
		log.Printf("LLM investigator enabled: model=%s base=%s", llm.Model, llm.BaseURL)
	} else {
		log.Printf("using mock investigator (set LLM_API_KEY to enable LLM)")
	}

	// bus: redpanda if BUS=redpanda else NopBus (keeps `make up` one-command)
	b := bus.NewFromEnv()
	if b.Enabled() {
		log.Printf("bus enabled: brokers topic payments")
	} else {
		log.Printf("bus disabled: using in-process reconcile (set BUS=redpanda to enable)")
	}

	// start reconciler ticker with cancellable context
	rec := reconcile.New(st)
	rec.Start(ctx)
	log.Printf("reconciler ticker %s", rec.Interval)
	// start bus consumer (no-op if NopBus)
	bus.StartConsumer(ctx, b, rec.Reconcile)
	defer b.Close()
	defer cancel()

	srv := api.NewWithBus(inv, st, rec, b)
	log.Printf("Hisab listening on :%s", port)
	if err := http.ListenAndServe(":"+port, srv.Routes()); err != nil {
		log.Fatal(err)
	}
}
