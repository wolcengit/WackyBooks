package main

import (
	"log"
	"os"

	"wackybooks/internal/server"
)

func main() {
	addr := os.Getenv("WACKY_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	dir := os.Getenv("WACKY_DATA")
	if dir == "" {
		dir = "data"
	}
	if err := server.Run(addr, dir); err != nil {
		log.Fatal(err)
	}
}
