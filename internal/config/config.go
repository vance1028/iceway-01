package config

import (
	"encoding/json"
	"os"
	"strconv"
)

// Config holds runtime configuration for the booking coordination service.
type Config struct {
	HTTPAddr        string `json:"http_addr"`
	WorkerIntervalS int    `json:"worker_interval_s"`
}

// Default returns the built-in configuration. The service listens on port
// 56186 by default and sweeps for expired allocations every 30 seconds.
func Default() Config {
	return Config{
		HTTPAddr:        ":56186",
		WorkerIntervalS: 30,
	}
}

// Load resolves configuration from, in order of precedence: built-in defaults,
// an optional JSON file (path argument or ARCTIC_CONFIG env var), and finally
// environment-variable overrides. The service always boots even if no file is
// present, which keeps the binary self-contained.
func Load(path string) Config {
	c := Default()
	if path == "" {
		path = os.Getenv("ARCTIC_CONFIG")
	}
	if path != "" {
		if b, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(b, &c)
		}
	}
	if addr := os.Getenv("ARCTIC_HTTP_ADDR"); addr != "" {
		c.HTTPAddr = addr
	}
	if v := os.Getenv("ARCTIC_WORKER_INTERVAL_S"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			c.WorkerIntervalS = n
		}
	}
	if c.HTTPAddr == "" {
		c.HTTPAddr = ":56186"
	}
	if c.WorkerIntervalS <= 0 {
		c.WorkerIntervalS = 30
	}
	return c
}
