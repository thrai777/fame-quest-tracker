package main

import "testing"

func TestListenAddr(t *testing.T) {
	tests := []struct {
		host, port, want string
	}{
		{"", "8080", ":8080"},
		{"127.0.0.1", "18080", "127.0.0.1:18080"},
		{"::1", "8080", "[::1]:8080"},
	}
	for _, tt := range tests {
		if got := listenAddr(tt.host, tt.port); got != tt.want {
			t.Errorf("listenAddr(%q, %q) = %q, want %q", tt.host, tt.port, got, tt.want)
		}
	}
}

func TestDefaultBindHost(t *testing.T) {
	tests := []struct {
		authConfigured bool
		envHost, want  string
	}{
		// 認証なし・未設定: ループバックに閉じる
		{false, "", "127.0.0.1"},
		// 認証あり・未設定: 全インターフェース（Cloud Run）
		{true, "", ""},
		// 明示指定は常に優先
		{false, "0.0.0.0", "0.0.0.0"},
		{true, "127.0.0.1", "127.0.0.1"},
	}
	for _, tt := range tests {
		if got := defaultBindHost(tt.authConfigured, tt.envHost); got != tt.want {
			t.Errorf("defaultBindHost(%v, %q) = %q, want %q",
				tt.authConfigured, tt.envHost, got, tt.want)
		}
	}
}
