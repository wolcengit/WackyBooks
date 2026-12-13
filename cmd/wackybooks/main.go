package main

import (
	"log/slog"
	"os"
	"strings"

	"wackybooks/internal/server"
)

func main() {
	var level slog.Level
	if value := strings.TrimSpace(os.Getenv("WACKY_LOG_LEVEL")); value != "" {
		if err := level.UnmarshalText([]byte(value)); err != nil {
			slog.Warn("invalid WACKY_LOG_LEVEL, using INFO")
			level = slog.LevelInfo
		}
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level})))
	addr := os.Getenv("WACKY_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	dir := os.Getenv("WACKY_DATA")
	if dir == "" {
		dir = "data"
	}
	if err := server.Run(addr, dir); err != nil {
		slog.Error("server_stopped", "error", err)
		os.Exit(1)
	}
}
