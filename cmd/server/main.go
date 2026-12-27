// Command server runs the fame-quest-tracker API server.
package main

import (
	"context"
	"log"
	"net"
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

	// Googleログイン: どれか1つでも設定されていれば全部必須。
	// 公開構成（FQT_DATABASE_URL あり）で未設定なら、うっかり
	// 無認証公開しないよう起動を拒否する（フェイルクローズ）。
	// ローカル開発（ファイル保存・認証なし）は今までどおり。
	auth := &server.GoogleAuth{
		ClientID:      os.Getenv("FQT_GOOGLE_CLIENT_ID"),
		ClientSecret:  os.Getenv("FQT_GOOGLE_CLIENT_SECRET"),
		AllowedEmail:  os.Getenv("FQT_ALLOWED_EMAIL"),
		SessionSecret: os.Getenv("FQT_SESSION_SECRET"),
		RedirectURL:   os.Getenv("FQT_OAUTH_REDIRECT_URL"),
	}
	authConfigured := auth.ClientID != "" || auth.ClientSecret != "" ||
		auth.AllowedEmail != "" || auth.SessionSecret != "" ||
		auth.RedirectURL != ""
	if authConfigured {
		if err := auth.Validate(); err != nil {
			log.Fatalf("認証設定が不正です: %v", err)
		}
	} else if os.Getenv("FQT_DATABASE_URL") != "" {
		log.Fatal("公開構成（FQT_DATABASE_URL 設定時）ではGoogleログインの設定が必須です")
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

	if authConfigured {
		api.SetGoogleAuth(auth)
		log.Print("Google login enabled")
	} else {
		log.Print("authentication disabled (local development)")
	}

	// 待受ホスト: FQT_BIND_HOST があればそれを使う。未設定の
	// 既定は、認証あり（Cloud Run等の公開構成）なら全インター
	// フェース、認証なし（ローカル開発）ならループバックのみ。
	// 認証なしで全インターフェースに開くと、ネットワークから
	// 到達できる第三者が編集・削除できてしまうため。コンテナ内
	// ローカルモード等で外から繋ぎたい場合は FQT_BIND_HOST を
	// 明示する（その場合は認証なし公開になる点に注意）。
	bindHost := defaultBindHost(authConfigured, os.Getenv("FQT_BIND_HOST"))
	if !authConfigured && bindHost != "127.0.0.1" && bindHost != "::1" && bindHost != "localhost" {
		log.Printf("警告: 認証なしで %s に待ち受けます。ネットワークから到達できる利用者は全データを編集・削除できます", bindHost)
	}
	addr := listenAddr(bindHost, port)
	srv := &http.Server{
		Addr:              addr,
		Handler:           api.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	log.Printf("fame-quest-tracker listening on %s", addr)
	if err := srv.ListenAndServe(); err != nil {
		log.Fatalf("server error: %v", err)
	}
}

// listenAddr returns the TCP listen address for the given bind host
// and port. An empty host listens on all interfaces.
func listenAddr(host, port string) string {
	return net.JoinHostPort(host, port)
}

// defaultBindHost resolves the bind host: an explicit
// FQT_BIND_HOST always wins; otherwise authenticated (public)
// deployments listen on all interfaces, while unauthenticated
// local development is confined to loopback so that reaching the
// port over the network does not grant edit/delete access.
func defaultBindHost(authConfigured bool, envHost string) string {
	if envHost != "" {
		return envHost
	}
	if authConfigured {
		return ""
	}
	return "127.0.0.1"
}
