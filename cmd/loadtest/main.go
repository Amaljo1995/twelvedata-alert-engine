package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

func main() {
	base := flag.String("url", "http://localhost:8080", "engine base URL")
	users := flag.Int("users", 200, "number of users")
	rulesPerUser := flag.Int("rules", 10, "rules per user")
	ticks := flag.Int("ticks", 5000, "EVAL ticks to send")
	flag.Parse()

	client := &http.Client{Timeout: 30 * time.Second}
	symbols := []string{"EVAL:LT0", "EVAL:LT1", "EVAL:LT2", "EVAL:LT3", "EVAL:LT4", "EVAL:LT5", "EVAL:LT6", "EVAL:LT7"}

	var created int64
	var wg sync.WaitGroup
	sem := make(chan struct{}, 32)
	start := time.Now()
	for u := 0; u < *users; u++ {
		user := fmt.Sprintf("load-u-%d", u)
		for r := 0; r < *rulesPerUser; r++ {
			wg.Add(1)
			sem <- struct{}{}
			go func(user string, r int) {
				defer wg.Done()
				defer func() { <-sem }()
				sym := symbols[r%len(symbols)]
				body := map[string]any{
					"name":    fmt.Sprintf("r-%d", r),
					"symbols": []string{sym},
					"condition": map[string]any{
						"left":  map[string]any{"price": map[string]any{}},
						"op":    "gt",
						"right": map[string]any{"value": 0},
					},
				}
				b, _ := json.Marshal(body)
				req, _ := http.NewRequest(http.MethodPost, *base+"/users/"+user+"/rules", bytes.NewReader(b))
				req.Header.Set("Content-Type", "application/json")
				resp, err := client.Do(req)
				if err != nil {
					return
				}
				resp.Body.Close()
				if resp.StatusCode == 201 {
					atomic.AddInt64(&created, 1)
				}
			}(user, r)
		}
	}
	wg.Wait()
	fmt.Printf("created_rules=%d in %s\n", created, time.Since(start))

	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	fmt.Printf("heap_alloc_mb=%.1f num_goroutine=%d\n", float64(mem.HeapAlloc)/1024/1024, runtime.NumGoroutine())

	token := os.Getenv("EVAL_TOKEN")
	if token == "" {
		token = "dev-token"
	}
	tickStart := time.Now()
	batch := make([]map[string]any, 0, 100)
	accepted := 0
	for i := 0; i < *ticks; i++ {
		sym := symbols[i%len(symbols)]
		batch = append(batch, map[string]any{
			"symbol":    sym,
			"price":     1.0 + float64(i%100)*0.01,
			"timestamp": time.Unix(1_700_000_000+int64(i), 0).UTC().Format("2006-01-02T15:04:05.000Z"),
		})
		if len(batch) == 100 || i == *ticks-1 {
			payload, _ := json.Marshal(map[string]any{"ticks": batch})
			req, _ := http.NewRequest(http.MethodPost, *base+"/eval/ticks", bytes.NewReader(payload))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+token)
			resp, err := client.Do(req)
			if err == nil {
				var out struct {
					Accepted int `json:"accepted"`
				}
				_ = json.NewDecoder(resp.Body).Decode(&out)
				resp.Body.Close()
				accepted += out.Accepted
			}
			batch = batch[:0]
		}
	}
	fmt.Printf("ticks_accepted=%d dur=%s rate=%.0f/s\n", accepted, time.Since(tickStart), float64(accepted)/time.Since(tickStart).Seconds())
	runtime.ReadMemStats(&mem)
	fmt.Printf("heap_alloc_mb_after=%.1f\n", float64(mem.HeapAlloc)/1024/1024)
}
