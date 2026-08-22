package bus

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"strings"
	"time"
)

// Bus is a thin event bus for payment events. Publish is best-effort.
// When Redpanda is not enabled (BUS env != redpanda/kafka), it is a NopBus
// and callers fall back to in-process reconcile. This keeps `make up`
// one-command while `docker compose --profile bus up` enables durable bus.
type Bus interface {
	Publish(ctx context.Context, paymentID string, payload []byte) error
	Close() error
	Enabled() bool
}

type NopBus struct{}

func (n *NopBus) Publish(_ context.Context, _ string, _ []byte) error { return nil }
func (n *NopBus) Close() error                                         { return nil }
func (n *NopBus) Enabled() bool                                        { return false }

// KafkaBus uses segmentio/kafka-go if available, otherwise HTTP fallback.
// To avoid mandatory cgo, we lazy-dial. If broker unreachable, Publish
// returns error and caller falls back to direct reconcile.
type KafkaBus struct {
	brokers []string
	topic   string
	writer  interface{ WriteMessages(context.Context, ...interface{}) error; Close() error }
	// we use interface to avoid import cycle; actual writer is *kafka.Writer
	enabled bool
}

// NewFromEnv returns a Bus based on BUS env.
// BUS=redpanda|kafka|true enables KafkaBus, otherwise NopBus.
// Brokers from KAFKA_BROKERS / REDPANDA_BROKERS / BUS_BROKERS or defaults.
func NewFromEnv() Bus {
	busEnv := strings.ToLower(strings.TrimSpace(os.Getenv("BUS")))
	if busEnv == "" {
		busEnv = strings.ToLower(strings.TrimSpace(os.Getenv("KAFKA_ENABLED")))
	}
	enabled := busEnv == "redpanda" || busEnv == "kafka" || busEnv == "true" || busEnv == "1" || busEnv == "bus"
	if !enabled {
		return &NopBus{}
	}
	brokers := envFirst("BUS_BROKERS", "KAFKA_BROKERS", "REDPANDA_BROKERS")
	if brokers == "" {
		// inside docker compose: redpanda:9092, outside: localhost:19092
		if os.Getenv("DATABASE_URL") != "" && strings.Contains(os.Getenv("DATABASE_URL"), "@postgres") {
			brokers = "redpanda:9092"
		} else {
			brokers = "localhost:19092"
		}
	}
	topic := os.Getenv("BUS_TOPIC")
	if topic == "" {
		topic = "payments"
	}
	kb := &KafkaBus{
		brokers: strings.Split(brokers, ","),
		topic:   topic,
		enabled: true,
	}
	if err := kb.initWriter(); err != nil {
		// kafka-go not compiled in default build — keep HttpBus enabled via pandaproxy
		log.Printf("bus: enabled (http fallback) topic=%s brokers=%s (%v)", topic, brokers, err)
		// keep kb enabled, writer will be nil, Publish will use HTTP
	} else {
		log.Printf("bus: enabled (kafka) topic=%s brokers=%s", topic, brokers)
	}
	return kb
}

func envFirst(keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

func (k *KafkaBus) Enabled() bool { return k.enabled }

func (k *KafkaBus) Close() error {
	if k.writer != nil {
		return k.writer.Close()
	}
	return nil
}

// messagePayload is what we put on the bus — minimal, enough for Reconcile
type messagePayload struct {
	PaymentID string `json:"payment_id"`
	EventID   string `json:"event_id"`
	EventType string `json:"event_type"`
}

func (k *KafkaBus) Publish(ctx context.Context, paymentID string, payload []byte) error {
	// try Kafka writer first
	if k.writer != nil {
		var msg interface{} = payload
		var tmp map[string]any
		if err := json.Unmarshal(payload, &tmp); err == nil {
			if eid, ok := tmp["event_id"].(string); ok {
				b, _ := json.Marshal(map[string]any{"payment_id": paymentID, "event_id": eid, "event_type": tmp["event_type"], "payload": tmp})
				payload = b
				_ = eid
			}
		}
		return k.writeMessage(ctx, paymentID, payload, msg)
	}
	// HTTP fallback via pandaproxy
	return httpPublish(ctx, k.brokers, k.topic, paymentID, payload)
}

// writeMessage delegates to the real kafka writer
func (k *KafkaBus) writeMessage(ctx context.Context, key string, value []byte, _ interface{}) error {
	if k.writer == nil {
		return nil
	}
	// type-assert to the actual writer; we hide import via interface
	// This will be implemented in kafka.go when kafka-go is available
	return k.writer.WriteMessages(ctx, struct {
		Key   []byte
		Value []byte
	}{Key: []byte(key), Value: value})
}

// initWriter tries to create a kafka writer if kafka-go is available
func (k *KafkaBus) initWriter() error {
	return initKafkaWriter(k)
}

// StartConsumer starts a background consumer that calls reconcile for each paymentID.
// It runs until ctx cancelled. If bus is Nop, it no-ops.
func StartConsumer(ctx context.Context, b Bus, reconcile func(context.Context, string) (bool, string)) {
	if !b.Enabled() {
		return
	}
	kb, ok := b.(*KafkaBus)
	if !ok {
		return
	}
	go kb.consumeLoop(ctx, reconcile)
}

func (k *KafkaBus) consumeLoop(ctx context.Context, reconcile func(context.Context, string) (bool, string)) {
	// implemented in kafka.go when kafka-go is available; fallback polls via HTTP
	if err := consumeWithKafka(ctx, k, reconcile); err != nil {
		log.Printf("bus: kafka consume failed (%v), falling back to ticker only", err)
		// ticker already covers missing settlement, so no fatal
		return
	}
}

// helpers for retry
func withTimeout(ctx context.Context, d time.Duration, fn func(context.Context) error) error {
	ctx2, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	return fn(ctx2)
}
