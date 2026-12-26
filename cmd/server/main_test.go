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
