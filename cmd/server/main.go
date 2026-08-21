package main

import (
	"context"
	"log"
	"net/http"
	"os"

	"hisab/internal/ai"
	"hisab/internal/api"
	"hisab/internal/reconcile"
	"hisab/internal/store"
)

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	ctx := context.Background()
	st, err := store.NewFromEnv(ctx)
	if err != nil {
		log.Printf("store init warning: %v (using mem fallback)", err)
		st = &store.Store{}
	}
	if st.Pool != nil {
		log.Printf("postgres connected: %s", st.DSN)
	} else {
		log.Printf("postgres not reachable, using in-memory store (%s)", st.DSN)
	}

	inv := ai.NewInvestigatorFromEnv()
	if _, ok := inv.(*ai.LLMInvestigator); ok {
		log.Printf("LLM investigator enabled: provider=%s model=%s base=%s", os.Getenv("LLM_PROVIDER"), os.Getenv("LLM_MODEL"), os.Getenv("LLM_BASE_URL"))
	} else {
		log.Printf("using mock investigator (set LLM_PROVIDER=openai and LLM_API_KEY to enable LLM)")
	}

	// start reconciler ticker
	rec := reconcile.New(st)
	rec.Start(ctx)
	log.Printf("reconciler ticker %s", rec.Interval)

	srv := api.NewWithReconciler(inv, st, rec)
	log.Printf("Hisab listening on :%s", port)
	if err := http.ListenAndServe(":"+port, srv.Routes()); err != nil {
		log.Fatal(err)
	}
}
