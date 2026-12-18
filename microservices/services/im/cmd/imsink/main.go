// Command imsink runs standalone JetStream IM_EVENTS asynchronous consumers
// for L-tier OpenSearch full-text indexing and ClickHouse OLAP analytics ingestion.
package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/im/internal/pipeline"
	"github.com/go-admin-kit/services/im/internal/sink"
	"github.com/go-admin-kit/services/shared/pkg/graceful"
	"github.com/go-admin-kit/services/shared/pkg/metrics"
	"github.com/nats-io/nats.go"
)

func envOr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return def
}

func main() {
	natsURL := envOr("NATS_URL", "nats://127.0.0.1:4222")
	replicas := envInt("IM_JETSTREAM_REPLICAS", 1)
	batchSize := envInt("IM_SINK_BATCH_SIZE", 200)
	flushMs := envInt("IM_SINK_FLUSH_MS", 500)
	port := envOr("IMSINK_PORT", "8098")

	nc, err := nats.Connect(natsURL, nats.Name("im-event-sink"), nats.MaxReconnects(-1))
	if err != nil {
		log.Fatalf("imsink: nats connect %s: %v", natsURL, err)
	}
	defer nc.Close()

	jsb, err := pipeline.NewNATSJetStreamBackend(context.Background(), nc, pipeline.JetStreamConfig{
		Replicas: replicas,
	})
	if err != nil {
		log.Fatalf("imsink: jetstream init: %v", err)
	}

	stats := sink.NewStats()
	stats.RegisterMetrics()

	workerCtx, cancelWorkers := context.WithCancel(context.Background())
	var stops []func()
	flushInterval := time.Duration(flushMs) * time.Millisecond

	if osURL := strings.TrimSpace(os.Getenv("IM_OPENSEARCH_URL")); osURL != "" {
		osSink := sink.NewOpenSearchSink(sink.OpenSearchSinkConfig{
			BaseURL: osURL,
			Index:   envOr("IM_OPENSEARCH_INDEX", "im-messages"),
			APIKey:  os.Getenv("IM_OPENSEARCH_API_KEY"),
		})
		stopFn, serr := sink.StartRunner(workerCtx, jsb, osSink, stats, batchSize, flushInterval)
		if serr != nil {
			log.Fatalf("imsink: start opensearch sink: %v", serr)
		}
		stops = append(stops, stopFn)
		log.Printf("imsink: opensearch sink active -> %s (index=%s)", osURL, envOr("IM_OPENSEARCH_INDEX", "im-messages"))
	}

	if chURL := strings.TrimSpace(os.Getenv("IM_CLICKHOUSE_URL")); chURL != "" {
		chSink := sink.NewClickHouseSink(sink.ClickHouseSinkConfig{
			BaseURL:  chURL,
			Database: envOr("IM_CLICKHOUSE_DB", "im_analytics"),
			Username: os.Getenv("IM_CLICKHOUSE_USER"),
			Password: os.Getenv("IM_CLICKHOUSE_PASSWORD"),
		})
		stopFn, serr := sink.StartRunner(workerCtx, jsb, chSink, stats, batchSize, flushInterval)
		if serr != nil {
			log.Fatalf("imsink: start clickhouse sink: %v", serr)
		}
		stops = append(stops, stopFn)
		log.Printf("imsink: clickhouse sink active -> %s (db=%s)", chURL, envOr("IM_CLICKHOUSE_DB", "im_analytics"))
	}

	if len(stops) == 0 {
		log.Printf("imsink: warning — neither IM_OPENSEARCH_URL nor IM_CLICKHOUSE_URL is configured; idling for readiness")
	}

	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery())
	metrics.Install(r)
	r.GET("/health/live", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"status": "ok"}) })
	r.GET("/health/ready", func(c *gin.Context) {
		if !nc.IsConnected() {
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "nats disconnected"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "ready"})
	})

	httpSrv := &http.Server{Addr: ":" + port, Handler: r}
	go func() {
		log.Printf("imsink metrics/health listening on :%s", port)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("imsink listen: %v", err)
		}
	}()

	sh := graceful.New(graceful.WithTimeout(10 * time.Second))
	sh.Register("sinks", func(_ context.Context) error {
		cancelWorkers()
		for _, stop := range stops {
			stop()
		}
		return nil
	})
	sh.Register("http", func(ctx context.Context) error {
		return httpSrv.Shutdown(ctx)
	})
	if err := sh.WaitAndShutdown(); err != nil {
		log.Printf("imsink shutdown: %v", err)
	}
}
