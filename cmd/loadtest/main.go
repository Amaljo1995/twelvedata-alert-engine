package main

import (
	"bytes"
	"context"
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

func rssMB() float64 {
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0
	}
	var kb float64
	for _, line := range bytes.Split(b, []byte("\n")) {
		if bytes.HasPrefix(line, []byte("VmRSS:")) {
			if _, err := fmt.Sscanf(string(line), "VmRSS: %f", &kb); err == nil {
				return kb / 1024
			}
		}
	}
	return 0
}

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
				req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, *base+"/users/"+user+"/rules", bytes.NewReader(b))
				req.Header.Set("Content-Type", "application/json")
				resp, err := client.Do(req)
				if err != nil {
					return
				}
				_ = resp.Body.Close()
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

	tickStart := time.Now()
	batch := make([]map[string]any, 0, 100)
	accepted := 0
	var httpErrs int
	for i := 0; i < *ticks; i++ {
		sym := symbols[i%len(symbols)]
		batch = append(batch, map[string]any{
			"symbol": sym,
			"price":  1.0 + float64(i%100)*0.01,
			// placeholder; stamped with wall clock at send time below
			"timestamp": "",
			"_i":        i,
		})
		if len(batch) == 100 || i == *ticks-1 {
			now := time.Now().UTC()
			for j := range batch {
				batch[j]["timestamp"] = now.Add(time.Duration(j) * time.Microsecond).Format("2006-01-02T15:04:05.000000Z")
				delete(batch[j], "_i")
			}
			payload, _ := json.Marshal(map[string]any{"ticks": batch})
			req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, *base+"/eval/ticks", bytes.NewReader(payload))
			req.Header.Set("Content-Type", "application/json")
			resp, err := client.Do(req)
			if err != nil {
				httpErrs++
			} else {
				var out struct {
					Accepted int    `json:"accepted"`
					Error    string `json:"error"`
				}
				_ = json.NewDecoder(resp.Body).Decode(&out)
				_ = resp.Body.Close()
				if resp.StatusCode >= 300 {
					httpErrs++
					if httpErrs <= 3 {
						fmt.Printf("eval_ticks status=%d err=%q\n", resp.StatusCode, out.Error)
					}
				} else {
					accepted += out.Accepted
				}
			}
			batch = batch[:0]
		}
	}
	fmt.Printf("eval_http_errors=%d\n", httpErrs)
	dur := time.Since(tickStart)
	fmt.Printf("ticks_accepted=%d dur=%s rate=%.0f/s\n", accepted, dur, float64(accepted)/dur.Seconds())
	if accepted > 0 {
		fmt.Printf("avg_tick_batch_latency_ms=%.2f (client RTT; server tick-to-alert on /metrics)\n", dur.Seconds()*1000/float64((accepted+99)/100))
	}
	runtime.ReadMemStats(&mem)
	fmt.Printf("heap_alloc_mb_after=%.1f client_rss_mb=%.1f\n", float64(mem.HeapAlloc)/1024/1024, rssMB())
}
