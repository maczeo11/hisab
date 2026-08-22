//go:build !kafka

package bus

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"
)

func initKafkaWriter(k *KafkaBus) error {
	// No kafka-go dependency in default build — use NopBus path.
	// Return error so NewFromEnv falls back to NopBus, keeping `go build` dep-free.
	// For bus mode, build with `-tags kafka` after `go get github.com/segmentio/kafka-go`.
	return errNoKafka
}

var errNoKafka = errNoKafkaType{}

type errNoKafkaType struct{}

func (e errNoKafkaType) Error() string { return "kafka-go not available (build with -tags kafka)" }

func consumeWithKafka(ctx context.Context, k *KafkaBus, reconcile func(context.Context, string) (bool, string)) error {
	// HTTP fallback via Redpanda Pandaproxy if available, otherwise no-op.
	// This keeps default image small without kafka-go.
	brokers := k.brokers
	_ = brokers
	// Try pandaproxy REST at 8082
	// We implement a very light polling consumer using HTTP; if not available, return error
	// to let ticker handle reconciliation.
	go httpFallbackConsumer(ctx, k, reconcile)
	return nil
}

func httpFallbackConsumer(ctx context.Context, k *KafkaBus, reconcile func(context.Context, string) (bool, string)) {
	log.Printf("bus: http fallback consumer started (pandaproxy polling) brokers=%v topic=%s", k.brokers, k.topic)
	// Try to create a pandaproxy consumer; ticker already guarantees reconciliation,
	// so this is best-effort durable bus demo.
	host := k.brokers[0]
	if idx := bytes.IndexByte([]byte(host), ':'); idx != -1 {
		host = host[:idx]
	}
	base := "http://" + host + ":8082"
	// Create consumer instance
	consumerName := "reconciler-" + time.Now().Format("150405")
	createBody, _ := json.Marshal(map[string]any{
		"name":              consumerName,
		"format":            "binary",
		"auto.offset.reset": "earliest",
	})
	req, _ := http.NewRequestWithContext(ctx, "POST", base+"/consumers/reconciler", bytes.NewReader(createBody))
	req.Header.Set("Content-Type", "application/vnd.kafka.v2+json")
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		log.Printf("bus: consumer create failed %v (ticker covers)", err)
		<-ctx.Done()
		return
	}
	defer resp.Body.Close()
	var cr struct {
		BaseURI string `json:"base_uri"`
	}
	json.NewDecoder(resp.Body).Decode(&cr)
	if cr.BaseURI == "" {
		log.Printf("bus: consumer create bad response (ticker covers)")
		<-ctx.Done()
		return
	}
	// Redpanda advertises localhost:8082, but inside docker we need redpanda:8082
	if host == "redpanda" {
		cr.BaseURI = bytes.NewBufferString(cr.BaseURI).String()
		// replace localhost with redpanda
		cr.BaseURI = replaceLocalhost(cr.BaseURI, "redpanda")
	}
	// Subscribe
	subBody, _ := json.Marshal(map[string]any{"topics": []string{k.topic}})
	req2, _ := http.NewRequestWithContext(ctx, "POST", cr.BaseURI+"/subscription", bytes.NewReader(subBody))
	req2.Header.Set("Content-Type", "application/vnd.kafka.v2+json")
	resp2, err := client.Do(req2)
	if err != nil {
		log.Printf("bus: subscribe failed %v", err)
		<-ctx.Done()
		return
	}
	resp2.Body.Close()
	log.Printf("bus: subscribed %s to %s", cr.BaseURI, k.topic)
	// Poll loop
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		req3, _ := http.NewRequestWithContext(ctx, "GET", cr.BaseURI+"/records?timeout=3000&max_bytes=100000", nil)
		req3.Header.Set("Accept", "application/vnd.kafka.binary.v2+json")
		resp3, err := client.Do(req3)
		if err != nil {
			time.Sleep(2 * time.Second)
			continue
		}
		var records []struct {
			Key   *string `json:"key"`
			Value *string `json:"value"`
		}
		// pandaproxy returns array
		json.NewDecoder(resp3.Body).Decode(&records)
		resp3.Body.Close()
		for _, r := range records {
			pid := ""
			if r.Key != nil {
				// key is base64
				if b, err := decodeBase64(*r.Key); err == nil {
					pid = string(b)
				} else {
					pid = *r.Key
				}
			}
			if r.Value != nil {
				if b, err := decodeBase64(*r.Value); err == nil {
					var p map[string]any
					if json.Unmarshal(b, &p) == nil {
						if v, ok := p["payment_id"].(string); ok && v != "" {
							pid = v
						}
					}
				}
			}
			if pid != "" {
				reconcile(ctx, pid)
			}
		}
		if len(records) == 0 {
			time.Sleep(500 * time.Millisecond)
		}
	}
}

func decodeBase64(s string) ([]byte, error) {
	// try standard and URL encoding
	// pandaproxy binary format uses base64
	// use stdlib
	return decodeB64(s)
}

func replaceLocalhost(u, host string) string {
	return strings.Replace(u, "localhost", host, 1)
}

func decodeB64(s string) ([]byte, error) {
	if b, err := base64.StdEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.URLEncoding.DecodeString(s)
}

// httpPublish is used when building without kafka-go but BUS=redpanda and pandaproxy reachable.
func httpPublish(ctx context.Context, brokers []string, topic string, key string, value []byte) error {
	for _, b := range brokers {
		host := b
		if idx := bytes.IndexByte([]byte(host), ':'); idx != -1 {
			host = host[:idx]
		}
		url := "http://" + host + ":8082/topics/" + topic
		// binary format expects base64
		body, _ := json.Marshal(map[string]any{
			"records": []map[string]any{{"key": base64.StdEncoding.EncodeToString([]byte(key)), "value": base64.StdEncoding.EncodeToString(value)}},
		})
		req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/vnd.kafka.binary.v2+json")
		client := &http.Client{Timeout: 2 * time.Second}
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		resp.Body.Close()
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return nil
		}
	}
	return context.DeadlineExceeded
}
