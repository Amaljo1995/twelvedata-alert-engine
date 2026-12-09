package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

type Rule struct {
	UserID      string                 `json:"user_id"`
	Symbol      string                 `json:"symbol"`
	Type        string                 `json:"type"`
	Description string                 `json:"description"`
	Params      map[string]interface{} `json:"params"`
}

type Alert struct {
	ID           string    `json:"id"`
	RuleID       string    `json:"rule_id"`
	Symbol       string    `json:"symbol"`
	Message      string    `json:"message"`
	TriggerPrice float64   `json:"trigger_price"`
	TriggerTime  time.Time `json:"trigger_time"`
}

type Stats struct {
	Engine struct {
		TicksProcessed  uint64  `json:"ticks_processed"`
		AlertsTriggered uint64  `json:"alerts_triggered"`
		RulesActive     int     `json:"rules_active"`
		AvgLatencyMs    float64 `json:"avg_latency_ms"`
		P99LatencyMs    float64 `json:"p99_latency_ms"`
	} `json:"engine"`
	Feed struct {
		TicksReceived uint64 `json:"ticks_received"`
		TicksDropped  uint64 `json:"ticks_dropped"`
		Connected     bool   `json:"connected"`
	} `json:"feed"`
	Delivery struct {
		Delivered  uint64 `json:"delivered"`
		Failed     uint64 `json:"failed"`
		Duplicates uint64 `json:"duplicates"`
	} `json:"delivery"`
}

func main() {
	serverURL := flag.String("url", "http://localhost:8080", "Server URL")
	duration := flag.Duration("duration", 60*time.Second, "Test duration")
	numRules := flag.Int("rules", 50, "Number of rules to create")
	tickRate := flag.Int("rate", 10000, "Expected tick rate per second")
	flag.Parse()

	log.Printf("Load Test Configuration:")
	log.Printf("  Server: %s", *serverURL)
	log.Printf("  Duration: %s", *duration)
	log.Printf("  Rules: %d", *numRules)
	log.Printf("  Expected Rate: %d ticks/s", *tickRate)
	log.Println()

	// Wait for server to be ready
	log.Println("Waiting for server...")
	for i := 0; i < 30; i++ {
		resp, err := http.Get(*serverURL + "/healthz")
		if err == nil && resp.StatusCode == 200 {
			resp.Body.Close()
			break
		}
		if i == 29 {
			log.Fatal("Server not ready")
		}
		time.Sleep(1 * time.Second)
	}
	log.Println("Server ready!")

	// Create rules
	log.Printf("Creating %d rules...", *numRules)
	ruleIDs := createRules(*serverURL, *numRules)
	log.Printf("Created %d rules", len(ruleIDs))

	// Get baseline stats
	baseline := getStats(*serverURL)
	log.Printf("Baseline stats:")
	log.Printf("  Ticks: %d", baseline.Engine.TicksProcessed)
	log.Printf("  Alerts: %d", baseline.Engine.AlertsTriggered)
	log.Println()

	// Monitor for duration
	log.Printf("Monitoring for %s...", *duration)
	startTime := time.Now()
	
	var alertsSeen uint64
	var lastTicks uint64
	var lastAlerts uint64
	
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	done := time.After(*duration)

	for {
		select {
		case <-done:
			goto finish
		case <-ticker.C:
			stats := getStats(*serverURL)
			
			ticksDelta := stats.Engine.TicksProcessed - lastTicks
			alertsDelta := stats.Engine.AlertsTriggered - lastAlerts
			
			elapsed := time.Since(startTime).Seconds()
			ticksPerSec := float64(stats.Engine.TicksProcessed-baseline.Engine.TicksProcessed) / elapsed
			alertsPerSec := float64(stats.Engine.AlertsTriggered-baseline.Engine.AlertsTriggered) / elapsed
			
			log.Printf("[%.0fs] Ticks: %d (+%d) | Alerts: %d (+%d) | Rate: %.0f tps, %.0f aps | Latency: p99=%.2fms | Dedup: %d | Dropped: %d",
				elapsed,
				stats.Engine.TicksProcessed,
				ticksDelta,
				stats.Engine.AlertsTriggered,
				alertsDelta,
				ticksPerSec,
				alertsPerSec,
				stats.Engine.P99LatencyMs,
				stats.Delivery.Duplicates,
				stats.Feed.TicksDropped,
			)
			
			lastTicks = stats.Engine.TicksProcessed
			lastAlerts = stats.Engine.AlertsTriggered
			atomic.StoreUint64(&alertsSeen, stats.Engine.AlertsTriggered)
		}
	}

finish:
	// Final stats
	log.Println()
	log.Println("Test complete! Final results:")
	log.Println("=" + string(make([]byte, 60)) + "=")
	
	finalStats := getStats(*serverURL)
	elapsed := time.Since(startTime).Seconds()
	
	totalTicks := finalStats.Engine.TicksProcessed - baseline.Engine.TicksProcessed
	totalAlerts := finalStats.Engine.AlertsTriggered - baseline.Engine.AlertsTriggered
	totalDuplicates := finalStats.Delivery.Duplicates
	totalDropped := finalStats.Feed.TicksDropped
	
	log.Printf("Duration: %.2fs", elapsed)
	log.Printf("Ticks Processed: %d (%.0f/s)", totalTicks, float64(totalTicks)/elapsed)
	log.Printf("Alerts Triggered: %d (%.0f/s)", totalAlerts, float64(totalAlerts)/elapsed)
	log.Printf("Avg Latency: %.2fms", finalStats.Engine.AvgLatencyMs)
	log.Printf("P99 Latency: %.2fms", finalStats.Engine.P99LatencyMs)
	log.Printf("Duplicates Suppressed: %d", totalDuplicates)
	log.Printf("Ticks Dropped: %d", totalDropped)
	
	log.Println()
	log.Println("Test Results:")
	
	// Check for no duplicates
	if totalDuplicates == 0 {
		log.Println("✓ PASS: Zero duplicate alerts delivered")
	} else {
		log.Printf("✗ FAIL: %d duplicate alerts detected", totalDuplicates)
	}
	
	// Check latency
	if finalStats.Engine.P99LatencyMs < 100 {
		log.Printf("✓ PASS: P99 latency under 100ms (%.2fms)", finalStats.Engine.P99LatencyMs)
	} else {
		log.Printf("✗ WARNING: P99 latency high (%.2fms)", finalStats.Engine.P99LatencyMs)
	}
	
	// Check throughput
	throughput := float64(totalTicks) / elapsed
	if throughput > float64(*tickRate)*0.8 {
		log.Printf("✓ PASS: Throughput adequate (%.0f ticks/s)", throughput)
	} else {
		log.Printf("✗ WARNING: Low throughput (%.0f ticks/s, expected ~%d)", throughput, *tickRate)
	}
	
	// Check drops
	dropRate := float64(totalDropped) / float64(totalTicks+totalDropped) * 100
	if dropRate < 1.0 {
		log.Printf("✓ PASS: Low drop rate (%.2f%%)", dropRate)
	} else {
		log.Printf("✗ WARNING: High drop rate (%.2f%%)", dropRate)
	}
	
	log.Println()
	
	// Cleanup
	log.Println("Cleaning up rules...")
	cleanupRules(*serverURL, ruleIDs)
	log.Println("Load test complete!")
}

