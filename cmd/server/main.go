// Command server runs the fame-quest-tracker API server.
package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/thrai777/fame-quest-tracker/internal/server"
)

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	// FQT_DATABASE_URL (Postgres, e.g. Neon) takes precedence over
	// the local JSON data file.
	var api *server.Server
	if databaseURL := os.Getenv("FQT_DATABASE_URL"); databaseURL != "" {
		var err error
		api, err = server.NewWithDatabaseURL(context.Background(), databaseURL)
		if err != nil {
			log.Fatalf("データベースを開けません: %v", err)
		}
		log.Print("storage: postgres")
	} else {
		dataFile := os.Getenv("FQT_DATA_FILE")
		if dataFile == "" {
			dataFile = "data/quests.json"
		}
		var err error
		api, err = server.NewWithDataFile(dataFile)
		if err != nil {
			log.Fatalf("データファイルを開けません: %v", err)
		}
		log.Printf("storage: file (%s)", dataFile)
	}

	if token := os.Getenv("FQT_API_TOKEN"); token != "" {
		// 外部公開時は変更系リクエストに X-API-Token ヘッダーを必須にする。
		// 未設定ならローカル開発用に認証なしで動く。
		api.SetAPIToken(token)
		log.Print("API token authentication enabled for mutating requests")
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
