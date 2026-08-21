package main

import (
	"log"
	"net/http"
	"os"

	"hisab/internal/ai"
	"hisab/internal/api"
)

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	inv := &ai.MockInvestigator{}
	// TODO: switch to LLM investigator when LLM_PROVIDER is set

	srv := api.New(inv)

	log.Printf("Hisab listening on :%s", port)
	if err := http.ListenAndServe(":"+port, srv.Routes()); err != nil {
		log.Fatal(err)
	}
}