func createRules(serverURL string, count int) []string {
	var ruleIDs []string
	var mu sync.Mutex
	var wg sync.WaitGroup
	
	// Create rules in parallel
	sem := make(chan struct{}, 10)
	
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			
			rule := Rule{
				UserID:      "loadtest",
				Symbol:      fmt.Sprintf("SYM%04d", idx%100),
				Type:        "price_above",
				Description: fmt.Sprintf("Load test rule %d", idx),
				Params: map[string]interface{}{
					"threshold": 50.0 + float64(idx%100),
				},
			}
			
			data, _ := json.Marshal(rule)
			resp, err := http.Post(serverURL+"/api/rules", "application/json", bytes.NewBuffer(data))
			if err != nil {
				log.Printf("Failed to create rule %d: %v", idx, err)
				return
			}
			defer resp.Body.Close()
			
			if resp.StatusCode != http.StatusCreated {
				log.Printf("Failed to create rule %d: status %d", idx, resp.StatusCode)
				return
			}
			
			var created Rule
			json.NewDecoder(resp.Body).Decode(&created)
			
			mu.Lock()
			ruleIDs = append(ruleIDs, fmt.Sprintf("rule-%d", idx))
			mu.Unlock()
		}(i)
	}
	
	wg.Wait()
	return ruleIDs
}

func cleanupRules(serverURL string, ruleIDs []string) {
	for _, id := range ruleIDs {
		req, _ := http.NewRequest("DELETE", serverURL+"/api/rules/"+id, nil)
		http.DefaultClient.Do(req)
	}
}

func getStats(serverURL string) Stats {
	resp, err := http.Get(serverURL + "/api/stats")
	if err != nil {
		log.Printf("Failed to get stats: %v", err)
		return Stats{}
	}
	defer resp.Body.Close()
	
	var stats Stats
	json.NewDecoder(resp.Body).Decode(&stats)
	return stats
}
