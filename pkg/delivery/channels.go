package delivery

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"sync"

	"github.com/amal-jose/hackathon-alert-engine/pkg/engine"
)

// LogChannel delivers alerts to stdout
type LogChannel struct{}

func NewLogChannel() *LogChannel {
	return &LogChannel{}
}

func (c *LogChannel) Name() string {
	return "log"
}

func (c *LogChannel) Send(alert *engine.Alert) error {
	data, _ := json.Marshal(alert)
	log.Printf("[ALERT] %s\n", string(data))
	return nil
}

// WebhookChannel delivers alerts via HTTP webhook
type WebhookChannel struct {
	url    string
	secret string
	client *http.Client
}

func NewWebhookChannel(url, secret string) *WebhookChannel {
	return &WebhookChannel{
		url:    url,
		secret: secret,
		client: &http.Client{},
	}
}

func (c *WebhookChannel) Name() string {
	return "webhook"
}

func (c *WebhookChannel) Send(alert *engine.Alert) error {
	data, err := json.Marshal(alert)
	if err != nil {
		return fmt.Errorf("marshal failed: %w", err)
	}

	req, err := http.NewRequest("POST", c.url, bytes.NewBuffer(data))
	if err != nil {
		return fmt.Errorf("create request failed: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	if c.secret != "" {
		// Simple signing - in production use HMAC
		req.Header.Set("X-Alert-Secret", c.secret)
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return fmt.Errorf("webhook returned %d", resp.StatusCode)
	}

	return nil
}

// SSEChannel delivers alerts via Server-Sent Events
type SSEChannel struct {
	clients   map[chan *engine.Alert]bool
	mu        sync.RWMutex
	broadcast chan *engine.Alert
}

func NewSSEChannel() *SSEChannel {
	c := &SSEChannel{
		clients:   make(map[chan *engine.Alert]bool),
		broadcast: make(chan *engine.Alert, 100),
	}

	go c.broadcaster()

	return c
}

func (c *SSEChannel) Name() string {
	return "sse"
}

func (c *SSEChannel) Send(alert *engine.Alert) error {
	select {
	case c.broadcast <- alert:
		return nil
	default:
		return fmt.Errorf("broadcast channel full")
	}
}

func (c *SSEChannel) Subscribe() <-chan *engine.Alert {
	ch := make(chan *engine.Alert, 10)
	c.mu.Lock()
	c.clients[ch] = true
	c.mu.Unlock()
	return ch
}

func (c *SSEChannel) Unsubscribe(ch <-chan *engine.Alert) {
	c.mu.Lock()
	// Convert receive-only channel to bidirectional for map lookup
	for client := range c.clients {
		if client == ch {
			delete(c.clients, client)
			break
		}
	}
	c.mu.Unlock()
}

func (c *SSEChannel) broadcaster() {
	for alert := range c.broadcast {
		c.mu.RLock()
		for client := range c.clients {
			select {
			case client <- alert:
			default:
				// Client slow, skip
			}
		}
		c.mu.RUnlock()
	}
}
