// Command server runs the fame-quest-tracker API server.
package main

import (
	"log"
	"net/http"
	"os"
	"time"

	"github.com/thrai777/fame-quest-tracker/internal/domain"
	"github.com/thrai777/fame-quest-tracker/internal/server"
)

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	api := server.New(domain.SeedQuests())
	if token := os.Getenv("FQT_API_TOKEN"); token != "" {
		// 外部公開時は PATCH に X-API-Token ヘッダーを必須にする。
		// 未設定ならローカル開発用に認証なしで動く。
		api.SetAPIToken(token)
		log.Print("API token authentication enabled for PATCH")
	}

	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           api.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	log.Printf("fame-quest-tracker listening on :%s", port)
	if err := srv.ListenAndServe(); err != nil {
		log.Fatalf("server error: %v", err)
	}
}
