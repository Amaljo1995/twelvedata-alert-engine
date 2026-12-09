package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// Client provides metrics collection
type Client struct {
	ticksProcessed  prometheus.Counter
	alertsTriggered prometheus.Counter
	rulesActive     prometheus.Gauge
	tickLatency     prometheus.Histogram
	deliveryLatency prometheus.Histogram
	feedDropped     prometheus.Counter
	dedupSuppressed prometheus.Counter
	queueDepth      prometheus.Gauge
}

// NewClient creates a new metrics client
func NewClient() *Client {
	return &Client{
		ticksProcessed: promauto.NewCounter(prometheus.CounterOpts{
			Name: "alert_engine_ticks_processed_total",
			Help: "Total number of ticks processed",
		}),
		alertsTriggered: promauto.NewCounter(prometheus.CounterOpts{
			Name: "alert_engine_alerts_triggered_total",
			Help: "Total number of alerts triggered",
		}),
		rulesActive: promauto.NewGauge(prometheus.GaugeOpts{
			Name: "alert_engine_rules_active",
			Help: "Number of active rules",
		}),
		tickLatency: promauto.NewHistogram(prometheus.HistogramOpts{
			Name:    "alert_engine_tick_latency_seconds",
			Help:    "Latency from tick received to alert generated",
			Buckets: []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1.0},
		}),
		deliveryLatency: promauto.NewHistogram(prometheus.HistogramOpts{
			Name:    "alert_engine_delivery_latency_seconds",
			Help:    "Alert delivery latency",
			Buckets: []float64{0.01, 0.05, 0.1, 0.25, 0.5, 1.0, 2.5, 5.0, 10.0},
		}),
		feedDropped: promauto.NewCounter(prometheus.CounterOpts{
			Name: "alert_engine_feed_dropped_total",
			Help: "Total number of ticks dropped from feed",
		}),
		dedupSuppressed: promauto.NewCounter(prometheus.CounterOpts{
			Name: "alert_engine_dedup_suppressed_total",
			Help: "Total number of duplicate alerts suppressed",
		}),
		queueDepth: promauto.NewGauge(prometheus.GaugeOpts{
			Name: "alert_engine_queue_depth",
			Help: "Current queue depth",
		}),
	}
}

func (c *Client) IncTicksProcessed() {
	c.ticksProcessed.Inc()
}

func (c *Client) IncAlertsTriggered() {
	c.alertsTriggered.Inc()
}

func (c *Client) SetRulesActive(count int) {
	c.rulesActive.Set(float64(count))
}

func (c *Client) ObserveLatency(seconds float64) {
	c.tickLatency.Observe(seconds)
}

func (c *Client) ObserveDeliveryLatency(seconds float64) {
	c.deliveryLatency.Observe(seconds)
}

func (c *Client) IncFeedDropped() {
	c.feedDropped.Inc()
}

func (c *Client) IncDedupSuppressed() {
	c.dedupSuppressed.Inc()
}

func (c *Client) SetQueueDepth(depth int) {
	c.queueDepth.Set(float64(depth))
}
